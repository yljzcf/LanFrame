package main

import (
	"cmp"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 系统通知：新到的提醒由程序来弹，网页关着也看得到，点了直接跳到那条批注。
// 有人正看着网页时不弹，由网页在页面下方提示一句（notifications.js 的 announce）。
//
// 谁来弹这样定：网页每 2 秒来问一次状态，有人正在用它时带着 f=1。一条提醒到了以后，这样的网页来问过，
// 它就已经知道了；一直没有来问，说明没有人看着，由程序来弹。

const watchGap = 5 * time.Second // 这么久没有人用着的网页来问，就算没有人看着

// 测试里换掉
var postNote = platform.PostNote

type pusher struct {
	mu      sync.Mutex
	started bool
	state   platform.PermState // 空的是程序自己弹不了，网页开着时由浏览器来弹
	watched time.Time          // 有人用着的网页上次来问状态的时间
	project string             // 那个网页在看哪个项目
	waiting []arrival          // 到了、还没定由谁来说的
}

type arrival struct {
	pj *Project
	id string
	at time.Time
}

func (p *pusher) pageWatched(project string) {
	p.mu.Lock()
	p.watched, p.project = time.Now(), project
	p.mu.Unlock()
}

func (p *pusher) now() platform.PermState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// startPush 在托盘出来以后接上系统通知，url 是界面的地址。
func (a *App) startPush(url string) {
	<-a.perms.asked // 第一次打开时先走完权限的引导，不和别的询问挤在一起
	if !platform.StartNotes(func(id string) { openBrowser(url + noteLink(id)) }) {
		log.Printf("这里弹不了系统通知，网页开着时由浏览器来弹")
		return
	}
	a.push.mu.Lock()
	a.push.started = true
	a.push.mu.Unlock()
	if a.checkNotes() == platform.PermUnknown {
		platform.AskNotes()
	}
}

// checkNotes 看现在让不让弹。用户随时可能在系统设置里改。
func (a *App) checkNotes() platform.PermState {
	p := &a.push
	p.mu.Lock()
	on := p.started
	p.mu.Unlock()
	if !on {
		return ""
	}
	s := platform.NotesState()
	p.mu.Lock()
	defer p.mu.Unlock()
	if s != p.state {
		log.Printf("系统通知：%s", cmp.Or(string(s), "弹不了"))
	}
	p.state = s
	return s
}

// pushNotesAs 每 5 秒做一次：把新到的、没有人看着网页时来的提醒弹出来。
func (a *App) pushNotesAs(now time.Time, state platform.PermState) {
	me := a.me().ID
	var fresh []arrival
	for _, pj := range a.active() {
		for _, it := range pj.inbox.arrivals(pj.getStore(), me) {
			fresh = append(fresh, arrival{pj, it.ID, now})
		}
	}
	p := &a.push
	p.mu.Lock()
	// 到了以后网页来问过的，网页已经说了
	left := slices.DeleteFunc(append(p.waiting, fresh...), func(x arrival) bool { return !x.at.After(p.watched) })
	if now.Sub(p.watched) < watchGap { // 刚才还有人看着，等他下一次来问
		p.waiting = left
		p.mu.Unlock()
		return
	}
	p.waiting = nil
	p.mu.Unlock()
	if state != platform.PermOK || len(left) == 0 {
		return
	}
	for _, n := range a.notesFor(left) {
		if err := postNote(n); err != nil {
			log.Printf("系统通知没弹出来：%v", err)
			return
		}
	}
}

// notesFor 把几条新提醒写成通知，先来的先弹。等的时候看过了、批注删了的不弹；一下子来很多的合成一条。
func (a *App) notesFor(list []arrival) []platform.Note {
	type found struct {
		pj *Project
		store.InboxItem
	}
	var items []found
	for _, pj := range a.active() {
		in := pj.inbox
		in.mu.Lock()
		for _, it := range in.itemsLocked(pj.getStore(), pj.app.me().ID) {
			if !it.Read && slices.ContainsFunc(list, func(x arrival) bool { return x.pj == pj && x.id == it.ID }) {
				items = append(items, found{pj, it})
			}
		}
		in.mu.Unlock()
	}
	slices.SortStableFunc(items, func(x, y found) int { return cmp.Compare(x.Time, y.Time) })
	out := make([]platform.Note, 0, len(items))
	for _, x := range items {
		title := x.pj.showName(x.Author, x.AuthorName) + " " + whatHappened(x.InboxItem)
		if len(a.active()) > 1 {
			title = "[" + x.pj.config().Name + "] " + title
		}
		name := strings.TrimSuffix(x.Video.Name, filepath.Ext(x.Video.Name))
		out = append(out, platform.Note{ID: x.pj.id + "/" + x.ID, Title: title, Sub: name, Body: x.Text})
	}
	if n := len(out); n > platform.NotesAtOnce {
		last := out[n-1]
		return []platform.Note{{ID: "inbox", Title: fmt.Sprintf("%d 条新提醒", n), Sub: last.Title, Body: last.Body}}
	}
	return out
}

// whatHappened 和网页提醒窗口里写的一样，见 notifications.js 的 kindText。
func whatHappened(it store.InboxItem) string {
	noun := map[string]string{media.KindImage: "图片", media.KindAudio: "音频"}[media.KindOf(it.Video.Name)]
	noun = cmp.Or(noun, "视频")
	switch {
	case it.Kind == "mention" && it.IsReply:
		return "在回复里 @了你"
	case it.Kind == "mention":
		return "@了你"
	case it.Kind == "reply":
		return "回复了你"
	case it.IsReply:
		return "在你的" + noun + "里回复了"
	}
	return "批注了你的" + noun
}

// noteLink 是点了一条通知以后打开的位置，见 sharing.js 的 parseLink。合成一条的打开提醒列表。
func noteLink(id string) string {
	if id == libraryNote {
		return "#/?notes=1"
	}
	if project, ok := strings.CutPrefix(id, goneNote); ok {
		return "#gone=" + project
	}
	if strings.Contains(id, "/") {
		return "#inbox=" + id
	}
	return "#inbox"
}
