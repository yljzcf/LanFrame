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

// 用户自己要删备份：列表上的“移除备份”删一个（removeBackup），“传输”里的“清理”把原件已不在或暂时无法确认的列出来，选着一起删（leftovers）。
// 都是移到废纸篓，只动“备份”文件夹里的，以后不再自动备份。

// leftover 是一个原件已不在或暂时无法确认的备份。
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
func (pj *Project) cleanLeftovers(fps []string, res *cleanResult) {
	if err := pj.checkShare(); err != nil {
		res.warn(err)
		return
	}
	var list []*media.VideoEntry
	for _, x := range pj.leftovers() {
		if slices.Contains(fps, x.FP) {
			list = append(list, x.VideoEntry)
		}
	}
	pj.trashCopies(list, res)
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
	var res cleanResult
	for _, pj := range a.active() {
		var fps []string
		for _, x := range body {
			if x.Project == pj.id {
				fps = append(fps, x.FP)
			}
		}
		if len(fps) > 0 {
			pj.cleanLeftovers(fps, &res)
		}
	}
	writeJSON(w, res)
}

type cleanResult struct {
	Moved   int    `json:"n"`
	Changed int    `json:"changed,omitempty"`
	Missing int    `json:"missing,omitempty"`
	Note    string `json:"note,omitempty"`
}

func (r *cleanResult) warn(err error) {
	if err != nil && r.Note == "" {
		r.Note = explain(err).Error()
	}
}

// removeBackup 是列表上的“移除备份”：把 owner 的一个文件在本机的备份移到废纸篓，不管原主人那里还有没有。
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
	var res cleanResult
	pj.trashCopies(list, &res)
	if res.Note != "" {
		return errors.New(res.Note)
	}
	if res.Changed > 0 {
		return errors.New("文件在本机改过，已经保留")
	}
	if res.Missing > 0 {
		pj.rescanSoon()
		return unsaved(pj.auto.skipFP(fp))
	}
	return nil
}

// 旧版没有把完整校验值记入备份归属，传输记录仍在时可以从那里取。
func (pj *Project) backupDigest(fp, path string) string {
	if sum := pj.getBackups().Digest(fp); sum != "" {
		return sum
	}
	d := pj.app.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, j := range d.jobs {
		if j.Project != pj.id {
			continue
		}
		for _, f := range j.Files {
			if (j.FP == fp || f.FP == fp) && f.Local == path && f.Done && f.Wrote && f.Digest != "" {
				return f.Digest
			}
		}
	}
	return ""
}

// trashCopies 把核对过的备份移到废纸篓，分别报告变动、找不到和无法确认的文件。
func (pj *Project) trashCopies(list []*media.VideoEntry, res *cleanResult) {
	root := filepath.Join(pj.config().ShareDir, store.BackupDirName)
	var moved []string
	for _, v := range list {
		at := pj.videos.Get(v.FP)
		if at == nil {
			res.Missing++
			continue
		}
		f := &dlFile{Local: at.Path(), Size: at.Size, FP: v.FP, Digest: pj.backupDigest(v.FP, at.Path())}
		before, err := checkedCopy(root, f)
		switch {
		case errors.Is(err, os.ErrNotExist):
			res.Missing++
			continue
		case err != nil:
			res.warn(err)
			continue
		case before == nil:
			res.Changed++
			continue
		}
		if e := pj.trashFreed(root, f.Local, before); e != nil {
			log.Printf("%s 没能移到%s：%v", at.Path(), platform.TrashName, e)
			if errors.Is(e, platform.ErrTrashCanceled) {
				res.warn(fmt.Errorf("你点了取消，「%s」没有动", v.Name))
			} else {
				res.warn(fmt.Errorf("「%s」没能移到%s，请检查文件是否变化、被占用或没有权限", v.Name, platform.TrashName))
			}
			continue
		}
		moved = append(moved, at.Path())
		if err := pj.auto.skipFP(v.FP); err != nil {
			res.warn(fmt.Errorf("文件已移走，但未能保存停止自动备份的设置：%v", explain(err)))
		}
		res.warn(unsaved(pj.app.dl.drop(func(j *dlJob) bool { // 传输里那一条也不用留着了
			return j.Project == pj.id && j.FP == v.FP && !j.Restore && j.finished() && j.active == 0 && !j.removing
		})))
	}
	removeEmptyDirs(root, root, moved)
	if len(moved) > 0 {
		log.Printf("把 %d 个备份移到了%s，比如 %s", len(moved), platform.TrashName, moved[0])
		pj.rescanSoon()
	}
	res.Moved += len(moved)
}

// trashFreed 移到废纸篓，文件还被占着时多等一会儿：Windows 上正在播放的文件移不走，网页放开它以后，程序这边要过一下才关上。
func (pj *Project) trashFreed(root, path string, before os.FileInfo) error {
	for try := 0; ; try++ {
		if !pj.stillChecked(root, path, before) {
			return errors.New("文件或备份位置已经变化")
		}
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
