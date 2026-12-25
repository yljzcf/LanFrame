package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// backupRoot 是共享文件夹里的"备份"，从同事那里拿的东西都存在这里。共享文件夹打不开时返回原因。
func (pj *Project) backupRoot() (string, error) {
	if pj.getStore() == nil {
		return "", errors.New(pj.shareError())
	}
	return filepath.Join(pj.config().ShareDir, store.BackupDirName), nil
}

// backupPath 是从同事那里拿的文件存到本机的位置：共享文件夹/备份/来源/剩下的路径。
// 对方"分享"里的，来源是对方的昵称，去掉"分享"这一层；对方"备份/X/"里的（转手的备份），
// 来源沿用 X。每一段都清理成 Win 和 Mac 都能用的名字。rel 是对方共享文件夹里的相对路径。
func backupPath(root, peerName, rel string) string {
	parts := strings.Split(rel, "/")
	source := peerName
	switch {
	case parts[0] == store.BackupDirName && len(parts) == 1:
		return root // 选的是整个"备份"，里面已经按来源分好了
	case parts[0] == store.BackupDirName:
		source, parts = parts[1], parts[2:]
	case parts[0] == store.OutDirName:
		parts = parts[1:]
	}
	segs := []string{root, safeName(source)}
	for _, c := range parts {
		segs = append(segs, safeName(c))
	}
	return filepath.Join(segs...)
}

// Windows 不允许的文件名（不分大小写，带不带扩展名都不行）
var reservedNames = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

func init() {
	for i := 1; i <= 9; i++ {
		reservedNames[fmt.Sprintf("COM%d", i)] = true
		reservedNames[fmt.Sprintf("LPT%d", i)] = true
	}
}

// safeName 把对方的文件名改成在 Win 和 Mac 上都能用的名字：Mac 上允许的 ? * : " 等字符在 Windows 上不行，
// 结尾的句点和空格 Windows 会吞掉，CON、NUL 这类名字 Windows 不让建。
func safeName(name string) string {
	name = strings.TrimRight(reBadFileChars.ReplaceAllString(name, "_"), ". ")
	if name == "" {
		return "_"
	}
	if reservedNames[strings.ToUpper(strings.SplitN(name, ".", 2)[0])] {
		name = "_" + name
	}
	return name
}

// uniqueName 在 dir 里给 name 找一个没被占用的名字：已经有同名的就叫"名字 (1).扩展名"。
// taken 是这次已经分配出去、还没写到硬盘上的路径。
func uniqueName(dir, name string, isDir bool, taken map[string]bool) string {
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
		if taken[strings.ToLower(p)] {
			continue
		}
		if _, err := os.Lstat(p); err == nil {
			continue
		}
		if _, err := os.Lstat(p + partExt); err == nil {
			continue
		}
		return p
	}
}

// takenPaths 是还没下完的文件占着的本机路径（不分大小写，Win 和 Mac 的磁盘默认都不分）。调用时要持有 d.mu。
func (d *downloads) takenPathsLocked() map[string]bool {
	taken := map[string]bool{}
	for _, j := range d.jobs {
		if j.finished() {
			continue
		}
		for _, f := range j.Files {
			if !f.Done && f.Err == "" {
				taken[strings.ToLower(f.Local)] = true
			}
		}
	}
	return taken
}

const movedBackupMessage = "共享文件夹已更换，请从来源重新发起备份，原位置的文件已保留"

func (j *dlJob) inRoot(dir string) bool {
	root := filepath.Join(dir, store.BackupDirName)
	if dir == "" || !inside(root, j.Local) {
		return false
	}
	for _, f := range j.Files {
		if !inside(root, f.Local) {
			return false
		}
	}
	return true
}

// 在读取远端清单、校验已有副本之前就登记。网络请求不持有项目锁。
func (pj *Project) beginBackup() (string, error) {
	a := pj.app
	a.projMu.Lock()
	defer a.projMu.Unlock()
	if a.project(pj.id) != pj {
		return "", errors.New("项目已退出")
	}
	root, err := pj.backupRoot()
	if err == nil {
		pj.preparing++
	}
	return root, err
}

func (pj *Project) endBackup() {
	pj.app.projMu.Lock()
	pj.preparing--
	pj.app.projMu.Unlock()
}

// 只保留最外层选项，按原先的勾选顺序排队。路径按段比较，避免把“素材2”当成“素材”的子项。
func selectedPaths(paths []string) ([]string, error) {
	selected := map[string]bool{}
	unique := make([]string, 0, len(paths))
	for _, raw := range paths {
		rel := path.Clean(raw)
		if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
			return nil, errors.New("请选择具体的文件或文件夹")
		}
		if !selected[rel] {
			selected[rel] = true
			unique = append(unique, rel)
		}
	}
	out := unique[:0]
next:
	for _, rel := range unique {
		for parent := path.Dir(rel); parent != "."; parent = path.Dir(parent) {
			if selected[parent] {
				continue next
			}
		}
		out = append(out, rel)
	}
	return out, nil
}

