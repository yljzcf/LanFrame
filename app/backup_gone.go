package main

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 原主人删掉了、同事还存着备份的文件。先问原主人，再问存着备份的人，次序不能反：
// 同时问的话，备份的人可能先把唯一的一份清掉，误删的就找不回来了。
//
//  1. 原主人那边（lost）：问是不是误删。恢复的话，从同事的备份里拿回来，放回“分享”（fetchCopy）；
//     确认不用恢复的记在 dropped.json，以后不再问。
//  2. 确认过的指纹跟着项目信息发给同事（projectView.Dropped）。没回答、选了恢复的不发。
//  3. 备份的人那边（unwanted）：收到以后才问要不要清理。清理是移到废纸篓；要留着的记在 kept.json，以后不再问。

const maxDropped = 1000 // 一次最多告诉同事这么多个，清理掉一批再接着

// lost 是自己分享过、现在没了，而在线的同事还存着备份的文件，Holders 是谁存着。用户已经回答过的不算。
func (pj *Project) lost() []*media.VideoEntry {
	out := []*media.VideoEntry{}
	if pj.getStore() == nil || pj.scanning() || !pj.dropped.ready() {
		return out // 共享文件夹打不开、自己的文件还没查完，不能当成没了
	}
	me, share := pj.app.me().ID, pj.config().ShareDir
	if !slices.ContainsFunc(pj.peers(), func(p Peer) bool {
		return p.Online && slices.ContainsFunc(p.Videos, func(v *media.VideoEntry) bool {
			return v.Origin == me && pj.videos.Get(v.FP) == nil && !pj.dropped.has(v.FP)
		})
	}) {
		return out // 网页每 2 秒问一次，平时到这里就够了
	}
	fetching := pj.app.dl.listed(pj.id, share)
	mine, _ := pj.videoView()
	for _, v := range mine {
		// 用同名文件又导出过的（Old）是换了新的，不是删了。那个位置上还有文件的，多半正在重新导出，还没写完
		if v.Backup && len(v.Holders) > 0 && !pj.dropped.has(v.FP) && !fetching[v.FP] && !fileExists(filepath.Join(share, filepath.FromSlash(path.Join("/", v.Dir, v.Name)))) {
			out = append(out, v)
		}
	}
	return out
}

// droppedList 是要告诉同事的：自己确认不要了、还有人存着备份的文件。
func (pj *Project) droppedList() []string {
	if pj.getStore() == nil || pj.scanning() || !pj.dropped.ready() {
		return nil
	}
	me, seen, out := pj.app.me().ID, map[string]bool{}, []string(nil)
	for _, p := range pj.peers() {
		for _, v := range p.Videos {
			if v.Origin == me && !seen[v.FP] && pj.dropped.has(v.FP) && pj.videos.Get(v.FP) == nil && len(out) < maxDropped {
				seen[v.FP] = true
				out = append(out, v.FP)
			}
		}
	}
	return out
}

// noteReturned：确认不要了的文件又放回来了，以前的回答不再算数，以后再删还要问。
func (pj *Project) noteReturned() {
	var back []string
	pj.dropped.mu.Lock()
	for fp := range pj.dropped.m {
		if pj.videos.Get(fp) != nil {
			back = append(back, fp)
		}
	}
	pj.dropped.mu.Unlock()
	if len(back) > 0 {
		pj.dropped.change(func(m map[string]bool) {
			for _, fp := range back {
				delete(m, fp)
			}
		})
	}
}

