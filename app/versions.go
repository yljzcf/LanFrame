package main

import (
	"maps"
	"slices"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// regroup 把扫描到的文件归进版本组（见 internal/media/versions.go）。complete 为假表示还没扫描完。
// 没能存进硬盘的话，那边自己写日志，下次扫描时再存。
func (pj *Project) regroup(complete bool) {
	vs, st, bk := pj.getVersions(), pj.getStore(), pj.getBackups()
	if vs == nil || st == nil {
		return
	}
	if complete {
		// 自己的旧文件有批注，版本组里却没有它：版本分组的记录丢过，或者旧版本早就清掉了才来批注
		lost := st.AnnotatedOf(pj.app.me().ID)
		maps.DeleteFunc(lost, func(fp string, _ store.VideoRef) bool { return bk.Has(fp) || pj.videos.Get(fp) != nil })
		vs.Adopt(lost)
	}
	// 备份是同事的视频，不进自己的版本组。“备份”里还不知道是谁的，也不算自己的
	own, _ := bk.Split(pj.videos.List())
	own = slices.DeleteFunc(own, pj.unclaimed)
	vs.Update(own, ownAnnotated(st, bk), complete)
}

// ownAnnotated 是有批注的文件，不算备份：备份的名称和版本都跟着原主人，不列在自己名下。
// versions.json 里可能还留着后来才成为备份的视频。
func ownAnnotated(st *store.Store, bk *media.Backups) map[string]bool {
	ann := st.AnnotatedFPs()
	maps.DeleteFunc(ann, func(fp string, _ bool) bool { return bk.Has(fp) })
	return ann
}
