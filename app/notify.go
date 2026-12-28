package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"

	"lanreview/internal/store"
)

// 提醒：和我有关的批注、回复、@，从批注记录算出来（internal/store/inbox.go）。
// 每个项目各算各的，已读状态只记在本机配置目录的 projects/项目标记/inbox.json 里，不同步给别的电脑。
// 新到的弹成系统通知，见 notify_push.go。

const (
	inboxLimit = 100 // 提醒列表最多给网页这么多条
	// 看过的记录里，不在列表里的最多留这么多。共享文件夹打不开、换了文件夹还没同步完时，
	// 有些提醒只是暂时不在，马上忘掉的话，它们回来以后又全变成没看过的
	readSpare = 5000
)

// inboxState 记的是看过哪些提醒，一条条记，不按时间算：批注上的时间是写的人那台电脑的，可能偏快偏慢，
// 离线时写的也可能过很久才到，按时间算就会把没看过的当成看过。
type inboxState struct {
	Read       map[string]bool `json:"read,omitempty"`       // 看过的提醒（记录 ID）
	ReadBefore int64           `json:"readBefore,omitempty"` // 0.7.6 的"全部已读"记的是时间，读到时换成 Read，见 convertLocked
}

type inbox struct {
	path string

	mu     sync.Mutex
	st     inboxState
	cache  []store.InboxItem // 按批注记录算出来的提醒，记录有变化时重算
	cached int64             // 算 cache 时批注记录的版本
	store  *store.Store

	known   map[string]bool // 已经知道有的提醒，见 arrivals
	knownIn *store.Store    // known 是对着哪个批注库、哪个版本记的
	knownAt int64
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
	in.convertLocked()
	out := make([]store.InboxItem, len(in.cache))
	for i, it := range in.cache {
		it.Read = in.st.Read[it.ID]
		out[i] = it
	}
	return out
}

// arrivals 是上次来问以后新到的、还没看过的提醒。刚打开共享文件夹时已经有的不算（openShare 打开时先来问一次）。
func (in *inbox) arrivals(st *store.Store, me string) (out []store.InboxItem) {
	if st == nil {
		return nil
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	items := in.itemsLocked(st, me)
	same := in.knownIn == st
	if same && in.knownAt == in.cached {
		return nil
	}
	known := make(map[string]bool, len(items))
	for _, it := range items {
		known[it.ID] = true
		if same && !it.Read && !in.known[it.ID] {
			out = append(out, it)
		}
	}
	in.known, in.knownIn, in.knownAt = known, st, in.cached
	return out
}

// convertLocked 把原来按时间记的"全部已读"换成一条条记。只换这一次，以后来的都按没看过算。
func (in *inbox) convertLocked() {
	if in.st.ReadBefore == 0 {
		return
	}
	for _, it := range in.cache {
		if it.Time <= in.st.ReadBefore {
			in.st.Read[it.ID] = true
		}
	}
	in.st.ReadBefore = 0
	in.saveLocked()
}

// trimLocked 忘掉不在列表里的（批注删了），免得文件越记越大。
func (in *inbox) trimLocked() {
	if len(in.st.Read) <= len(in.cache)+readSpare {
		return
	}
	live := map[string]bool{}
	for _, it := range in.cache {
		if in.st.Read[it.ID] {
			live[it.ID] = true
		}
	}
	in.st.Read = live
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

// apiInboxRead 记已读：ids 是点过的提醒，fp 是打开过的视频（这个视频的提醒都算看过），all 是"全部已读"（这时列表里的每一条）。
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
	for _, it := range items {
		if !it.Read && (body.All || ids[it.ID] || (body.FP != "" && it.Video.FP == body.FP)) {
			in.st.Read[it.ID] = true
			changed = true
		}
	}
	if changed {
		in.trimLocked()
		in.saveLocked()
	}
	in.mu.Unlock()
	if changed {
		pj.app.checkInbox()
	}
	writeJSON(w, map[string]bool{"ok": true})
}
