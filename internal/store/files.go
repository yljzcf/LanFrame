package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// 写文件都先写到临时文件再改名，写到一半不会弄坏原来的。
//
// 批注记录、图片这类数量多、丢了能从同事那里补回来的，用 WriteFileAtomic。
// 配置、身份、版本分组、备份归属这些只有本机有、丢了补不回来的，用 SaveJSON 和 LoadJSON：
// 写完等它真正落到硬盘上，并留一份上一次的（.bak）。

// WriteFileAtomic 写临时文件再改名。没写成时不留下临时文件。
func WriteFileAtomic(path string, data []byte) error { return writeFile(path, data, 0o644, false) }

func writeFile(path string, data []byte, perm os.FileMode, sync bool) error {
	tmp := path + "." + RandomHex(4) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil && sync {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

const isWindows = runtime.GOOS == "windows"

// Windows 的错误码，两个系统都能编译。
const (
	winDenied  = syscall.Errno(5)  // 拒绝访问
	winSharing = syscall.Errno(32) // 正被别的程序占用
)

// rename 改名。Windows 上刚写好的文件常会被杀毒软件扫一下，那一瞬间改不了名，稍等再试，免得白白报一次“没有保存”。
func rename(from, to string) error { return Rename(from, to, 250*time.Millisecond) }

// Rename 是 os.Rename，在 Windows 上被别的程序占着时最多等 wait 这么久。
func Rename(from, to string, wait time.Duration) error {
	err := os.Rename(from, to)
	for end := time.Now().Add(wait); isWindows && (errors.Is(err, winDenied) || errors.Is(err, winSharing)) && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
		err = os.Rename(from, to)
	}
	return err
}

const (
	newExt = ".new" // 写好了、还没换上的
	bakExt = ".bak" // 上一份
)

// SaveSafe 写一个只有本机有的文件：写完落盘，上一份留成 .bak。没写成时，原来的那份还在原处。
func SaveSafe(path string, data []byte) error {
	next, old := path+newExt, path+bakExt
	if err := writeFile(next, data, 0o644, true); err != nil {
		return err
	}
	err := rename(path, old)
	had := err == nil
	if had || errors.Is(err, fs.ErrNotExist) {
		if err = rename(next, path); err == nil {
			return nil
		}
		if had {
			rename(old, path) // 换不上，把原来的放回去
		}
	}
	os.Remove(next)
	return err
}

// SaveJSON 把 v 存成 JSON，写法见 SaveSafe。
func SaveJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return SaveSafe(path, data)
}

// ErrDamaged 表示文件和它的 .bak 都坏了，坏掉的已经改名留着。
var ErrDamaged = errors.New("文件坏了")

// pick 找出能用的是哪一份：先看正式的，再看写好了、断电前没来得及换上的，最后看上一份。只看，不动任何文件。
// 从来没有过时返回 fs.ErrNotExist，都坏了返回 ErrDamaged，读不出来的原样返回错误。
func pick(path string, parse func([]byte) error) (from string, data []byte, err error) {
	err = fs.ErrNotExist
	for _, p := range []string{path, path + newExt, path + bakExt} {
		data, rerr := os.ReadFile(p)
		switch {
		case errors.Is(rerr, fs.ErrNotExist):
		case rerr != nil:
			return "", nil, rerr
		case parse(data) != nil:
			err = ErrDamaged
		default:
			return p, data, nil
		}
	}
	return "", nil, err
}

// LoadSafe 读 SaveSafe 写的文件，交给 parse 解析：
//   - 从来没有过：返回 fs.ErrNotExist；
//   - 坏了：坏的改名留着，用上一份 .bak；上一份也不行就返回 ErrDamaged，可以从空的开始；
//   - 读不出来（没有权限、被占用）：原样返回错误。这时不能当成空的，更不能往回写。
func LoadSafe(path string, parse func([]byte) error) error {
	_, err := LoadKept(path, parse)
	return err
}

// LoadKept 和 LoadSafe 一样，另外说明用的是不是上一份：是的话最后一次改动丢了，要告诉用户。
func LoadKept(path string, parse func([]byte) error) (restored bool, err error) {
	from, data, err := pick(path, parse)
	if from == path || (err != nil && !errors.Is(err, ErrDamaged)) {
		return false, err
	}
	// 走到这里，正式的那份坏了，或者换到一半断了电、不在原处
	spoiled := []string{path}
	if err != nil { // 都坏了，都挪开，不然下次打开又当成坏了
		spoiled = append(spoiled, path+newExt, path+bakExt)
	}
	for _, p := range spoiled {
		if _, e := os.Lstat(p); e != nil {
			continue
		}
		keep := fmt.Sprintf("%s.坏了-%s", p, time.Now().Format("20060102-150405"))
		log.Printf("%s 坏了，留成 %s", p, filepath.Base(keep))
		if e := rename(p, keep); e != nil {
			return false, e
		}
	}
	if err != nil {
		return false, err
	}
	log.Printf("%s 用 %s 恢复了", path, filepath.Base(from))
	perm := os.FileMode(0o644)
	if st, e := os.Stat(from); e == nil {
		perm = st.Mode().Perm() // 身份只有自己能读，恢复以后也一样
	}
	if e := writeFile(path, data, perm, true); e != nil {
		log.Printf("恢复的内容没能写回 %s，下次保存时再写：%v", path, e) // 内容已经读出来了，照常用
	}
	return from == path+bakExt, nil
}

// LoadJSON 读 SaveJSON 写的文件，规则见 LoadSafe。解析到一半失败时 v 可能已经改过，调用方要自己清空。
func LoadJSON(path string, v any) error {
	return LoadSafe(path, func(data []byte) error { return json.Unmarshal(data, v) })
}

// PeekJSON 只看不动：和 LoadJSON 挑的是同一份，坏了也不修、不改名。第二次双击时，程序可能正开着、正在写它。
func PeekJSON(path string, v any) error {
	_, _, err := pick(path, func(data []byte) error { return json.Unmarshal(data, v) })
	return err
}

// Unreadable 把“批注”文件夹里的一个文件读不出来说成用户看得懂的话，what 是里面记的是什么。
// 整个文件夹都读不了的原样返回：那多半是系统没允许程序访问，或者硬盘没接上，主程序另有说法。
func Unreadable(what, path string, err error) error {
	if _, e := os.ReadDir(filepath.Dir(path)); e != nil {
		return err
	}
	why := "可能正被别的程序占用。程序会自动再试"
	if errors.Is(err, fs.ErrPermission) {
		why = "没有读取权限。在系统里给这个文件放开权限以后，程序会自动恢复"
	}
	return fmt.Errorf("“批注”文件夹里的%s（%s）读不出来，%s", what, filepath.Base(path), why)
}
