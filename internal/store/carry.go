package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// CarryOver 换共享文件夹时，把旧文件夹的“批注”带到新文件夹：批注记录、图片，还有名称和版本分组、备份归属这些。
// 不带的话，只在这台电脑上、还没同步出去的批注就留在旧文件夹里了，再也发不给别人。旧的原样不动，换回去照样能用。
//
// 同一块盘上用硬链接，截图再多也很快，不多占地方。这些文件从来不在原处改，都是写一份新的换上，两边不会互相影响。
// 不是同一块盘，或者磁盘格式不支持的，复制一份。
//
// 不是同一块盘的，截图多了要复制好几分钟，这期间照样能写批注，所以分两趟：第一趟带批注和图片，
// 然后调用 settle（调用的地方让旧的停下来不再写，见 Freeze），第二趟把刚写的补上，再带名称和版本分组这些。
// 名称和版本分组读不出来的留在原处，lost 为真。
//
// 新文件夹里已经有的不动：记录和图片的名字对应着内容，两边合在一起就是对的；名称和版本分组这些，以新文件夹里的为准。
// 中途存不下了，就把这次带过去的撤掉。要在 PrepareShare 之后（用户自己叫“批注”的文件夹已经挪走）、Open 之前调用。
func CarryOver(oldShare, newShare string, settle func()) (lost bool, err error) {
	from, to := syncDirOf(oldShare), syncDirOf(newShare)
	records, err := os.Stat(filepath.Join(from, "records"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // 旧文件夹里没有批注，或者整个不在了
	}
	if err == nil {
		if st, e := os.Stat(filepath.Join(to, "records")); e == nil && os.SameFile(st, records) {
			return false, nil // 是同一个文件夹
		}
		c := &carrier{}
		if err = c.notes(from, to); err == nil {
			settle()
			if err = c.notes(from, to); err == nil {
				err = c.keepers(from, to)
			}
		}
		if err == nil {
			return c.lost, nil
		}
		c.undo()
	}
	return false, fmt.Errorf("没能把原来的批注带到新文件夹：%w", err)
}

// carrier 是带一次“批注”的过程。
type carrier struct {
	copying bool     // 用不了硬链接，改成复制
	lost    bool     // 有名称和版本分组这样的文件读不出来，没带
	made    []string // 这次建的文件和文件夹，撤掉时用
}

// notes 带批注记录和图片。
func (c *carrier) notes(from, to string) error {
	for _, dir := range []string{to, filepath.Join(to, "images"), filepath.Join(to, "records")} {
		if err := os.Mkdir(dir, 0o755); err == nil {
			c.made = append(c.made, dir)
		} else if !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	if err := c.files(from, to, "images", ValidImageName); err != nil {
		return err
	}
	return c.files(from, to, "records", func(name string) bool {
		id, ok := strings.CutSuffix(name, ".json")
		return ok && ValidRecordID(id)
	})
}

// keepers 带只有本机有的那些文件。
func (c *carrier) keepers(from, to string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".json") {
			if err := c.keeper(filepath.Join(from, e.Name()), filepath.Join(to, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// files 带一个子文件夹里名字符合的文件，那边已经有的跳过。
func (c *carrier) files(from, to, sub string, match func(name string) bool) error {
	from, to = filepath.Join(from, sub), filepath.Join(to, sub)
	entries, err := os.ReadDir(from)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	there, err := os.ReadDir(to)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, e := range there {
		have[e.Name()] = true
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !match(e.Name()) || have[e.Name()] {
			continue
		}
		if err := c.put(filepath.Join(from, e.Name()), filepath.Join(to, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (c *carrier) put(from, to string) error {
	if !c.copying && os.Link(from, to) == nil {
		c.made = append(c.made, to)
		return nil
	}
	data, err := os.ReadFile(from)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) { // 不在了的是刚被删掉的批注
			log.Printf("%s 读不出来，没有带到新文件夹：%v", from, err)
		}
		return nil // 换文件夹多半就是因为旧硬盘要坏了，不能让一个坏文件拦着。它还在原处
	}
	c.copying = true
	if err := writeFile(to, data, 0o644, false); err != nil {
		return err
	}
	c.made = append(c.made, to)
	if st, err := os.Stat(from); err == nil {
		os.Chtimes(to, st.ModTime(), st.ModTime()) // 没发布的图片要按它算还能留几天
	}
	return nil
}

// keeper 带一个只有本机有的文件（名称和版本分组这些），坏了就带上一份。那边已经有的不动。
func (c *carrier) keeper(from, to string) error {
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, data, err := pick(from, func(data []byte) error { return json.Unmarshal(data, new(json.RawMessage)) })
	if err != nil {
		if !errors.Is(err, ErrDamaged) && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("%s 读不出来，没有带到新文件夹：%v", from, err)
			c.lost = true
		}
		return nil // 不能因为它，连批注都不带
	}
	if err = writeFile(to, data, 0o644, true); err == nil {
		c.made = append(c.made, to)
	}
	return err
}

// undo 把这次带过去的删掉，文件夹空了才删。
func (c *carrier) undo() {
	for i := len(c.made) - 1; i >= 0; i-- {
		os.Remove(c.made[i])
	}
}
