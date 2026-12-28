package main

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 用户自己要删备份：列表上的“取消备份”删一个（removeBackup），“传输”里的“清理”把原主人那边已经没有的列出来，选着一起删（leftovers）。
// 都是移到废纸篓，只动“备份”文件夹里的，以后不再自动备份。

// leftover 是一个原主人那边已经没有的备份。
type leftover struct {
	*media.VideoEntry
	Project   string   `json:"project"`
	Owner     string   `json:"owner"`
	OwnerName string   `json:"ownerName"`
	Why       string   `json:"why"`            // 见 whyLeft
	Others    []string `json:"others"`         // 除了本机，在线的还有谁存着
	Kept      bool     `json:"kept,omitempty"` // 问过要不要清理，用户说留着
}

// 原主人那边为什么没有。只有 disowned 是他亲口说不要了的，别的都可能还用得着
const (
	leftDisowned = "disowned" // 他删了，并且确认不用恢复
	leftOld      = "old"      // 他用同名文件又导出过，这是更早的一份
	leftLost     = "lost"     // 他的列表里没有了，还没说是不是误删
	leftUnknown  = "unknown"  // 他不在线，或者列表还没取到，分不清删没删
)

func (pj *Project) leftovers() []leftover {
	out := []leftover{}
	if pj.getStore() == nil {
		return out
	}
	gone := map[string]bool{}
	for _, v := range pj.disowned() {
		gone[v.FP] = true
	}
	sure := map[string]bool{} // 现在说得准有哪些文件的人
	for _, p := range pj.peers() {
		sure[p.ID] = p.Online && !p.Scanning && p.Videos != nil
	}
	_, peers := pj.videoView()
	for _, p := range peers {
		for _, v := range p.Videos {
			if !v.Local || !v.Backup && !v.Old {
				continue
			}
			if at := pj.videos.Get(v.FP); at == nil || !inBackupDir(at.Dir) {
				continue
			}
			x := leftover{VideoEntry: v, Project: pj.id, Owner: p.ID, OwnerName: p.Name, Why: leftUnknown, Kept: gone[v.FP] && pj.kept.has(v.FP)}
			switch {
			case gone[v.FP]:
				x.Why = leftDisowned
			case v.Old:
				x.Why = leftOld
			case sure[p.ID]:
				x.Why = leftLost
			}
			x.Others = slices.DeleteFunc(slices.Clone(v.Holders), func(name string) bool { return name == thisDevice })
			out = append(out, x)
		}
	}
	return out
}

// cleanLeftovers 把选中的移到废纸篓。原主人又放回来的不动。
func (pj *Project) cleanLeftovers(fps []string) (n int, err error) {
	if err := pj.checkShare(); err != nil {
		return 0, err
	}
	var list []*media.VideoEntry
	for _, x := range pj.leftovers() {
		if slices.Contains(fps, x.FP) {
			list = append(list, x.VideoEntry)
		}
	}
	return pj.trashCopies(list)
}

// apiLeftovers 列出所有项目里可以清理的：“传输”窗口本来就不分项目。
func (a *App) apiLeftovers(w http.ResponseWriter, r *http.Request) {
	out := []leftover{}
	for _, pj := range a.active() {
		out = append(out, pj.leftovers()...)
	}
	writeJSON(w, out)
}

func (a *App) apiCleanLeftovers(w http.ResponseWriter, r *http.Request) {
	var body []struct{ Project, FP string }
	if err := readJSON(r, &body); err != nil || len(body) == 0 {
		httpErr(w, errors.New("没有选中文件"), http.StatusBadRequest)
		return
	}
	n, err := 0, error(nil)
	for _, pj := range a.active() {
		var fps []string
		for _, x := range body {
			if x.Project == pj.id {
				fps = append(fps, x.FP)
			}
		}
		if len(fps) > 0 {
			m, e := pj.cleanLeftovers(fps)
			n, err = n+m, cmp.Or(err, e)
		}
	}
	if err != nil {
		if n > 0 {
			err = fmt.Errorf("有 %d 个已经清理了，其余的没成功：%v", n, explain(err))
		}
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]int{"n": n})
}

