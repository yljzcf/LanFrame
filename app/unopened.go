package main

import (
	"errors"
	"net/http"

	"lanreview/internal/media"
)

// 同事新放的、自己还没打开过的文件，在左侧列表里文件名加粗。只是个标记，不提醒，也不算进提醒的数字。
//
// 第一次见到一个人时，他已经有的文件不算新的，不然刚加入项目就是满屏的粗体。
// 打开过的文件（指纹）和见过的人（设备 ID）都记在 opened.json 里，只在本机用。两种标记长短不一样，不会混。

// noteFiles 记下第一次见到的人和他已经有的文件。跟着定时任务做，不等网页打开。
func (pj *Project) noteFiles() {
	if !pj.opened.ready() {
		return
	}
	var first []Peer
	for _, p := range pj.peers() {
		if p.listed && !pj.opened.has(p.ID) {
			first = append(first, p)
		}
	}
	if len(first) == 0 {
		return
	}
	pj.opened.change(func(m map[string]bool) {
		for _, p := range first {
			m[p.ID] = true
			for _, v := range p.Videos {
				if v.Origin == "" {
					m[v.FP] = true
				}
			}
		}
	})
}

// unopened 是每个同事新放的、还没打开过的文件：设备 ID -> 指纹。收起的成员也算，名字要加粗。
func (pj *Project) unopened() map[string][]string {
	out := map[string][]string{}
	if !pj.opened.ready() {
		return out
	}
	for _, p := range pj.peers() {
		if !pj.opened.has(p.ID) {
			continue
		}
		for _, v := range p.Videos {
			if v.Origin != "" || v.Missing || pj.opened.has(v.FP) {
				continue
			}
			if at := pj.videos.Get(v.FP); at != nil && !inBackupDir(at.Dir) {
				continue // 自己也有的，比如就是自己给他的
			}
			out[p.ID] = append(out[p.ID], v.FP)
		}
	}
	return out
}

// apiOpened：用户打开了 owner 的一个文件。看了新的版本，更早的版本也不用再标着。
func (pj *Project) apiOpened(w http.ResponseWriter, r *http.Request) {
	var body struct{ Owner, FP string }
	if err := readJSON(r, &body); err != nil || !media.ValidFP(body.FP) {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	seen := []string{body.FP}
	for _, p := range pj.peers() {
		if p.ID != body.Owner {
			continue
		}
		for _, v := range p.Videos {
			if v.FP != body.FP {
				continue
			}
			for _, old := range p.Videos {
				if old.Origin == "" && old.Group == v.Group && old.Version < v.Version {
					seen = append(seen, old.FP)
				}
			}
		}
	}
	reply(w, unsaved(pj.opened.add(seen...)))
}
