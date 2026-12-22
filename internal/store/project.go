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
	if name == "" || name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > 40 || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("项目名称不能为空，最多 40 个字")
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
	case p.Clock < 1 || p.Clock > 1<<40 || (p.Lead != "" && !ValidDeviceID(p.Lead)):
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

// ReadProjectInfo 读共享文件夹里的项目信息，还没有项目用过这个文件夹时返回 nil。
func ReadProjectInfo(shareDir string) (*ProjectInfo, error) {
	path := filepath.Join(syncDirOf(shareDir), projectFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p ProjectInfo
	if json.Unmarshal(data, &p) != nil || p.Project == "" {
		// 不能当成没人用过：里面的批注会被当成旧的收起来
		return nil, fmt.Errorf("%s 坏了，认不出这个文件夹是哪个项目的", path)
	}
	return &p, nil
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
	c := *p
	data, err := json.MarshalIndent(&c, "", "  ")
	if err != nil {
		return false, err
	}
	if err := WriteFileAtomic(filepath.Join(s.dir, projectFileName), data); err != nil {
		return false, err
	}
	s.info = &c
	return true, nil
}

// shelveOldRecords 把没有项目标记的旧批注（有项目以前写的）收进"批注/旧批注"：签名里没有项目，
// 没法归到任何项目，也不能留在原处，不然清理没人用的图片时会把它们的截图删掉。
// 只在文件夹里没有 project.json 时调用；记录带着项目标记的，说明只是 project.json 被删了，不算旧批注。
func shelveOldRecords(dir, project string) error {
	entries, err := os.ReadDir(filepath.Join(dir, "records"))
	if err != nil || len(entries) == 0 {
		return nil
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, "records", e.Name()))
		var r Record
		if err != nil || json.Unmarshal(data, &r) != nil || r.Project == "" {
			continue
		}
		if r.Project != project {
			return &OtherProjectError{"（名称不详）"}
		}
		return nil
	}
	old := freeName(dir, "旧批注", true)
	if err := os.MkdirAll(old, 0o755); err != nil {
		return err
	}
	for _, sub := range []string{"images", "records"} { // records 最后挪，中途失败的话下次还会再来
		if err := os.Rename(filepath.Join(dir, sub), filepath.Join(old, sub)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	log.Printf("共享文件夹里有项目以前写的 %d 条旧批注记录，收进了 %s", len(entries), old)
	return nil
}
