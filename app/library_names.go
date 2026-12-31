package main

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"lanreview/internal/library"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 资产重名时请对方让出名字，和由此来的通知。规则见 internal/library/names.go。
//
//   - 请求和答复都是资料里的一条记录，跟着同步，对方不在线也收得到；
//   - 名字腾出来以后，由自己的电脑改名去掉后缀，自己不在线时由管理员的电脑代劳；
//   - 通知从资料里算出来，看没看过只记在本机。

// settleName 定下一项资产的名字。有人用着时，ask 是请对方让出来，自己先叫「名字-1」。
func (a *App) settleName(s *library.State, id string, d *library.AssetData, ask bool) ([]library.Change, error) {
	holder := s.NameHolder(d.Name, id)
	if holder == nil && !s.NameKept(d.Name, id) {
		return nil, nil
	}
	want := d.Name
	if !ask || holder == nil || holder.Owner == a.me().ID || !s.CanAsk(want, id) || utf8.RuneCountInString(want+library.WaitSuffix) > maxAssetName {
		return nil, fmt.Errorf("「%s」已被使用，请换一个名字", want)
	}
	d.Name = want + library.WaitSuffix
	return []library.Change{{Kind: library.KindAsk, Key: id, Data: library.AskData{Want: want, Target: holder.ID}}}, nil
}

// refuseName：不把名字让给 id 这项资产。
func (a *App) refuseName(id string) error {
	return a.libCommit(func(s *library.State) ([]library.Change, error) {
		q := s.Asks[id]
		if q == nil || s.AskState(q) != library.AskWait {
			return nil, errors.New("对方已经不需要这个名字了")
		}
		if !s.CanEdit(a.me().ID, s.Assets[q.Target].Owner) {
			return nil, errNotMine
		}
		return []library.Change{{Kind: library.KindAsk, Key: id, Data: library.AskData{Want: q.Want, Target: q.Target, No: true}}}, nil
	})
}

// takeNames 把等到的名字换过来。
func (a *App) takeNames(s *library.State) {
	me, now := a.me().ID, time.Now()
	freed := map[string]time.Time{}
	for id, q := range s.Asks {
		owner := s.Assets[id].Owner
		if s.AskState(q) != library.AskFree || !s.CanEdit(me, owner) {
			continue
		}
		// 创建人在线时由他自己的电脑来换。过了一会儿还没换的，多半是他的程序还没更新，由管理员的电脑代劳
		a.lib.mu.Lock()
		freed[id] = now
		if at, ok := a.lib.freed[id]; ok {
			freed[id] = at
		}
		a.lib.mu.Unlock()
		if owner != me && a.online(owner) && now.Sub(freed[id]) < nameGrace {
			continue
		}
		err := a.libCommit(func(s *library.State) ([]library.Change, error) {
			q := s.Asks[id]
			if q == nil || s.AskState(q) != library.AskFree {
				return nil, nil
			}
			d := s.Assets[id].AssetData
			d.Name = q.Want
			return []library.Change{{Kind: library.KindAsset, Key: id, Data: d}}, nil
		})
		if err != nil {
			log.Printf("「%s」没能改回「%s」，稍后再试：%v", q.Want+library.WaitSuffix, q.Want, err)
			continue
		}
		delete(freed, id)
	}
	a.lib.mu.Lock()
	a.lib.freed = freed
	a.lib.mu.Unlock()
}

func (a *App) online(id string) (on bool) {
	return slices.ContainsFunc(a.peers.Snapshot(), func(d Device) bool { return d.ID == id && d.Online })
}

// ---- 通知 ----

// noteView 是一条通知。Kind：ask 有人想用你的名字，given 名字换好了，refused 对方不让，clash 和别人重名了要换。
type noteView struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	At    int64  `json:"at"`
	Name  string `json:"name"`  // 说的是哪个名字
	Asset string `json:"asset"` // 自己这边的资产
	Other string `json:"other"` // 对方的资产
	By    string `json:"by"`    // 对方是谁
	New   bool   `json:"new"`   // 还没看过；要处理的一直算
}

const nameGrace = 2 * time.Minute // 名字腾出来以后，等创建人自己的电脑这么久

const noteDays = 30 * 24 * time.Hour // 只是告诉一声的，留这么久

func (a *App) libraryNotes(s *library.State, name func(id, old string) string) []noteView {
	me, out := a.me().ID, []noteView{}
	old := time.Now().Add(-noteDays).UnixMilli()
	add := func(n noteView) {
		n.New = n.Kind == "ask" || n.Kind == "clash" || !a.libPush.seen(n.ID)
		out = append(out, n)
	}
	for id, q := range s.Asks {
		x, t := s.Assets[id], s.Assets[q.Target]
		n := noteView{ID: fmt.Sprintf("%s/%d", id, q.At), Kind: s.AskState(q), At: q.At, Name: q.Want}
		switch {
		case n.Kind == library.AskWait && q.By != me && s.CanEdit(me, t.Owner):
			n.Kind, n.Asset, n.Other, n.By = "ask", t.ID, id, name(x.Owner, x.OwnerName)
			add(n)
		case (n.Kind == library.AskGiven || n.Kind == library.AskRefused) && x.Owner == me && q.At > old:
			n.ID += "/" + n.Kind
			n.Asset, n.Other, n.By = id, t.ID, name(t.Owner, t.OwnerName)
			add(n)
		}
	}
	for _, x := range s.Clashes() {
		if x.Owner != me {
			continue
		}
		if t := s.NameHolder(x.Name, x.ID); t != nil {
			add(noteView{ID: x.ID + "/clash/" + library.NameKey(x.Name), Kind: "clash", At: x.Updated, Name: x.Name, Asset: x.ID, Other: t.ID, By: name(t.Owner, t.OwnerName)})
		}
	}
	out = append(out, a.goneNotes(s, name)...)
	slices.SortFunc(out, func(x, y noteView) int {
		if x.At != y.At {
			return int(max(min(y.At-x.At, 1), -1))
		}
		if x.ID < y.ID {
			return -1
		}
		return 1
	})
	return out
}

