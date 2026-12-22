package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"lanreview/internal/store"
)

// 提醒：和我有关的批注、回复、@，从批注记录算出来（internal/store/inbox.go）。
// 每个项目各算各的，已读状态只记在本机配置目录的 projects/项目标记/inbox.json 里，不同步给别的电脑。

const inboxLimit = 100 // 提醒列表最多给网页这么多条

type inboxState struct {
	ReadBefore int64           `json:"readBefore,omitempty"` // 点过"全部已读"：这个时间以前的都算已读
	Read       map[string]bool `json:"read,omitempty"`       // 单独看过的提醒（记录 ID）
}

type inbox struct {
	path string

	mu     sync.Mutex
	st     inboxState
	cache  []store.InboxItem // 按批注记录算出来的提醒，记录有变化时重算
	cached int64             // 算 cache 时批注记录的版本
	store  *store.Store
}

func loadInbox(path string) *inbox {
	in := &inbox{path: path, cached: -1}
	if data, err := os.ReadFile(in.path); err == nil {
		if err := json.Unmarshal(data, &in.st); err != nil {
			log.Printf("提醒的已读记录坏了，从头记：%v", err)
		}
	}
	if in.st.Read == nil {
		in.st.Read = map[string]bool{}
	}
	return in
}

// itemsLocked 是当前的提醒，带上已读标记。
func (in *inbox) itemsLocked(st *store.Store, me string) []store.InboxItem {
	if st == nil {
		return nil
	}
	if v := st.Version(); st != in.store || v != in.cached {
		in.cache, in.store, in.cached = st.Inbox(me), st, v
	}
	out := make([]store.InboxItem, len(in.cache))
	for i, it := range in.cache {
		it.Read = it.Time <= in.st.ReadBefore || in.st.Read[it.ID]
		out[i] = it
	}
	return out
}

func (in *inbox) saveLocked() {
	data, _ := json.MarshalIndent(in.st, "", "  ")
	if err := store.WriteFileAtomic(in.path, data); err != nil {
		log.Printf("保存提醒的已读记录失败：%v", err)
	}
}

func (pj *Project) inboxItems() []store.InboxItem {
	pj.inbox.mu.Lock()
	defer pj.inbox.mu.Unlock()
	return pj.inbox.itemsLocked(pj.getStore(), pj.app.me().ID)
}

// inboxSummary 是 /api/state 里的提醒概况：未读数，和最新一条的 ID（变了说明有新提醒，网页再来取列表）。
func (pj *Project) inboxSummary() (unread int, newest string) {
	items := pj.inboxItems()
	for _, it := range items {
		if !it.Read {
			unread++
		}
	}
	if len(items) > 0 {
		newest = items[0].ID
	}
	return unread, newest
}

// unreadTotal 是所有项目加起来的未读数，给托盘看。
func (a *App) unreadTotal() int {
	n := 0
	for _, pj := range a.active() {
		u, _ := pj.inboxSummary()
		n += u
	}
	return n
}

// checkInbox 定时看看未读数变了没有，变了就刷新托盘。
func (a *App) checkInbox() {
	n := a.unreadTotal()
	a.mu.Lock()
	changed := n != a.unread
	a.unread = n
	a.mu.Unlock()
	if changed {
		a.changed()
	}
}

func (pj *Project) apiInbox(w http.ResponseWriter, r *http.Request) {
	items := pj.inboxItems()
	if len(items) > inboxLimit {
		items = items[:inboxLimit]
	}
	writeJSON(w, map[string]any{"items": items})
}

// apiInboxRead 记已读：ids 是点过的提醒，fp 是打开过的视频（这个视频的提醒都算看过），all 是"全部已读"。
func (pj *Project) apiInboxRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string
		FP  string
		All bool
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	in := pj.inbox
	in.mu.Lock()
	items := in.itemsLocked(pj.getStore(), pj.app.me().ID)
	ids := map[string]bool{}
	for _, id := range body.IDs {
		ids[id] = true
	}
	changed := false
	if body.All {
		// 提醒的时间是写批注那台电脑的时钟，可能比本机快，取两者里大的
		in.st.ReadBefore = time.Now().UnixMilli()
		if len(items) > 0 && items[0].Time > in.st.ReadBefore {
			in.st.ReadBefore = items[0].Time
		}
		changed = true
	}
	for _, it := range items {
		if !it.Read && !body.All && (ids[it.ID] || (body.FP != "" && it.Video.FP == body.FP)) {
			in.st.Read[it.ID] = true
			changed = true
		}
	}
	if changed {
		// 只留还在列表里、又没被"全部已读"盖住的，文件不会越记越大
		live := map[string]bool{}
		for _, it := range items {
			if in.st.Read[it.ID] && it.Time > in.st.ReadBefore {
				live[it.ID] = true
			}
		}
		in.st.Read = live
		in.saveLocked()
	}
	in.mu.Unlock()
	if changed {
		pj.app.checkInbox()
	}
	writeJSON(w, map[string]bool{"ok": true})
}
