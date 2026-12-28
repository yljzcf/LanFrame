package main

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

// 每个项目占了多少空间，在“设置”里写在各自的那一行。要把共享文件夹整个走一遍，文件多、移动硬盘慢的时候要好几秒，
// 所以在后台算，网页先拿上一次的结果。

const usageAgain = 5 * time.Second // 至少隔这么久才重新算；算得慢的隔得更久，不让硬盘一直忙

// usageView 是一个项目占的空间，字节。
type usageView struct {
	Total   int64 `json:"total"`   // 整个共享文件夹：分享、备份、批注，和用户自己放的
	Shares  int64 `json:"shares"`  // “分享”
	Backups int64 `json:"backups"` // “备份”，自动的、自己点的都算，没传完的部分也算
}

type usage struct {
	mu    sync.Mutex
	busy  bool
	known bool // 算出来过
	dir   string
	last  usageView
	next  time.Time
}

// usageNow 返回最近一次算出来的，太久了就在后台再算一次。还没算出来，或者共享文件夹打不开时是 nil。
func (pj *Project) usageNow() *usageView {
	if pj.checkShare() != nil {
		return nil
	}
	dir, u := pj.config().ShareDir, &pj.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.dir != dir { // 换了共享文件夹
		u.dir, u.known, u.next = dir, false, time.Time{}
	}
	if !u.busy && time.Now().After(u.next) {
		u.busy = true
		pj.app.dl.bg.Go(func() {
			begin := time.Now()
			now, err := measureShare(dir)
			u.mu.Lock()
			defer u.mu.Unlock()
			u.busy = false
			if u.dir != dir {
				return
			}
			u.next = time.Now().Add(max(usageAgain, 10*time.Since(begin)))
			if err == nil {
				u.last, u.known = now, true
			}
		})
	}
	if !u.known {
		return nil
	}
	out := u.last
	return &out
}

// measureShare 把共享文件夹走一遍。里面读不了的跳过，不跟着快捷方式走。
func measureShare(dir string) (out usageView, err error) {
	err = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			return nil
		}
		if !e.Type().IsRegular() {
			return nil
		}
		st, err := e.Info()
		if err != nil {
			return nil
		}
		out.Total += st.Size()
		rel, _ := filepath.Rel(dir, p)
		switch top, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); top {
		case store.OutDirName:
			out.Shares += st.Size()
		case store.BackupDirName:
			out.Backups += st.Size()
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = errNoShare
	}
	return out, err
}
