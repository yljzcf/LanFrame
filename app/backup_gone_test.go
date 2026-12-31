package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/platform"
)

// gonePair 是 A（原主人）和存着他两个文件的备份的 B，互相连得上，A 刚删掉了其中一个。
func gonePair(t *testing.T) (a, b *App, fp string) {
	t.Helper()
	quick(t)
	a, b = newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	serve(t, b, a)
	regressionCheck(t, os.Mkdir(filepath.Join(a.pj().config().ShareDir, "分享", "第一集"), 0o755))
	addMedia(t, a.pj(), "第一集/片子.mp4", "片子的内容")
	addMedia(t, a.pj(), "留着的.mp4", "留着的内容")
	syncFrom(b, a)
	for _, v := range under(b.pj(), a.me().ID) {
		regressionCheck(t, b.pj().startVideoBackup(a.me().ID, v.FP, false))
	}
	waitDownloads(t, b)
	b.pj().rescan()
	syncBoth(a, b)
	fp = findName(t, a.pj().listing(), "片子.mp4").FP
	if len(a.pj().lost())+len(b.pj().unwanted()) != 0 {
		t.Fatal("文件都在，什么都不该问")
	}
	regressionCheck(t, os.Remove(filepath.Join(a.pj().config().ShareDir, "分享", "第一集", "片子.mp4")))
	a.pj().rescan()
	syncBoth(a, b)
	return a, b, fp
}

// syncBoth 让两边互相同步一轮，和定时同步一样。
func syncBoth(a, b *App) {
	for _, x := range []*App{a, b} {
		x.pj().catalogNow(0)
	}
	syncFrom(b, a)
	syncFrom(a, b)
	syncFrom(b, a)
}

func names(list []*media.VideoEntry) string {
	out := []string{}
	for _, v := range list {
		out = append(out, v.Name)
	}
	return strings.Join(out, " ")
}

func answer(t *testing.T, a *App, action, fp string) {
	t.Helper()
	if w := localPost(t, a, "/gone/"+action, fmt.Sprintf(`{"fps":[%q]}`, fp)); w.Code != http.StatusOK {
		t.Fatalf("%s：%d %s", action, w.Code, w.Body.String())
	}
}

// 先只问原主人；他没回答之前，备份的人那边什么都不问。
func TestLostAsksOwnerFirst(t *testing.T) {
	a, b, _ := gonePair(t)
	lost := a.pj().lost()
	if names(lost) != "片子.mp4" || strings.Join(lost[0].Holders, " ") != "B" {
		t.Fatalf("应该问原主人是不是误删：%+v", lost)
	}
	if got := names(b.pj().unwanted()); got != "" {
		t.Errorf("原主人还没回答，不能先问备份的人：%s", got)
	}
	if w := localPost(t, b, "/gone/clean", fmt.Sprintf(`{"fps":[%q]}`, lost[0].FP)); w.Code != http.StatusOK || tree(b.pj()) != "A/留着的.mp4 A/第一集/片子.mp4" {
		t.Errorf("原主人没确认的，直接调接口也不能清理：%d %s", w.Code, tree(b.pj()))
	}
	// 存着备份的人不在线时恢复不了，先不问
	offline(a, b)
	if got := names(a.pj().lost()); got != "" {
		t.Errorf("没有人在线存着，恢复不了：%s", got)
	}
}

