package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/store"
)

// 每台电脑只有一个保存位置：「资产库」文件夹，里面的「内部审片」放各个审片项目。
//
//   - 升级上来的人已经有项目：在最近用的那个项目所在的位置建「资产库」，把项目挪进去，只做一次；
//   - 还没有项目的人，由他在网页上选放在哪，默认是桌面；
//   - 挪动只改名、不复制，不在同一块硬盘上的留在原处。没挪成的（文件被占用、没有权限）下次启动再试。
//
// 挪动在程序刚打开、共享文件夹还没打开时做，这时没有任何东西在读写。要挪哪一个先记在 moving.json 里，
// 挪到一半断电，下次启动接着做完。

const (
	homeName   = "资产库"
	movingName = "moving.json"
)

type moving struct {
	Project string `json:"project"`
	From    string `json:"from"`
	To      string `json:"to"`
}

func (a *App) movingPath() string { return filepath.Join(a.dataDir, movingName) }

// settleHome 在程序刚打开时叫一次。
func (a *App) settleHome() {
	if !a.libraryOn() {
		return // 还没开放，和没有资产库时一样
	}
	a.projMu.Lock()
	defer a.projMu.Unlock()
	if err := a.finishMove(); err != nil { // 上次挪到一半，还没收好尾：先不做别的，免得把记号盖掉
		log.Printf("上次没挪完的项目还没有收好尾，下次启动再试：%v", err)
		a.notice.add("有项目挪了位置，设置还没能保存：" + explain(err).Error() + "。文件都在「资产库」的「内部审片」里，下次启动会再试。")
		return
	}
	if a.config().LibraryDir == "" {
		root := a.homeAt
		if root == "" && a.isLibraryAdmin() {
			root = a.oldLib // 以前的资产库就在那里，接着用同一个文件夹
		}
		if root == "" {
			root = a.guessHome()
		}
		if root == "" {
			return // 没有项目，或者项目的文件夹都不在：等用户自己选，或者下次再说
		}
		if err := a.makeHome(root); err != nil {
			log.Printf("没能建「资产库」文件夹 %s：%v", root, err)
			a.notice.add("没能建「资产库」文件夹（" + root + "）：" + explain(err).Error() + "。下次启动会再试，审片照常能用。")
			return
		}
	}
	a.moveProjects()
	a.tryLibrary()
	a.importOnce()
}

// guessHome 是「资产库」该建在哪：最近用的那个项目旁边。
func (a *App) guessHome() string {
	var best string
	var last time.Time
	for _, c := range a.config().Projects {
		if st, err := os.Stat(c.ShareDir); c.ShareDir == "" || err != nil || !st.IsDir() {
			continue
		}
		used := time.Unix(1, 0)
		for _, name := range []string{"opened.json", "inbox.json"} { // 看过文件、看过提醒时会写
			if st, err := os.Stat(filepath.Join(a.projectDir(c.ID), name)); err == nil && st.ModTime().After(used) {
				used = st.ModTime()
			}
		}
		if !used.Before(last) {
			best, last = filepath.Dir(c.ShareDir), used
		}
	}
	if best == "" {
		return ""
	}
	root, err := a.homeIn(best)
	if err != nil {
		log.Printf("没有定下「资产库」放在哪：%v", err)
	}
	return root
}

// homeIn 是在 dir 里的「资产库」。dir 自己就是一个的话直接用；名字被某个项目的文件夹占了，就换一个。
func (a *App) homeIn(dir string) (string, error) {
	if _, err := os.Stat(library.MetaDir(dir)); err == nil {
		return dir, nil
	}
	for _, c := range a.config().Projects { // 会把整个资产库分享给项目里的人
		if c.ShareDir != "" && inside(realPath(c.ShareDir), realPath(dir)) {
			return "", fmt.Errorf("这里在项目「%s」的文件夹里面，请选别的位置", c.Name)
		}
	}
	root := filepath.Join(dir, homeName)
	for n := 2; ; n++ {
		taken := slices.ContainsFunc(a.config().Projects, func(c ProjectConfig) bool {
			return c.ShareDir != "" && inside(realPath(c.ShareDir), realPath(root))
		})
		if st, err := os.Stat(root); !taken && (err != nil || st.IsDir()) {
			return root, nil
		}
		root = filepath.Join(dir, fmt.Sprintf("%s (%d)", homeName, n))
	}
}