// removeBackup 是列表上的“取消备份”：把 owner 的一个文件在本机的备份移到废纸篓，不管原主人那里还有没有。
func (pj *Project) removeBackup(owner, fp string) error {
	if err := pj.checkShare(); err != nil {
		return err
	}
	list := slices.DeleteFunc(slices.Clone(pj.listing()), func(v *media.VideoEntry) bool { return v.FP != fp || v.Origin == "" || v.Origin != owner })
	at := pj.videos.Get(fp)
	switch {
	case len(list) == 0 || at == nil:
		return errors.New("你这里没有它的备份了")
	case !inBackupDir(at.Dir):
		return fmt.Errorf("「%s」不在“备份”文件夹里，是你自己放到别处的，没有动。不要的话，请自己到「%s」里删", at.Name, cmp.Or(strings.Trim(at.Dir, "./"), "共享文件夹"))
	}
	if !fileExists(at.Path()) { // 用户自己已经删了，列表还没跟上
		pj.auto.skipFP(fp)
		pj.rescanSoon()
		return nil
	}
	_, err := pj.trashCopies(list)
	return err
}

// trashCopies 把几个备份移到废纸篓，不再自动备份它们，返回移走了几个。扫描以后又改动过的不动。
func (pj *Project) trashCopies(list []*media.VideoEntry) (n int, err error) {
	var moved []string
	for _, v := range list {
		at := pj.videos.Get(v.FP)
		if at == nil {
			continue
		}
		st, e := os.Lstat(at.Path())
		switch {
		case e != nil:
			err = cmp.Or(err, e)
			continue
		case !sameFile(st, at.Size, at.ModTime):
			err = cmp.Or(err, fmt.Errorf("「%s」刚刚改动过，没有动", v.Name))
			continue
		}
		if e := trashFreed(at.Path()); e != nil { // 系统给的原因可能是英文
			log.Printf("%s 没能移到%s：%v", at.Path(), platform.TrashName, e)
			if errors.Is(e, platform.ErrTrashCanceled) {
				err = cmp.Or(err, fmt.Errorf("你点了取消，「%s」没有动", v.Name))
				continue
			}
			err = cmp.Or(err, fmt.Errorf("「%s」没能移到%s，可能同事正在看，或者被别的程序占用、没有权限", v.Name, platform.TrashName))
			continue
		}
		moved = append(moved, at.Path())
		pj.auto.skipFP(v.FP)                 // 自己清理掉的，不再自动备份
		pj.app.dl.drop(func(j *dlJob) bool { // 传输里那一条也不用留着了
			return j.Project == pj.id && j.FP == v.FP && !j.Restore && j.finished() && j.active == 0 && !j.removing
		})
	}
	root := filepath.Join(pj.config().ShareDir, store.BackupDirName)
	removeEmptyDirs(root, root, moved)
	if len(moved) > 0 {
		log.Printf("把 %d 个备份移到了%s，比如 %s", len(moved), platform.TrashName, moved[0])
		pj.rescanSoon()
	}
	return len(moved), err
}

// trashFreed 移到废纸篓，文件还被占着时多等一会儿：Windows 上正在播放的文件移不走，网页放开它以后，程序这边要过一下才关上。
func trashFreed(path string) error {
	for try := 0; ; try++ {
		err := trashPath(path)
		if err == nil || runtime.GOOS != "windows" || try == 10 || errors.Is(err, platform.ErrTrashCanceled) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (pj *Project) apiRemoveBackup(w http.ResponseWriter, r *http.Request) {
	var body struct{ Owner, FP string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	reply(w, pj.removeBackup(body.Owner, body.FP))
}