// unwanted 是自己存着的备份里，原主人已经删掉、并且确认不用恢复的。用户说过要留着的不算。
func (pj *Project) unwanted() []*media.VideoEntry {
	out := []*media.VideoEntry{}
	dropped := map[string]map[string]bool{} // 原主人 -> 指纹
	for _, p := range pj.peers() {
		for _, fp := range p.dropped {
			if hasFile(&p, fp) {
				continue // 他又放回来了
			}
			if dropped[p.ID] == nil {
				dropped[p.ID] = map[string]bool{}
			}
			dropped[p.ID][fp] = true
		}
	}
	if len(dropped) == 0 || !pj.kept.ready() {
		return out
	}
	for _, v := range pj.listing() {
		if v.Origin == "" || !dropped[v.Origin][v.FP] || pj.kept.has(v.FP) {
			continue
		}
		if at := pj.videos.Get(v.FP); at != nil && inBackupDir(at.Dir) { // 自己挪到别处用着的不动
			out = append(out, v)
		}
	}
	return out
}

// restorePath 是恢复一个自己的文件时放在哪：“分享”里原来的位置。原来放在“分享”外面的也放进“分享”。
// rel 是同事的备份里记着的位置，每一段都清理过，不会跑到“分享”外面去。
func restorePath(share, rel string) string {
	parts := strings.Split(rel, "/")
	if parts[0] == store.OutDirName && len(parts) > 1 {
		parts = parts[1:]
	}
	at := filepath.Join(share, store.OutDirName)
	for _, p := range parts {
		if p != "" {
			at = filepath.Join(at, safeName(p))
		}
	}
	return at
}

// restore 从同事的备份里恢复几个自己的文件，返回开始了几个。
func (pj *Project) restore(fps []string) (n int, err error) {
	for _, fp := range fps {
		e := errors.New("文件信息不完整")
		if media.ValidFP(fp) {
			e = pj.fetchCopy(pj.app.me().ID, fp, false)
		}
		if e == nil {
			n++
		}
		err = cmp.Or(err, e)
	}
	return n, err
}

// drop 记下几个自己的文件不是误删、不用恢复，并告诉同事。
func (pj *Project) drop(fps []string) error {
	fps = slices.DeleteFunc(slices.Clone(fps), func(fp string) bool { return pj.videos.Get(fp) != nil })
	err := pj.dropped.add(fps...)
	pj.news()
	return unsaved(err)
}

// clean 把几个原主人不要了的备份移到废纸篓，返回移走了几个。只动现在仍然符合的，扫描以后又改动过的不动。
func (pj *Project) clean(fps []string) (n int, err error) {
	if err := pj.checkShare(); err != nil {
		return 0, err
	}
	var moved []string
	for _, v := range pj.unwanted() {
		at := pj.videos.Get(v.FP)
		if !slices.Contains(fps, v.FP) || at == nil {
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
		if e := trashPath(at.Path()); e != nil { // 系统给的原因可能是英文
			log.Printf("%s 没能移到%s：%v", at.Path(), platform.TrashName, e)
			err = cmp.Or(err, fmt.Errorf("「%s」没能移到%s，可能正被别的程序占用，或者没有权限", v.Name, platform.TrashName))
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
		log.Printf("清理了 %d 个原主人已经不要了的备份，比如 %s", len(moved), moved[0])
		pj.rescanSoon()
	}
	return len(moved), err
}

// apiGone 是用户对这些文件的回答：restore 恢复、drop 不用恢复（原主人），clean 清理、keep 留着（存着备份的人）。
func (pj *Project) apiGone(w http.ResponseWriter, r *http.Request) {
	var body struct{ FPs []string }
	if err := readJSON(r, &body); err != nil || len(body.FPs) == 0 {
		httpErr(w, errors.New("没有选中文件"), http.StatusBadRequest)
		return
	}
	var n int
	var err error
	switch r.PathValue("action") {
	case "restore":
		n, err = pj.restore(body.FPs)
	case "drop":
		err = pj.drop(body.FPs)
	case "clean":
		n, err = pj.clean(body.FPs)
	case "keep":
		err = unsaved(pj.kept.add(body.FPs...))
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if n > 0 {
			err = fmt.Errorf("有 %d 个已经处理了，其余的没成功：%v", n, explain(err))
		}
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]int{"n": n})
}