// makeHome 建好「资产库」文件夹，记进配置。
func (a *App) makeHome(root string) error {
	if err := os.MkdirAll(filepath.Join(root, library.ReviewDir), 0o755); err != nil {
		return err
	}
	if err := a.openLibrary(root, true); err != nil {
		return err
	}
	log.Printf("「资产库」文件夹：%s", root)
	return a.editConfig(func(c *Config) {
		c.LibraryDir = root
		for i := range c.Projects {
			c.Projects[i].ToMove = true
		}
	})
}

// moveProjects 把还没挪的项目挪进「内部审片」。
func (a *App) moveProjects() {
	root := a.config().LibraryDir
	home := filepath.Join(root, library.ReviewDir)
	var moved, waiting []string
	for _, c := range a.config().Projects {
		if !c.ToMove {
			continue
		}
		if c.ShareDir == "" || inside(realPath(root), realPath(c.ShareDir)) {
			a.doneMoving(c.ID)
			continue
		}
		err := a.moveProject(c, home)
		switch {
		case err == nil:
			moved = append(moved, "「"+c.Name+"」")
		case crossDisk(err):
			log.Printf("项目「%s」在另一块硬盘上，留在 %s", c.Name, c.ShareDir)
			a.notice.add("项目「" + c.Name + "」和「资产库」不在同一块硬盘上，留在原处（" + c.ShareDir + "），照常能用。")
			a.doneMoving(c.ID)
		case errors.Is(err, fs.ErrNotExist):
			waiting = append(waiting, "「"+c.Name+"」的文件夹现在找不到")
		default:
			log.Printf("项目「%s」没有挪成：%v", c.Name, err)
			waiting = append(waiting, "「"+c.Name+"」"+explain(err).Error())
		}
		if _, err := os.Stat(a.movingPath()); err == nil {
			break // 还有没收好尾的，后面的下次再挪
		}
	}
	if len(moved) > 0 {
		a.notice.add("审片项目" + strings.Join(moved, "") + "已经挪进「资产库」文件夹（" + home + "）。文件和批注都没有变；剪辑软件里用到这些文件的工程，下次打开时要重新链接一次素材。")
	}
	if len(waiting) > 0 {
		a.notice.add("有项目还没挪进「资产库」文件夹，照常能用，下次启动会再试：" + strings.Join(waiting, "；"))
	}
}

func (a *App) doneMoving(id string) {
	if err := a.editConfig(func(c *Config) {
		if p := c.project(id); p != nil {
			p.ToMove = false
		}
	}); err != nil {
		log.Printf("保存设置失败：%v", err)
	}
}

func crossDisk(err error) bool {
	const winNotSameDevice = syscall.Errno(17)
	return errors.Is(err, syscall.EXDEV) && !isWindows || isWindows && errors.Is(err, winNotSameDevice)
}

func (a *App) moveProject(c ProjectConfig, home string) error {
	if _, err := os.Stat(c.ShareDir); err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	name := filepath.Base(c.ShareDir)
	to := filepath.Join(home, name)
	for n := 2; ; n++ {
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			break
		}
		to = filepath.Join(home, fmt.Sprintf("%s (%d)", name, n))
	}
	if err := store.SaveJSON(a.movingPath(), moving{c.ID, c.ShareDir, to}); err != nil {
		return err
	}
	if err := store.Rename(c.ShareDir, to, 2*time.Second); err != nil {
		os.Remove(a.movingPath())
		return err
	}
	log.Printf("项目「%s」从 %s 挪到了 %s", c.Name, c.ShareDir, to)
	if err := a.finishMove(); err != nil { // 设置存不下来：挪回去，不然下次打开找不到
		if back := store.Rename(to, c.ShareDir, 2*time.Second); back != nil {
			return fmt.Errorf("%w：%w", errHalfMoved, err)
		}
		os.Remove(a.movingPath())
		return err
	}
	return nil
}

