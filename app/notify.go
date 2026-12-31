package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"

	"lanreview/internal/store"
)

// 提醒：和我有关的批注、回复、@，从批注记录算出来（internal/store/inbox.go）。
// 每个项目各算各的，已读状态只记在本机配置目录的 projects/项目标记/inbox.json 里，不同步给别的电脑。
// 新到的弹成系统通知，见 notify_push.go。

const (
	inboxLimit = 100 // 提醒每页条数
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
	unread int
	order  []int // 未读在前，同类按时间倒序。只在列表请求时构建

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

// itemsLocked 借用缓存，持锁期间只读。只有批注变化时才重算。
func (in *inbox) itemsLocked(st *store.Store, me string) []store.InboxItem {
	if st == nil {
		return nil
	}
	if v := st.Version(); st != in.store || v != in.cached {
		in.cache, in.store, in.cached = st.Inbox(me), st, v
		in.convertLocked()
		in.unread = 0
		in.order = nil
		for i := range in.cache {
			it := &in.cache[i]
			it.Read = in.st.Read[it.ID]
			if !it.Read {
				in.unread++
			}
		}
	}
	return in.cache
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

func (in *inbox) saveLocked() error {
	data, _ := json.MarshalIndent(in.st, "", "  ")
	if err := store.WriteFileAtomic(in.path, data); err != nil {
		log.Printf("保存提醒的已读记录失败：%v", err)
		return err
	}
	return nil
}

type inboxRow struct {
	store.InboxItem
	Label string `json:"label"`
}

func rowFor(it store.InboxItem) inboxRow {
	return inboxRow{InboxItem: it, Label: whatHappened(it)}
}

// inboxSummary 是 /api/state 里的提醒概况：未读数，和最新一条的 ID（变了说明有新提醒，网页再来取列表）。
func (pj *Project) inboxSummary() (unread int, newest string) {
	in := pj.inbox
	in.mu.Lock()
	defer in.mu.Unlock()
	items := in.itemsLocked(pj.getStore(), pj.app.me().ID)
	if len(items) == 0 {
		return 0, ""
	}
	return in.unread, items[0].ID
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
	n, notes := a.unreadTotal(), a.libraryUnread()
	a.mu.Lock()
	changed := n != a.unread || notes != a.libUnread
	a.unread, a.libUnread = n, notes
	a.mu.Unlock()
	if changed {
		a.changed()
	}
}

func (pj *Project) apiInbox(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	in := pj.inbox
	in.mu.Lock()
	items := in.itemsLocked(pj.getStore(), pj.app.me().ID)
	page := make([]inboxRow, 0, min(inboxLimit, len(items)))
	if id := q.Get("id"); id != "" {
		for _, it := range items {
			if it.ID == id {
				page = append(page, rowFor(it))
				break
			}
		}
	} else if len(items) != 0 {
		if in.order == nil {
			in.order = make([]int, len(items))
			unread, read := 0, in.unread
			for i := range items {
				if items[i].Read {
					in.order[read] = i
					read++
				} else {
					in.order[unread] = i
					unread++
				}
			}
		}
		start := min(max(offset, 0), len(items))
		for _, i := range in.order[start:][:min(inboxLimit, len(items)-start)] {
			page = append(page, rowFor(items[i]))
		}
	}
	version, unread := in.cached, in.unread
	in.mu.Unlock()
	writeJSON(w, map[string]any{"items": page, "total": len(items), "version": version, "unread": unread})
}

// apiInboxRead 记已读。网页只传已显示的 ids 或主动选的 all。fp 留给升级前已打开的旧网页。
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
	var marked []int
	for i, it := range items {
		if !it.Read && (body.All || ids[it.ID] || (body.FP != "" && it.Video.FP == body.FP)) {
			in.st.Read[it.ID] = true
			marked = append(marked, i)
		}
	}
	if len(marked) > 0 {
		in.trimLocked()
		if err := in.saveLocked(); err != nil {
			for _, i := range marked {
				delete(in.st.Read, items[i].ID)
			}
			in.mu.Unlock()
			httpErr(w, errors.New("保存已读状态失败，请检查磁盘空间和文件夹权限"), http.StatusInternalServerError)
			return
		}
		for _, i := range marked {
			items[i].Read = true
		}
		in.unread -= len(marked)
		in.order = nil
	}
	in.mu.Unlock()
	if len(marked) > 0 {
		pj.app.checkInbox()
	}
	writeJSON(w, map[string]bool{"ok": true})
}
