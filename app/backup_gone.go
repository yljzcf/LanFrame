package main

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 原主人删掉了、同事还存着备份的文件。先问原主人，再问存着备份的人，次序不能反：
// 同时问的话，备份的人可能先把唯一的一份清掉，误删的就找不回来了。
//
//  1. 原主人那边（lost）：问是不是误删。也可以在列表里选中它，点「通知」，直接请同事清理。恢复的话，从同事的备份里拿回来，放回“分享”（fetchCopy）；
//     确认不用恢复的记在 dropped.json，以后不再问。
//  2. 确认过的指纹跟着项目信息发给同事（projectView.Dropped）。没回答、选了恢复的不发。
//  3. 备份的人那边（unwanted）：收到以后才问要不要清理，没开着网页的弹一条系统通知（pushGone）。清理是移到废纸篓；要留着的记在 kept.json，以后不再问。
//
// 这是程序主动问的次序。存着备份的人自己要删，随时可以，见 backup_clean.go，网页会先说清楚原主人回答了没有。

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

// unwanted 是要问用户清不清理的：原主人不要了的备份，用户说过要留着的不算。
func (pj *Project) unwanted() []*media.VideoEntry { return pj.unanswered(pj.disowned()) }

func (pj *Project) unanswered(list []*media.VideoEntry) []*media.VideoEntry {
	if len(list) == 0 || !pj.kept.ready() {
		return []*media.VideoEntry{}
	}
	return slices.DeleteFunc(slices.Clone(list), func(v *media.VideoEntry) bool { return pj.kept.has(v.FP) })
}

// pushGone 告诉存着备份的人，原主人不要了、可以清理了。正看着这个项目的，网页顶部已经写着；每个文件只弹一次。
func (a *App) pushGone(now time.Time, state platform.PermState) {
	p := &a.push
	p.mu.Lock()
	watching := ""
	if now.Sub(p.watched) < watchGap {
		watching = p.project
	}
	p.mu.Unlock()
	for _, pj := range a.active() {
		if !pj.pushed.ready() {
			continue
		}
		fresh := slices.DeleteFunc(pj.unwanted(), func(v *media.VideoEntry) bool { return pj.pushed.has(v.FP) })
		if len(fresh) == 0 || watching != pj.id && (watching != "" || state != platform.PermOK) {
			continue
		}
		var fps []string
		for _, v := range fresh {
			fps = append(fps, v.FP)
		}
		if pj.pushed.add(fps...) != nil || watching == pj.id {
			continue
		}
		n := platform.Note{ID: goneNote + pj.id, Title: "有备份可以清理了", Sub: pj.config().Name, Body: fmt.Sprintf("「%s」的原主人不要它了，你可以清理或保留", fresh[0].Name)}
		if len(fresh) > 1 {
			n.Body = fmt.Sprintf("「%s」等 %d 个文件的原主人不要它们了，你可以清理或保留", fresh[0].Name, len(fresh))
		}
		if err := postNote(n); err != nil {
			log.Printf("系统通知没弹出来：%v", err)
		}
	}
}

const goneNote = "gone:" // 后面是项目，点了打开清理的窗口，见 noteLink

// disowned 是自己存着的备份里，原主人已经删掉、并且确认不用恢复的。
func (pj *Project) disowned() []*media.VideoEntry {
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
	if len(dropped) == 0 {
		return out
	}
	for _, v := range pj.listing() {
		if v.Origin == "" || !dropped[v.Origin][v.FP] {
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
		if err = pj.checkShare(); err == nil {
			var res cleanResult
			pj.trashCopies(slices.DeleteFunc(pj.unwanted(), func(v *media.VideoEntry) bool { return !slices.Contains(body.FPs, v.FP) }), &res)
			writeJSON(w, res)
			return
		}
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
