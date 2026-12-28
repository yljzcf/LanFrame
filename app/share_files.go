package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 共享文件夹里的所有文件都给同事浏览和备份（只读），同事的程序在后台传，见 backup_jobs.go。

// maxDeepFiles 是一次能备份的文件夹里最多有多少个文件，防止有人选了一个巨大的文件夹把内存撑爆。
const maxDeepFiles = 50000

type fileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"` // 相对共享文件夹的路径，用 / 分隔
	Dir   bool   `json:"dir,omitempty"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`        // 修改时间，毫秒
	FP    string `json:"fp,omitempty"` // 指纹。只有展开的清单里、扫描过的媒体才有，对方靠它认出改过名、换过位置的
}

// fileTree 是一个文件夹展开以后的清单（/peer/files 带 deep=1），备份整个文件夹用。
type fileTree struct {
	Files   []fileEntry       `json:"files"`
	Skipped []string          `json:"skipped,omitempty"` // 读不了的子文件夹，不说的话对方会以为备份是完整的
	Owners  map[string]string `json:"owners,omitempty"`  // “备份”里的文件夹本来是谁的：文件夹名 -> 设备 ID，见 sources
	Err     string            `json:"err,omitempty"`     // 列到一半出的错：空行已经送出去，改不了状态码了
}

var errNoFile = errors.New("文件或文件夹不存在，可能已经被对方移走或删除")

// sharePath 检查同事请求的相对路径，返回给 os.Root 用的路径（根目录是 "."）。
// 跳出共享文件夹由 os.Root 挡住；这里再挡住隐藏文件和批注同步文件夹。
func sharePath(p string) (string, error) {
	if p == "" || p == "." {
		return ".", nil
	}
	parts := strings.Split(p, "/")
	for i, c := range parts {
		if c == "" || c == "." || c == ".." || store.HiddenName(c) || (i == 0 && store.IsSyncDir(c)) ||
			// Windows 上 \ 也是分隔符、: 能指到文件的附加数据流，都不许出现在一段路径里
			(runtime.GOOS == "windows" && strings.ContainsAny(c, `\:`)) {
			return "", errNoFile
		}
	}
	return path.Join(parts...), nil
}

// 仅已打开的项目提供文件，切换目录时始终从已就绪的批注库确定根目录。
func (pj *Project) fileShareOn() bool { return pj.getStore() != nil }

func (pj *Project) openShareRoot(w http.ResponseWriter) *os.Root {
	if st := pj.getStore(); st != nil {
		if root, err := os.OpenRoot(filepath.Dir(st.Dir())); err == nil {
			return root
		}
	}
	http.Error(w, "对方的共享文件夹暂时打不开", http.StatusServiceUnavailable)
	return nil
}

// nestedProject 判断一个子文件夹是不是别的项目的。读不了的文件夹看不出来，store.NestedProject 会当成是（宁可不给看），
// 这里单独报出来：备份时要告诉对方漏了哪个文件夹。
func nestedProject(root *os.Root, p string) (bool, error) {
	if _, err := root.Stat(path.Join(p, store.SyncDirName)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return store.NestedProject(filepath.Join(root.Name(), p)), nil
}

func visiblePath(root *os.Root, rel string) bool {
	for p := rel; p != "."; p = path.Dir(p) {
		st, err := root.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if st.IsDir() {
			// 选中的这个文件夹本身读不了的，留给后面去说清楚
			if nested, err := nestedProject(root, p); nested || err != nil && p != rel {
				return false
			}
		}
	}
	return true
}

func entryOf(rel string, info fs.FileInfo) fileEntry {
	e := fileEntry{Name: info.Name(), Path: rel, Dir: info.IsDir(), MTime: info.ModTime().UnixMilli()}
	if !e.Dir {
		e.Size = info.Size()
	}
	return e
}

// listShare 列出一层文件夹。符号链接不列出。
func listShare(root *os.Root, rel string) ([]fileEntry, error) {
	f, err := root.Open(rel)
	if err != nil {
		return nil, errNoFile
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, errNoFile
	}
	out := []fileEntry{}
	for _, d := range entries {
		if store.HiddenName(d.Name()) || (rel == "." && store.IsSyncDir(d.Name())) || !(d.Type().IsRegular() || d.IsDir()) {
			continue
		}
		if d.IsDir() && store.NestedProject(filepath.Join(root.Name(), rel, d.Name())) {
			continue
		}
		info, err := d.Info()
		if err != nil {
			continue
		}
		out = append(out, entryOf(path.Join(rel, d.Name()), info))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// walkShare 把一个文件夹展开成里面所有文件的清单；rel 是文件时就只有它自己。读不了的子文件夹记在 Skipped 里。
// beat 每看一项调用一次，见 heartbeat。
func walkShare(ctx context.Context, root *os.Root, rel string, beat func()) (*fileTree, error) {
	info, err := root.Stat(rel)
	if err != nil {
		return nil, errNoFile
	}
	if !info.IsDir() {
		return &fileTree{Files: []fileEntry{entryOf(rel, info)}}, nil
	}
	tree := &fileTree{Files: []fileEntry{}}
	unreadable := func(p string, err error) {
		if !errors.Is(err, fs.ErrNotExist) { // 刚好被删掉的不算
			tree.Skipped = append(tree.Skipped, p)
			log.Printf("同事要备份的 %s 读不了：%v", p, err)
		}
	}
	err = fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err() // 对方不等了
		}
		beat()
		if err != nil {
			unreadable(p, err)
			return nil
		}
		if p != rel && (store.HiddenName(d.Name()) || store.IsSyncDir(p)) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			nested, err := nestedProject(root, p)
			if err != nil {
				unreadable(p, err)
			}
			if nested || err != nil {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			unreadable(p, err)
			return nil
		}
		if len(tree.Files) == maxDeepFiles {
			return errors.New("这个文件夹里的文件超过 5 万个，请进去分开备份")
		}
		tree.Files = append(tree.Files, entryOf(p, info))
		return nil
	})
	return tree, err
}

