package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 项目信息：名称、负责人。谁都能改，改动带着修改人的签名，在成员之间同步，留最新的一份。
// 存在共享文件夹的"批注/project.json"里，同时也是记号：这个文件夹是哪个项目的，别的项目不能用。
//
// 项目标记（Project）由验证码算出来（见主程序的 auth.go），每条批注记录也带着它，
// 所以把一个项目的批注文件拷进另一个项目的文件夹，也不会混进去。

const projectFileName = "project.json"

type ProjectInfo struct {
	Project  string `json:"project"` // 项目标记
	Name     string `json:"name"`
	Lead     string `json:"lead,omitempty"` // 负责人的设备 ID，只是告诉大家找谁，没有特殊权限
	LeadName string `json:"leadName,omitempty"`
	Clock    int64  `json:"clock"` // 新建时是 1，每改一次加 1
	Time     int64  `json:"time"`
	By       string `json:"by"` // 最后修改的人
	ByName   string `json:"byName"`
	Sig      string `json:"sig,omitempty"`
}

// OtherProjectError 表示这个共享文件夹是另一个项目的。
type OtherProjectError struct{ Name string }

func (e *OtherProjectError) Error() string {
	return fmt.Sprintf("这个文件夹是项目「%s」的，一个文件夹只能给一个项目用，请换一个", e.Name)
}

// CheckProjectName 检查项目名称。
func CheckProjectName(name string) error {
	if name == "" || name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > MaxProjectName || strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Errorf("项目名称不能为空，最多 %d 个字", MaxProjectName)
	}
	return nil
}

func (i *Identity) SignInfo(p *ProjectInfo) error {
	c := *p
	c.Sig = ""
	sig, err := i.signJSON(&c)
	p.Sig = sig
	return err
}

func (p *ProjectInfo) check(project string) error {
	c := *p
	c.Sig = ""
	switch {
	case p.Project != project:
		return errors.New("不是这个项目的信息")
	case p.Clock < 1 || p.Clock > 1<<40 || (p.Lead != "" && !ValidDeviceID(p.Lead)),
		len(p.LeadName) > 1000, len(p.ByName) > 1000: // 每一轮同步都带着它，不能让谁塞进一大段
		return errors.New("项目信息不对")
	case !verifyJSON(p.By, p.Sig, &c):
		return errors.New("项目信息的签名无效")
	}
	return CheckProjectName(p.Name)
}

// newerThan 判断 p 是不是该换掉 old：改的次数多的算新的。次数一样时，都是新建的（几个人各自用同一个码
// 建了项目，后来才碰上）留最早建的；都是改的留最晚改的。任何两份之间都分得出先后，大家最后会一致。
func (p *ProjectInfo) newerThan(old *ProjectInfo) bool {
	switch {
	case old == nil:
		return true
	case p.Clock != old.Clock:
		return p.Clock > old.Clock
	case p.Time != old.Time:
		return (p.Time > old.Time) == (p.Clock > 1)
	}
	return p.Sig > old.Sig
}

// PickInfo 从几个同事给的项目信息里挑最新的，不对的不算；一份都没有时返回 nil。
func PickInfo(project string, infos []*ProjectInfo) *ProjectInfo {
	var best *ProjectInfo
	for _, p := range infos {
		if p != nil && p.check(project) == nil && p.newerThan(best) {
			best = p
		}
	}
	return best
}

// infoParser 解析 project.json。没有项目标记的认不出是哪个项目的，也算坏了。
func infoParser(p *ProjectInfo) func([]byte) error {
	return func(data []byte) error {
		*p = ProjectInfo{}
		err := json.Unmarshal(data, p)
		if err == nil && p.Project == "" {
			err = errors.New("没有项目标记")
		}
		return err
	}
}

// ReadProjectInfo 看一个文件夹是哪个项目的，还没有项目用过时返回 nil。
// 只看不动：选文件夹时会挨个问上级文件夹，可能是别的项目的，也可能正在用。坏了就看上一份，都坏了返回 ErrDamaged。
func ReadProjectInfo(shareDir string) (*ProjectInfo, error) {
	var p ProjectInfo
	path := filepath.Join(syncDirOf(shareDir), projectFileName)
	_, _, err := pick(path, infoParser(&p))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.Is(err, ErrDamaged):
		return nil, err
	case err != nil:
		return nil, Unreadable("项目信息", path, err)
	}
	return &p, nil
}

// openInfo 打开项目时读项目信息，坏了就修好。notice 是修过以后要告诉用户的话。
// 都坏了的当成没有，由调用的地方按现在的名称重新写一份；同事那里的更早，见到以后会换回他们的。
func openInfo(dir string) (info *ProjectInfo, notice string, err error) {
	var p ProjectInfo
	restored, err := LoadKept(filepath.Join(dir, projectFileName), infoParser(&p))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, "", nil
	case errors.Is(err, ErrDamaged):
		return nil, "项目信息的记录坏了，已经按现在的名称重新建好。文件和批注都还在，不用处理。", nil
	case err != nil:
		return nil, "", err
	case restored:
		notice = "项目信息的记录坏了，已经换成上一次保存的。项目名称不对的话，请再改一次。"
	}
	return &p, notice, nil
}

// Info 是现在的项目信息，还没有时返回 nil。
func (s *Store) Info() *ProjectInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

// SetInfo 收下一份项目信息（自己改的，或者同事那里来的），比现在的新才换。返回有没有换。
func (s *Store) SetInfo(p *ProjectInfo) (bool, error) {
	if err := p.check(s.project); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !p.newerThan(s.info) {
		return false, nil
	}
	if s.frozen {
		return false, ErrFrozen
	}
	c := *p
	if err := SaveJSON(filepath.Join(s.dir, projectFileName), &c); err != nil {
		return false, err
	}
	s.info = &c
	return true, nil
}

// CheckRecords 在 project.json 没了或者坏了时，看里面的批注记录是不是这个项目的，免得把别的项目的文件夹当成自己的。
// 混着别的项目的记录（有人手动拷进来过）时，看哪个项目的多。没有记录的不算别人的。
func CheckRecords(shareDir, project string) error {
	dir := filepath.Join(syncDirOf(shareDir), "records")
	entries, _ := os.ReadDir(dir)
	mine, others := 0, 0
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		var r struct{ Project string }
		if err != nil || json.Unmarshal(data, &r) != nil || r.Project == "" {
			continue
		}
		if r.Project == project {
			mine++
		} else {
			others++
		}
	}
	if others > mine {
		return &OtherProjectError{"（名称不详）"}
	}
	return nil
}
