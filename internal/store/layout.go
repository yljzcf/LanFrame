package store

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// 共享文件夹里的三个子文件夹（0.4.0 起）：
//   - 批注：所有批注记录和截图，电脑之间自动同步，不要手动删改
//   - 分享：自己要给同事看的视频和文件
//   - 备份：从同事那里拿来的东西，按来源分子文件夹；里面的视频是原主人视频的备份
//
// "分享"只是放东西的约定：扫描视频、给同事浏览文件时仍然看整个共享文件夹，
// 没挪成的、以后误放在根目录的照样能分享。
const (
	SyncDirName   = "批注"
	OutDirName    = "分享"
	BackupDirName = "备份"
)

// IsSyncDir 判断共享文件夹根目录下的这个名字是不是批注文件夹。
func IsSyncDir(name string) bool { return name == SyncDirName }

// HiddenName 是不给同事看、也不整理的文件：隐藏文件、Office 的临时文件和 Windows 的系统文件。
func HiddenName(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$") {
		return true
	}
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", "system volume information", "$recycle.bin", "$windows.~bt", "$windows.~ws", "$sysreset":
		return true
	}
	return false
}

// syncDirOf 是批注文件夹的路径。
func syncDirOf(shareDir string) string { return filepath.Join(shareDir, SyncDirName) }

// isOurSyncDir 判断这个"批注"文件夹是程序的（里面有 records），还是用户自己恰好起了这个名字。
func isOurSyncDir(path string) bool {
	st, err := os.Stat(filepath.Join(path, "records"))
	return err == nil && st.IsDir()
}

// IsStoreDir 区分程序的同步目录与用户自己的同名文件夹。
func IsStoreDir(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	if !st.IsDir() {
		return false
	}
	if isOurSyncDir(dir) {
		return true
	}
	_, err = os.Stat(filepath.Join(dir, projectFileName))
	return err == nil || !os.IsNotExist(err)
}

// NestedProject 在扫描和浏览期间也检查后来移入的项目。
func NestedProject(dir string) bool {
	return IsStoreDir(filepath.Join(dir, SyncDirName))
}

// movable 判断共享文件夹根目录下的这一项要不要挪进"分享"。
// 用户原来就有的"分享""备份"文件夹直接当成程序的。
func movable(shareDir, name string) bool {
	switch {
	case name == OutDirName || name == BackupDirName || HiddenName(name):
		return false
	case name == SyncDirName:
		return !isOurSyncDir(filepath.Join(shareDir, name))
	}
	return true
}

// MovableCount 是整理时会挪进"分享"的项数，换共享文件夹前给用户确认用。
func MovableCount(shareDir string) int {
	entries, _ := os.ReadDir(shareDir)
	n := 0
	for _, e := range entries {
		if movable(shareDir, e.Name()) {
			n++
		}
	}
	return n
}

// Layout 是整理共享文件夹的结果，给网页提示用。
type Layout struct {
	Moved  int      // 挪进"分享"的项数
	Failed []string // 没挪成的
}

// Note 是给用户看的整理结果；没什么要说的时候是空的。
func (l Layout) Note() string {
	var parts []string
	if l.Moved > 0 {
		parts = append(parts, fmt.Sprintf("原有的 %d 项已经挪进\"%s\"，剪辑软件工程里引用了这些文件的，需要重新链接素材（批注不受影响）。", l.Moved, OutDirName))
	}
	if len(l.Failed) > 0 {
		parts = append(parts, fmt.Sprintf("有 %d 项没挪成（可能正被别的程序打开），下次打开程序时再试，在那之前照样分享。", len(l.Failed)))
	}
	return strings.Join(parts, "")
}

// PrepareShare 把共享文件夹整理成三个子文件夹。move 为真时（用户换了共享文件夹并确认过），
// 把根目录下的其他东西挪进"分享"。共享文件夹本身不存在时不替用户建。
func PrepareShare(shareDir string, move bool) (Layout, error) {
	var res Layout
	if st, err := os.Stat(shareDir); err != nil {
		return res, err
	} else if !st.IsDir() {
		return res, os.ErrNotExist
	}
	for _, name := range []string{OutDirName, BackupDirName} {
		if st, e := os.Lstat(filepath.Join(shareDir, name)); e == nil && !st.IsDir() {
			return res, fmt.Errorf("“%s”已被同名文件占用，请改名后重试", name)
		}
	}
	out := filepath.Join(shareDir, OutDirName)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return res, err
	}
	if move {
		entries, err := os.ReadDir(shareDir)
		if err != nil {
			return res, err
		}
		for _, e := range entries {
			if !movable(shareDir, e.Name()) {
				continue
			}
			target := freeName(out, e.Name(), e.IsDir())
			if err := os.Rename(filepath.Join(shareDir, e.Name()), target); err != nil {
				log.Printf("没能把 %s 挪进\"%s\"：%v", e.Name(), OutDirName, err)
				res.Failed = append(res.Failed, e.Name())
				continue
			}
			res.Moved++
		}
		if res.Moved > 0 {
			log.Printf("把共享文件夹里原有的 %d 项挪进了\"%s\"", res.Moved, OutDirName)
		}
	}
	return res, os.MkdirAll(filepath.Join(shareDir, BackupDirName), 0o755)
}

// freeName 在 dir 里给 name 找一个没被占用的名字：已经有同名的就叫"名字 (1).扩展名"。
func freeName(dir, name string, isDir bool) string {
	ext := ""
	if !isDir {
		ext = filepath.Ext(name)
	}
	base := strings.TrimSuffix(name, ext)
	for i := 0; ; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		p := filepath.Join(dir, n)
		if _, err := os.Lstat(p); err != nil {
			return p
		}
	}
}