// goneNotes：别人从资产库里删除了、本机还存着的，问要不要清理本机的。选了以后就不再列出，见 answerGone。
func (a *App) goneNotes(s *library.State, name func(id, old string) string) (out []noteView) {
	_, files := a.lib.now()
	if files == nil {
		return nil
	}
	add := func(id, asset, title string, r library.Removal) {
		out = append(out, noteView{ID: "gone/" + id, Kind: "gone", At: r.At, Name: title, Asset: asset, Other: id, By: name(r.By, r.ByName), New: true})
	}
	for id, x := range s.Assets {
		if files.Folder(id) == "" {
			continue
		}
		if x.Purged {
			if x.Removed.By != a.me().ID {
				add(id, id, "资产「"+x.Name+"」", x.Removed)
			}
			continue
		}
		for _, l := range s.AllLooks(id) {
			if l.Purged && l.Removed.By != a.me().ID && files.HasLook(l) {
				add(l.ID, id, "造型「"+x.Name+" / "+l.Name+"」", l.Removed)
			}
		}
	}
	return out
}

// libPusher 管资产库的通知：哪些看过了，哪些弹过了。
type libPusher struct {
	mu   sync.Mutex
	path string
	libSeen
	watched time.Time
}

// libSeen 记在本机的 library-notes.json。
type libSeen struct {
	Read []string `json:"read"` // 看过的
	Told []string `json:"told"` // 弹过系统通知的，重启以后不再弹
}

const maxSeenNotes = 2000

func newLibPusher(dataDir string) *libPusher {
	p := &libPusher{path: filepath.Join(dataDir, "library-notes.json")}
	store.LoadJSON(p.path, &p.libSeen) // 读不出来就当都没看过
	return p
}

func (p *libPusher) pageWatched() {
	p.mu.Lock()
	p.watched = time.Now()
	p.mu.Unlock()
}

func (p *libPusher) seen(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Contains(p.Read, id)
}

func (p *libPusher) read(ids []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.save(libSeen{addNotes(p.Read, ids), p.Told})
}

func (p *libPusher) save(next libSeen) error {
	if len(next.Read) == len(p.Read) && len(next.Told) == len(p.Told) {
		return nil
	}
	if err := store.SaveJSON(p.path, next); err != nil {
		return err
	}
	p.libSeen = next
	return nil
}

func addNotes(list, ids []string) []string {
	next := slices.Clone(list)
	for _, id := range ids {
		if !slices.Contains(next, id) && len(id) < 300 {
			next = append(next, id)
		}
	}
	return next[max(0, len(next)-maxSeenNotes):]
}

func (a *App) notesNow(s *library.State) []noteView {
	return a.libraryNotes(s, func(id, old string) string {
		if n := a.personName(s, id); n != store.DeviceCode(id) || old == "" {
			return n
		}
		return old
	})
}

// libraryUnread 是资产库里没看过、或者等着处理的通知，给托盘看。
func (a *App) libraryUnread() (n int) {
	lib, _ := a.lib.now()
	if lib == nil || !a.libraryOn() {
		return 0
	}
	for _, x := range a.notesNow(lib.State()) {
		if x.New {
			n++
		}
	}
	return n
}

// pushLibraryNotes 弹资产库的系统通知，每条只弹一次。有人正看着资产库网页时不弹，右上角的数字他看得到。
func (a *App) pushLibraryNotes(now time.Time, state platform.PermState) {
	lib, _ := a.lib.now()
	if lib == nil || !a.libraryOn() {
		return
	}
	notes := a.notesNow(lib.State())
	p := a.libPush
	p.mu.Lock()
	quiet := now.Sub(p.watched) < watchGap
	var fresh []noteView
	var ids []string
	for _, n := range notes {
		if n.New && !slices.Contains(p.Told, n.ID) {
			fresh, ids = append(fresh, n), append(ids, n.ID)
		}
	}
	if err := p.save(libSeen{p.Read, addNotes(p.Told, ids)}); err != nil {
		log.Printf("没有记下弹过哪些通知：%v", err)
		p.Told = addNotes(p.Told, ids) // 记不进硬盘，至少这次开着的时候不反复弹
	}
	p.mu.Unlock()
	if quiet || state != platform.PermOK || len(fresh) == 0 {
		return
	}
	note := platform.Note{ID: libraryNote, Title: fmt.Sprintf("资产库有 %d 条新通知", len(fresh))}
	if len(fresh) == 1 {
		note.Title, note.Body = "资产库", noteText(fresh[0])
	}
	if err := postNote(note); err != nil {
		log.Printf("系统通知没弹出来：%v", err)
	}
}

const libraryNote = "library" // 点了打开资产库的通知，见 noteLink

func noteText(n noteView) string {
	switch n.Kind {
	case "ask":
		return fmt.Sprintf("%s想用「%s」这个名字，能不能让出来？", n.By, n.Name)
	case "given":
		return fmt.Sprintf("「%s」腾出来了，你的资产已经改名", n.Name)
	case "refused":
		return fmt.Sprintf("%s没有让出「%s」这个名字", n.By, n.Name)
	case "gone":
		return n.By + "从资产库里删除了" + n.Name + "，要不要清理本机的？"
	}
	return fmt.Sprintf("「%s」和%s的资产重名了，请换一个名字", n.Name, n.By)
}
