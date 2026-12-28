package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// pushFixture 是一个等着弹通知的实例：tick 是过了多久以后做一次定时任务，返回这次弹了哪些。
func pushFixture(t *testing.T) (pj *Project, comment func(at time.Time) string, tick func(after time.Duration) []platform.Note) {
	pj, comment, _, _ = inboxFixture(t)
	a := pj.app
	old := postNote
	t.Cleanup(func() { postNote = old })
	begin := time.Now()
	a.push.state = platform.PermOK
	return pj, comment, func(after time.Duration) (out []platform.Note) {
		postNote = func(n platform.Note) error { out = append(out, n); return nil }
		a.pushNotesAs(begin.Add(after), a.push.state)
		return out
	}
}

// 没有人看着网页：新到的弹出来，写清楚谁、做了什么、哪个文件，点了能找到是哪一条；弹过的不再弹。
func TestPushWhenNobodyWatches(t *testing.T) {
	pj, comment, tick := pushFixture(t)
	if got := tick(0); len(got) != 0 {
		t.Fatal("没有新的不弹：", got)
	}
	id := comment(time.Now())
	got := tick(5 * time.Second)
	if len(got) != 1 {
		t.Fatalf("应该弹一条：%+v", got)
	}
	n := got[0]
	if !strings.HasSuffix(n.Title, " 批注了你的视频") || n.Sub != "x" || n.Body != "批注" || noteLink(n.ID) != "#inbox="+pj.id+"/"+id {
		t.Errorf("%+v", n)
	}
	if got := tick(10 * time.Second); len(got) != 0 {
		t.Error("弹过的不再弹：", got)
	}
}

// 有人正看着网页：网页自己会说，不弹；看着看着关掉了，后来的照常弹。
func TestPushLeavesItToThePage(t *testing.T) {
	pj, comment, tick := pushFixture(t)
	p, begin := &pj.app.push, time.Now()
	watch := func(after time.Duration) { p.watched = begin.Add(after) }

	watch(4 * time.Second)
	comment(time.Now())
	if got := tick(5 * time.Second); len(got) != 0 {
		t.Fatal("刚才还有人看着，先等网页来问：", got)
	}
	watch(7 * time.Second)
	if got := tick(10 * time.Second); len(got) != 0 {
		t.Fatal("网页来问过了，由网页说：", got)
	}
	if got := tick(30 * time.Second); len(got) != 0 {
		t.Fatal("网页说过的，走开以后也不再弹：", got)
	}

	watch(33 * time.Second)
	comment(time.Now())
	if got := tick(35 * time.Second); len(got) != 0 {
		t.Fatal(got)
	}
	if got := tick(40 * time.Second); len(got) != 1 { // 网页刚好关了，没来问过
		t.Fatalf("没有人来问过，应该弹：%+v", got)
	}
}

// 等的时候看过了的不弹；一下子来很多的合成一条，点了打开提醒列表。
func TestPushReadAndMany(t *testing.T) {
	pj, comment, tick := pushFixture(t)
	comment(time.Now())
	localPost(t, pj.app, "/inbox/read", `{"all":true}`)
	if got := tick(5 * time.Second); len(got) != 0 {
		t.Error("看过的不弹：", got)
	}
	for i := range platform.NotesAtOnce + 1 {
		comment(time.Now().Add(time.Duration(i) * time.Second))
	}
	got := tick(10 * time.Second)
	if len(got) != 1 || !strings.HasSuffix(got[0].Title, " 条新提醒") || noteLink(got[0].ID) != "#inbox" {
		t.Errorf("应该合成一条：%+v", got)
	}
}

// 打开程序、换共享文件夹时已经有的不弹；离线这段时间同事写的，连上以后同步过来才到，要弹。
func TestPushAfterRestart(t *testing.T) {
	pj, comment, _ := pushFixture(t)
	comment(time.Now().Add(-time.Hour))
	b := restart(t, pj.app)
	b.push.state = platform.PermOK
	var got []platform.Note
	postNote = func(n platform.Note) error { got = append(got, n); return nil }
	if b.pushNotesAs(time.Now(), platform.PermOK); len(got) != 0 {
		t.Fatal("打开之前就有的不弹：", got)
	}
	other, st := mustIdentity(t), b.pj().getStore()
	ann := store.AuthorTag(other.ID) + store.RandomHex(8)
	r := &store.Record{ID: ann, Project: b.pj().id, Type: "create", Ann: ann, Clock: st.NextClock(), Time: time.Now().Add(-30 * time.Minute).UnixMilli(),
		Author: other.ID, AuthorName: "C", Video: &store.VideoRef{FP: "f", Name: "海报.png", Owner: b.me().ID}, Content: &store.Content{Text: "离线时写的"}}
	regressionCheck(t, other.Sign(r))
	if _, err := st.Add(r); err != nil {
		t.Fatal(err)
	}
	if b.pushNotesAs(time.Now().Add(5*time.Second), platform.PermOK); len(got) != 1 || !strings.HasSuffix(got[0].Title, "批注了你的图片") {
		t.Fatalf("离线时写的要弹：%+v", got)
	}
}

// 用户没允许、弹不了时不去弹；后来允许了，之前攒着的也不一股脑弹出来。
func TestPushNotAllowed(t *testing.T) {
	pj, comment, _ := pushFixture(t)
	a, now := pj.app, time.Now()
	n := 0
	postNote = func(platform.Note) error { n++; return errors.New("不让弹") }
	for i, s := range []platform.PermState{platform.PermDenied, platform.PermUnknown, ""} {
		comment(now)
		a.pushNotesAs(now.Add(time.Duration(i)*10*time.Second), s)
	}
	a.pushNotesAs(now.Add(time.Minute), platform.PermOK)
	if n != 0 {
		t.Errorf("弹了 %d 次", n)
	}
	comment(now)
	comment(now)
	if a.pushNotesAs(now.Add(2*time.Minute), platform.PermOK); n != 1 {
		t.Errorf("没弹出来的不接着试别的：%d", n)
	}
}

func TestWhatHappened(t *testing.T) {
	for want, it := range map[string]store.InboxItem{
		"@了你":       {Kind: "mention", Video: store.VideoRef{Name: "a.mp4"}},
		"在回复里 @了你":  {Kind: "mention", IsReply: true},
		"回复了你":      {Kind: "reply", IsReply: true},
		"批注了你的图片":   {Kind: "comment", Video: store.VideoRef{Name: "a.PNG"}},
		"在你的音频里回复了": {Kind: "comment", IsReply: true, Video: store.VideoRef{Name: "a.mp3"}},
		"批注了你的视频":   {Kind: "comment", Video: store.VideoRef{Name: "a.mov"}},
	} {
		if got := whatHappened(it); got != want {
			t.Errorf("%q，应该是 %q", got, want)
		}
	}
}