// 误删的：恢复到“分享”里原来的位置，还是自己的文件，备份的人自始至终不会被问。
func TestRestoreLost(t *testing.T) {
	a, b, fp := gonePair(t)
	answer(t, a, "restore", fp)
	if got := names(a.pj().lost()); got != "" {
		t.Errorf("正在恢复的不用再问：%s", got)
	}
	v := waitDownloads(t, a)[0]
	if v.State != "done" || !v.Restore {
		t.Fatalf("应该恢复好：%+v", v)
	}
	at := filepath.Join(a.pj().config().ShareDir, "分享", "第一集", "片子.mp4")
	if got := readFile(t, at); got != "片子的内容" {
		t.Errorf("应该放回原来的位置：%s", got)
	}
	a.pj().rescan()
	syncBoth(a, b)
	mine, _ := a.pj().videoView()
	if e := findName(t, mine, "片子.mp4"); e.Backup || e.Missing || e.FP != fp || tree(a.pj()) != "" {
		t.Errorf("恢复以后还是自己的文件：%+v %s", e, tree(a.pj()))
	}
	if len(a.pj().lost())+len(b.pj().unwanted()) != 0 {
		t.Error("恢复了就不该再问谁")
	}
	// 传输里点“删除”也只清记录，不能把刚恢复的又删了
	list := stubTrash(t)
	if _, err := a.deleteDownload(v.ID); err != nil || len(*list) != 0 || !fileExists(at) {
		t.Errorf("恢复来的是自己的文件，不能移走：%v %v", err, *list)
	}
}

// 不是误删：以后不再问，备份的人这时才被问到；清理以后移到废纸篓，不再自动备份回来。
func TestDropThenClean(t *testing.T) {
	a, b, fp := gonePair(t)
	trashed := stubTrash(t)
	answer(t, a, "drop", fp)
	a = restart(t, a) // 重新打开程序也记得
	serve(t, a, b)
	serve(t, b, a)
	syncBoth(a, b)
	if got := names(a.pj().lost()); got != "" {
		t.Errorf("回答过了不再问：%s", got)
	}
	syncBoth(a, b)
	list := b.pj().unwanted()
	if names(list) != "片子.mp4" || list[0].Origin != a.me().ID {
		t.Fatalf("原主人确认以后应该问备份的人：%+v", list)
	}
	answer(t, b, "clean", fp)
	b.dl.bg.Wait()
	if len(*trashed) != 1 || tree(b.pj()) != "A/留着的.mp4" || fileExists(filepath.Join(b.pj().config().ShareDir, "备份", "A", "第一集")) {
		t.Errorf("只移走这一个，空下来的文件夹也收走：%v %s", *trashed, tree(b.pj()))
	}
	if got := names(b.pj().unwanted()); got != "" || !b.pj().auto.skipped(fp) || len(b.downloadsView()) != 1 {
		t.Errorf("清理以后不再问，也不再自动备份，传输里的记录一起去掉：%s %+v", got, b.downloadsView())
	}
	syncBoth(a, b)
	if got := a.pj().droppedList(); len(got) != 0 {
		t.Errorf("没有人存着了，不用再告诉同事：%v", got)
	}
}

// 备份的人可以留着，以后不再问；原主人又放回来的，之前的回答不算数。
func TestKeepAndReturn(t *testing.T) {
	a, b, fp := gonePair(t)
	answer(t, a, "drop", fp)
	syncBoth(a, b)
	answer(t, b, "keep", fp)
	if got := names(b.pj().unwanted()); got != "" || tree(b.pj()) != "A/留着的.mp4 A/第一集/片子.mp4" {
		t.Errorf("留着的不再问，文件不动：%s", got)
	}
	regressionCheck(t, b.pj().kept.change(func(m map[string]bool) { clear(m) }))
	addMedia(t, a.pj(), "又放回来.mp4", "片子的内容")
	a.pj().noteReturned()
	syncBoth(a, b)
	if a.pj().dropped.has(fp) || names(b.pj().unwanted()) != "" {
		t.Error("原主人又放回来了，不能再让人清理")
	}
	regressionCheck(t, os.Remove(filepath.Join(a.pj().config().ShareDir, "分享", "又放回来.mp4")))
	a.pj().rescan()
	syncBoth(a, b)
	if got := names(a.pj().lost()); got == "" {
		t.Error("又删了一次，应该再问")
	}
}