// peerFiles 列出共享文件夹里的一层；带 deep=1 时把选中的文件夹展开成文件清单，备份整个文件夹用。
func (pj *Project) peerFiles(w http.ResponseWriter, r *http.Request) {
	rel, err := sharePath(r.URL.Query().Get("path"))
	if err != nil {
		httpErr(w, err, http.StatusNotFound)
		return
	}
	root := pj.openShareRoot(w)
	if root == nil {
		return
	}
	defer root.Close()
	if !visiblePath(root, rel) {
		httpErr(w, errNoFile, http.StatusNotFound)
		return
	}
	var list any
	alive := newHeartbeat(w)
	if r.URL.Query().Get("deep") == "1" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var tree *fileTree
		if tree, err = walkShare(r.Context(), root, rel, alive.beat); err == nil {
			pj.labelTree(tree, rel)
		} else if alive.sent {
			tree, err = &fileTree{Err: logged(err).Error()}, nil
		}
		list = tree
	} else {
		list, err = listShare(root, rel)
	}
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errNoFile) {
			code = http.StatusNotFound
		}
		httpErr(w, err, code)
		return
	}
	writeJSON(w, list)
}

// labelTree 给展开的清单补上程序已经知道的：媒体的指纹，和“备份”里的文件夹本来是谁的。
func (pj *Project) labelTree(tree *fileTree, rel string) {
	known := map[string]*media.VideoInfo{}
	for _, v := range pj.videos.List() {
		known[path.Join(v.Dir, v.Name)] = v
	}
	for i := range tree.Files {
		f := &tree.Files[i]
		if v := known[f.Path]; v != nil && v.Size == f.Size && v.ModTime == f.MTime {
			f.FP = v.FP
		}
	}
	if rel == store.BackupDirName || strings.HasPrefix(rel, store.BackupDirName+"/") {
		tree.Owners = pj.getSources().owners()
	}
}

// peerFile 把一个文件交给同事。支持 Range，断了能从断点接着下；带 Last-Modified，
// 续传时对方用 If-Range 判断文件有没有被改过，改过就从头下。
func (pj *Project) peerFile(w http.ResponseWriter, r *http.Request) {
	rel, err := sharePath(r.URL.Query().Get("path"))
	if err != nil || rel == "." {
		httpErr(w, errNoFile, http.StatusNotFound)
		return
	}
	root := pj.openShareRoot(w)
	if root == nil {
		return
	}
	defer root.Close()
	if !visiblePath(root, rel) {
		httpErr(w, errNoFile, http.StatusNotFound)
		return
	}
	f, err := root.Open(rel)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("同事要的文件 %s 打不开：%v", rel, err)
		}
		httpErr(w, errNoFile, http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		httpErr(w, errNoFile, http.StatusNotFound)
		return
	}
	if serveChecksum(w, r, f) {
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