// errHalfMoved：文件夹挪了，设置没存成，也挪不回去。记号留着，下次启动接着做，这之前不能再挪别的。
var errHalfMoved = errors.New("挪了一半")

// finishMove 做完挪动后面的事：配置、备份任务都改成新的位置。上次做到一半的，启动时也从这里接着。
func (a *App) finishMove() error {
	var m moving
	if err := store.LoadJSON(a.movingPath(), &m); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, store.ErrDamaged) {
			return nil
		}
		return err
	}
	_, errFrom := os.Stat(m.From)
	if st, err := os.Stat(m.To); err != nil || !st.IsDir() || errFrom == nil { // 还没改名就断了，当作没有开始
		os.Remove(a.movingPath())
		return nil
	}
	if err := a.pointProjects(m.From, m.To, m.Project); err != nil {
		return err
	}
	os.Remove(a.movingPath())
	return nil
}

// pointProjects 把 from 里的项目改成指向 to 里的。only 不是空的时候只改这一个。
func (a *App) pointProjects(from, to, only string) error {
	var done []string
	err := a.editConfig(func(c *Config) {
		for i := range c.Projects {
			p := &c.Projects[i]
			if (only != "" && p.ID != only) || !inside(from, p.ShareDir) {
				continue
			}
			p.OldDirs = append(slices.DeleteFunc(p.OldDirs, func(d string) bool { return d == p.ShareDir }), p.ShareDir)
			p.ShareDir, p.ToMove = rebase(p.ShareDir, from, to), false
			done = append(done, p.ID)
		}
	})
	if err != nil {
		return err
	}
	if only != "" {
		done = []string{only} // 上次已经改好了配置，还没来得及改任务
	}
	return a.dl.relocate(done, from, to)
}

// rebase 把 from 里的路径换成 to 里的，不在 from 里的原样返回。
func rebase(path, from, to string) string {
	if path == "" || !inside(from, path) {
		return path
	}
	return filepath.Clean(to + path[len(from):])
}

// relocate 改备份任务里记着的完整路径，没传完的接着传。
func (d *downloads) relocate(projects []string, from, to string) error {
	d.mu.Lock()
	for _, j := range d.jobs {
		if !slices.Contains(projects, j.Project) {
			continue
		}
		j.Local = rebase(j.Local, from, to)
		for _, f := range j.Files {
			f.Local = rebase(f.Local, from, to)
		}
		if j.Err == movedBackupMessage {
			j.Err, j.DoneAt = "", 0
		}
		j.changed, d.dirty = true, true
	}
	d.mu.Unlock()
	return d.save()
}

// useHome 是用户自己选的位置：第一次建，或者把整个「资产库」文件夹挪走以后重新指给程序。
func (a *App) useHome(dir string) error {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return errors.New("选的文件夹不存在")
	}
	dir = filepath.Clean(dir)
	old := a.config().LibraryDir
	if old == "" {
		root, err := a.homeIn(dir)
		if err != nil {
			return err
		}
		if err := a.makeHome(root); err != nil {
			return err
		}
		return nil // 已经有的项目下次启动时再挪，现在可能正在用
	}
	if _, err := os.Stat(library.MetaDir(old)); err == nil {
		return errors.New("「资产库」还在原来的位置（" + old + "）。要换地方的话，先退出程序，把整个文件夹挪过去，再打开程序来选")
	}
	if _, err := os.Stat(library.MetaDir(dir)); err != nil {
		return errors.New("这里不是原来的「资产库」文件夹，请选里面有“" + library.SavedDir + "”和“" + library.ReviewDir + "”的那一个")
	}
	if err := a.pointProjects(old, dir, ""); err != nil {
		return err
	}
	if err := a.editConfig(func(c *Config) { c.LibraryDir = dir }); err != nil {
		return err
	}
	return a.openLibrary(dir, false)
}

func (a *App) apiLibraryHome(w http.ResponseWriter, r *http.Request) {
	var body struct{ Dir string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	if body.Dir == "" { // 默认放桌面
		body.Dir = store.DesktopDir()
	}
	reply(w, a.useHome(body.Dir))
}