// 这几种情形文件都不是删掉的：正在用同名文件重新导出、共享文件夹打不开、还没查完。
func TestNotLost(t *testing.T) {
	a, b, fp := gonePair(t)
	at := writeShareFile(t, a, "分享/第一集/片子.mp4", "新的一版，刚导出一半")
	a.pj().rescan()
	if got := names(a.pj().lost()); got != "" {
		t.Errorf("原来的位置上正在写新的一版，不是误删：%s", got)
	}
	regressionCheck(t, os.Remove(at))
	answer(t, a, "drop", fp)
	syncBoth(a, b)
	if len(b.pj().unwanted()) != 1 {
		t.Fatal("应该问备份的人")
	}
	st := a.pj().getStore()
	a.pj().shut("硬盘拔掉了")
	if len(a.pj().lost())+len(a.pj().droppedList()) != 0 {
		t.Error("共享文件夹打不开时，不能当成文件都删了")
	}
	a.pj().mu.Lock()
	a.pj().store, a.pj().scanned, a.pj().shareErr = st, nil, ""
	a.pj().mu.Unlock()
	if len(a.pj().lost())+len(a.pj().droppedList()) != 0 {
		t.Error("自己的文件还没查完，不能当成删了")
	}
}

// 恢复的位置从同事那里来，不能跑到“分享”外面。
func TestRestorePath(t *testing.T) {
	share := filepath.FromSlash("/共享")
	for rel, want := range map[string]string{
		"分享/第一集/片子.mp4": "/共享/分享/第一集/片子.mp4",
		"片子.mp4":        "/共享/分享/片子.mp4",
		"../../外面.mp4":  "/共享/分享/_/_/外面.mp4",
		"批注/x.mp4":      "/共享/分享/批注/x.mp4",
	} {
		if got := restorePath(share, rel); got != filepath.FromSlash(want) {
			t.Errorf("%s 放到了 %s", rel, got)
		}
	}
}

// 原主人通知以后，存着备份的人没开着网页时弹一条系统通知，只弹一次，点了打开清理的窗口；正看着这个项目的不弹。
func TestPushCleanable(t *testing.T) {
	a, b, fp := gonePair(t)
	old := postNote
	t.Cleanup(func() { postNote = old })
	var got []platform.Note
	postNote = func(n platform.Note) error { got = append(got, n); return nil }
	push := func(state platform.PermState) { b.pushGone(time.Now(), state) }
	if push(platform.PermOK); len(got) != 0 || len(a.pj().droppedList()) != 0 {
		t.Fatal("原主人还没说不要了：", got)
	}
	answer(t, a, "drop", fp)
	syncBoth(a, b)
	if d := a.pj().droppedList(); len(d) != 1 || d[0] != fp {
		t.Error("原主人这边要看得出已经通知了：", d)
	}
	if push(platform.PermDenied); len(got) != 0 {
		t.Fatal("不让弹")
	}
	if push(platform.PermOK); len(got) != 1 || !strings.Contains(got[0].Body, "片子.mp4") || got[0].Sub != b.pj().config().Name || noteLink(got[0].ID) != "#gone="+b.pj().id {
		t.Fatalf("%+v", got)
	}
	if push(platform.PermOK); len(got) != 1 {
		t.Error("只弹一次")
	}
	if c := restart(t, b); true {
		if c.pushGone(time.Now(), platform.PermOK); len(got) != 1 {
			t.Error("重启以后不再弹一遍")
		}
	}

	a, b, fp = gonePair(t)
	answer(t, a, "drop", fp)
	syncBoth(a, b)
	got = nil
	b.push.pageWatched("别的项目")
	push(platform.PermOK)
	if len(got) != 0 {
		t.Error("他正用着网页，先不弹")
	}
	b.push.pageWatched(b.pj().id)
	push(platform.PermOK)
	b.push.watched = time.Time{}
	if push(platform.PermOK); len(got) != 0 {
		t.Error("看着这个项目时，网页顶部已经写着了")
	}
}
