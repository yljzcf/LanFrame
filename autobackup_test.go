package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lanreview/internal/store"
)

// autoPair 是 A（分享）和 B（开了自动备份，上限 1MB）。B 已经和 A 同步过一轮。
func autoPair(t *testing.T) (a, b *App) {
	t.Helper()
	oldBase, oldFree := retryBase, freeSpace
	retryBase = 10 * time.Millisecond
	freeSpace = func(string) (uint64, error) { return 100 << 30, nil }
	t.Cleanup(func() { retryBase, freeSpace = oldBase, oldFree })
	a, b = newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	if w := localPost(t, b, "/autobackup", `{"on":true,"limitMB":1}`); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	return a, b
}

// runAuto 同步一轮，再反复安排自动备份，直到没有可做的。返回 B 的"备份/A"里有哪些文件。
func runAuto(t *testing.T, a, b *App) string {
	t.Helper()
	syncFrom(b, a)
	for range 10 {
		b.pj().autoBackup()
		waitDownloads(t, b)
		b.pj().rescan()
	}
	return backedUp(b)
}

func backedUp(b *App) string {
	entries, _ := os.ReadDir(filepath.Join(b.pj().config().ShareDir, store.BackupDirName, "A"))
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

const mb = 1 << 20

// 只备份大小合适的、最新的版本，一次一个；备份过的不再下，也算在原主人名下。
func TestAutoBackup(t *testing.T) {
	a, b := autoPair(t)
	addMedia(t, a.pj(), "X_v01.mp4", "旧版本")
	addMedia(t, a.pj(), "大片.mp4", strings.Repeat("大", mb))
	addMedia(t, a.pj(), "海报.png", "图")
	addMedia(t, a.pj(), "X_v02.mp4", "新版本")
	for _, e := range a.pj().listing() {
		if e.Suggest != "" {
			if err := a.pj().getVersions().Answer(e.FP, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	syncFrom(b, a)
	b.pj().autoBackup()
	b.pj().autoBackup()
	if v := b.downloadsView(); len(v) != 1 || !v[0].Auto {
		t.Fatalf("应该一次只安排一个：%+v", v)
	}
	if got := runAuto(t, a, b); got != "X_v02.mp4 海报.png" {
		t.Fatalf("应该只备份新版本和海报：%s", got)
	}
	if v := b.pj().autoView(); v.Todo != 0 || !v.On || v.LimitMB != 1 {
		t.Errorf("都备份完了：%+v", v)
	}
	if mine, _ := b.pj().videoView(); len(mine) != 0 {
		t.Error("自动备份的也不算 B 自己的视频")
	}
	n := len(b.downloadsView())

	// 用户在访达里删掉了一个：不再下回来
	os.Remove(filepath.Join(b.pj().config().ShareDir, store.BackupDirName, "A", "海报.png"))
	clearAll(t, b)
	if got := runAuto(t, a, b); got != "X_v02.mp4" || n != 2 || len(b.downloadsView()) != 0 {
		t.Errorf("自己删掉的不应该再自动下：%s，之前 %d 条记录", got, n)
	}
	// 上限改大：大的也备份
	if w := localPost(t, b, "/autobackup", `{"limitMB":500}`); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if got := runAuto(t, a, b); got != "X_v02.mp4 大片.mp4" {
		t.Errorf("上限改大以后，大片也应该备份：%s", got)
	}
	if w := localPost(t, b, "/autobackup", `{"limitMB":0}`); w.Code == http.StatusOK {
		t.Error("上限不能是 0")
	}
}

// 下完一个马上接下一个，不用等定时检查。
func TestAutoBackupChains(t *testing.T) {
	a, b := autoPair(t)
	for _, n := range []string{"a.png", "b.png", "c.png"} {
		addMedia(t, a.pj(), n, n)
	}
	syncFrom(b, a)
	b.pj().autoBackup()
	for deadline := time.Now().Add(5 * time.Second); backedUp(b) != "a.png b.png c.png"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("应该接着把三个都备份完：%s", backedUp(b))
		}
		b.scheduleDownloads()
	}
	waitDownloads(t, b)
	if n := len(b.downloadsView()); n != 3 {
		t.Errorf("每个文件应该只下一次：%d", n)
	}
}

// 默认就开着，更新之前加入的项目也一样；关掉的不备份，也不会自己又打开；分享的人不让下载文件时不备份，但自己点"备份"照常能用。
func TestAutoBackupRespectsOwner(t *testing.T) {
	a, b := autoPair(t)
	c := newTestApp(t, "C")
	serve(t, a, c)
	addMedia(t, a.pj(), "x.mp4", "x")
	if v := c.pj().autoSummary(); !v.On || v.LimitMB != autoLimitMB {
		t.Errorf("刚加入的项目应该默认开着自动备份：%+v", v)
	}
	// 0.8.0 的配置：开着的写着 autoBackup，没开的什么都不写。更新以后都是开着的
	path := filepath.Join(c.dataDir, "config.json")
	if s := readFile(t, path); strings.Contains(s, `utoBackup":`) {
		t.Fatalf("没动过的不该写进配置：%s", s)
	}
	if c = restart(t, c); !c.pj().autoSummary().On {
		t.Error("以前加入的项目，更新以后也应该开着")
	}
	if w := localPost(t, c, "/autobackup", `{"on":false}`); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if c = restart(t, c); c.pj().autoSummary().On {
		t.Error("关掉以后重新打开程序，不能又自己打开")
	}
	serve(t, a, c)
	if got := runAuto(t, a, c); got != "" {
		t.Errorf("关掉了自动备份，不应该下：%s", got)
	}

	syncFrom(b, a)
	p := b.pj().peers()[0]
	p.Files = false
	if len(b.pj().autoTodo([]Peer{p})) != 0 {
		t.Error("不应自动备份关闭分享的成员文件")
	}
	if err := b.pj().startVideoBackup(a.me().ID, a.pj().videos.List()[0].FP, false); err != nil {
		t.Errorf("自己点备份应该照常能用：%v", err)
	}
	waitDownloads(t, b)
	if got := backedUp(b); got != "x.mp4" {
		t.Errorf("自己点的应该备份好：%s", got)
	}
}

// 磁盘快满了先停下，腾出来以后接着；取消过的不再自动下，重新打开才算上；关掉时没下完的不要了。
func TestAutoBackupStops(t *testing.T) {
	a, b := autoPair(t)
	addMedia(t, a.pj(), "x.mp4", "x")
	syncFrom(b, a)
	free := uint64(autoKeepFree - 1)
	freeSpace = func(string) (uint64, error) { return free, nil }
	b.pj().autoBackup()
	if v := b.pj().autoView(); !v.Low || len(b.downloadsView()) != 0 {
		t.Fatalf("磁盘快满了应该停下：%+v", v)
	}
	free = 100 << 30
	b.pj().autoBackup()
	views := b.downloadsView()
	if len(views) != 1 || b.pj().autoView().Low {
		t.Fatalf("腾出空间以后应该接着：%+v", views)
	}
	free = 1 << 30 // 排上队以后磁盘又满了
	b.pj().autoBackup()
	b.scheduleDownloads()
	if v := b.downloadsView(); v[0].State != "nospace" {
		t.Errorf("没开始的应该停着：%+v", v[0])
	}
	free = 100 << 30
	b.pj().autoBackup()

	if err := b.cancelDownload(views[0].ID); err != nil {
		t.Fatal(err)
	}
	clearAll(t, b)
	b.pj().auto = loadAuto(b.pj().auto.path) // 重启后也记得
	if got := runAuto(t, a, b); got != "" {
		t.Errorf("取消过的不应该再自动下：%s", got)
	}
	localPost(t, b, "/autobackup", `{"on":false}`)
	localPost(t, b, "/autobackup", `{"on":true}`)
	b.pj().autoBackup()
	if len(b.downloadsView()) != 1 {
		t.Fatal("重新打开以后，取消过的也应该算上")
	}
	localPost(t, b, "/autobackup", `{"on":false}`)
	if v := b.downloadsView(); len(v) != 0 {
		t.Errorf("关掉以后，没下完的不要了：%+v", v)
	}
	if got := runAuto(t, a, b); got != "" {
		t.Errorf("关掉以后不应该再下：%s", got)
	}
}

// 用户自己点的在前：有没下完的时候不安排自动的；自动的排着队时自己点备份，提到前面。
// 没下成的留在列表里等用户处理，不会一遍遍重新排。
func TestAutoBackupYields(t *testing.T) {
	a, b := autoPair(t)
	addMedia(t, a.pj(), "x.mp4", "x")
	writeShareFile(t, a, "素材/a.txt", "a")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "素材")
	b.pj().autoBackup()
	if v := b.downloadsView(); len(v) != 1 || v[0].Auto {
		t.Fatalf("自己点的还没下完，自动的先等着：%+v", v)
	}
	waitDownloads(t, b)
	b.pj().autoBackup()
	if v := b.downloadsView(); len(v) != 2 || !v[0].Auto {
		t.Fatalf("自己点的下完了，应该轮到自动的：%+v", v)
	}
	fp := a.pj().videos.List()[0].FP
	if err := b.pj().startVideoBackup(a.me().ID, fp, false); err != nil {
		t.Fatal(err)
	}
	if v := b.downloadsView(); len(v) != 2 || v[0].Auto {
		t.Fatalf("自己点了备份，应该把排着队的提到前面，不另建一项：%+v", v)
	}
	b.dl.mu.Lock()
	j := b.dl.jobs[1]
	j.Auto, j.Files[0].Err = true, "下不动"
	b.dl.mu.Unlock()
	for range 5 {
		b.pj().autoBackup()
	}
	if v := b.downloadsView(); len(v) != 2 || v[0].State != "failed" {
		t.Errorf("没下成的不应该一遍遍重新排：%+v", v)
	}
}

// 下载列表里自动备份的记录只留最近的。
func TestTrimAuto(t *testing.T) {
	b := newTestApp(t, "B")
	id := b.pj().id
	for i := range autoKeepDone + 5 {
		b.dl.jobs = append(b.dl.jobs, &dlJob{ID: string(rune('a' + i)), Project: id, Auto: i != 0, Files: []*dlFile{{Done: true}}})
	}
	b.dl.trimAuto(id)
	if n := len(b.dl.jobs); n != autoKeepDone+1 || b.dl.jobs[0].Auto || b.dl.jobs[1].ID != string(rune('a'+5)) {
		t.Fatalf("应该留下自己点的一条和最近 %d 条自动的：%d", autoKeepDone, n)
	}
}