// 每次准备只读取同一目录一次。即使清过历史记录，也能找到“名字 (1)”等候选。
// 候选还要和来源核对完整内容，不能仅凭文件名复用。
type copyIndex map[string]map[string][]string

func (index copyIndex) candidates(local string) []string {
	dir, name := filepath.Dir(local), filepath.Base(local)
	if _, ok := index[dir]; !ok {
		files := map[string][]string{}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := e.Name()
			ext := filepath.Ext(n)
			base := strings.TrimSuffix(n, ext)
			i := strings.LastIndex(base, " (")
			if i < 0 || !strings.HasSuffix(base, ")") {
				continue
			}
			if num, err := strconv.Atoi(base[i+2 : len(base)-1]); err == nil && num > 0 {
				k := base[:i] + ext
				files[k] = append(files[k], filepath.Join(dir, n))
			}
		}
		index[dir] = files
	}
	return append([]string{local}, index[dir][name]...)
}

// startDownloads 从同事那里下载选中的文件和文件夹，每一项是一个下载任务。
// 存到"备份/来源/"里，和已有的合并：已经有一样的文件（完整内容相同）就不再下，
// 同名但不一样的存成"名字 (1)"，不覆盖。再拿一次同一个文件夹，等于把备份补全。
func (pj *Project) startDownloads(peerID string, paths []string) error {
	a := pj.app
	p, ok := pj.onlinePeer(peerID)
	if !ok {
		return errors.New("对方不在线")
	}
	if len(paths) == 0 {
		return errors.New("没有选中文件")
	}
	paths, err := selectedPaths(paths)
	if err != nil {
		return err
	}
	dir, err := pj.beginBackup()
	if err != nil {
		return err
	}
	defer pj.endBackup()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return localError(dir, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	type item struct {
		rel   string
		files []fileEntry
		dir   bool
	}
	var items []item
	reuse := map[string]string{}
	index := copyIndex{}
	var total int64
	for _, rel := range paths {
		list, err := pj.listPeerFiles(ctx, peerID, rel, true)
		if err != nil {
			return fmt.Errorf("%s：%v", path.Base(rel), err)
		}
		isDir := !(len(list) == 1 && list[0].Path == rel)
		items = append(items, item{rel, list, isDir})
		for _, f := range list {
			local := backupPath(dir, p.Name, f.Path)
			reuse[f.Path] = pj.existingCopy(ctx, p, index.candidates(local), f)
			if reuse[f.Path] == "" {
				total += f.Size
			}
		}
	}
	if free, err := platform.FreeSpace(dir); err == nil && uint64(total) > free {
		return fmt.Errorf("%s 所在的磁盘剩余空间不够：要备份 %s，只剩 %s", dir, humanSize(total), humanSize(int64(free)))
	}

	a.dl.mu.Lock()
	defer a.dl.mu.Unlock()
	if a.project(pj.id) != pj || filepath.Join(pj.config().ShareDir, store.BackupDirName) != dir {
		return errors.New(movedBackupMessage)
	}
	taken := a.dl.takenPathsLocked()
	for _, it := range items {
		j := &dlJob{
			ID: store.RandomHex(8), Project: pj.id, Peer: peerID, PeerName: p.Name, Dir: it.dir,
			Local: backupPath(dir, p.Name, it.rel), Created: time.Now().UnixMilli(), Files: []*dlFile{},
		}
		j.Name = filepath.Base(j.Local)
		for _, f := range it.files {
			local := backupPath(dir, p.Name, f.Path)
			if rel, err := filepath.Rel(dir, local); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
				continue // 不会发生：每一段都清理过了。保险起见，跳出"备份"的一律不要
			}
			df := &dlFile{Path: f.Path, Local: local, Size: f.Size, MTime: f.MTime, PartID: store.RandomHex(12)}
			switch {
			case reuse[f.Path] != "" && !taken[strings.ToLower(reuse[f.Path])]:
				local = reuse[f.Path]
				df.Local = local
				df.Done = true // 已经备份过了
				df.got.Store(f.Size)
			case taken[strings.ToLower(local)] || fileExists(local):
				// 同名但不一样（或者 a? 和 a_ 清理后撞了），另起名字，不覆盖
				local = uniqueName(filepath.Dir(local), filepath.Base(local), false, taken)
				df.Local = local
			}
			taken[strings.ToLower(local)] = true
			if !j.Dir {
				j.Local, j.Name = df.Local, filepath.Base(df.Local)
			}
			j.Files = append(j.Files, df)
		}
		if it.dir && len(j.Files) == 0 {
			os.MkdirAll(j.Local, 0o755) // 空文件夹也建出来，免得用户以为没下载
		}
		a.dl.jobs = append(a.dl.jobs, j)
		log.Printf("开始从 %s 下载 %s（%d 个文件，%s）到 %s", p.Name, it.rel, len(j.Files), humanSize(sizeOf(j)), j.Local)
	}
	a.dl.saveLocked()
	a.dl.kick()
	return nil
}
