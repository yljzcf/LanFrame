package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// ---- 存进哪个文件夹（#31） ----

// 同事改了用户名、在程序里连文件一起改了名，再备份同一个文件夹都不会重传；文件夹名重启以后也记得。
func TestRenamedPeerKeepsFolder(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "小王"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	addMedia(t, a.pj(), "导出1.mp4", "片子")
	writeShareFile(t, a, "分享/工程.prproj", "工程")
	setTime(t, filepath.Join(a.pj().config().ShareDir, "分享", "工程.prproj"), time.Now().Add(-time.Hour))
	startBackup(t, b, a.me().ID, "分享")
	waitDownloads(t, b)
	if got := tree(b.pj()); got != "小王/导出1.mp4 小王/工程.prproj" {
		t.Fatal(got)
	}

	regressionCheck(t, a.setNickname("小王-剪辑"))
	list := a.pj().listing()
	if w := localPost(t, a, "/versions/rename", fmt.Sprintf(`{"group":%q,"name":"LAX43_EP03","renameFiles":true}`, list[0].Group)); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	reopen(t, b.pj()) // 从硬盘上读记录
	syncFrom(b, a)
	s.clear()
	startBackup(t, b, a.me().ID, "分享")
	v := waitDownloads(t, b)[0]
	if v.State != "done" || v.Saved != 0 || s.count("/peer/file?")+s.count("/peer/check/") != 0 {
		t.Errorf("内容都有了，不应该再传：%+v", v)
	}
	if got := tree(b.pj()); got != "小王/导出1.mp4 小王/工程.prproj" {
		t.Errorf("改名以后应该沿用原来的文件夹：%s", got)
	}
	// 新的文件也存进原来的文件夹
	writeShareFile(t, a, "分享/新的.txt", "新")
	startBackup(t, b, a.me().ID, "分享/新的.txt")
	waitDownloads(t, b)
	if got := tree(b.pj()); got != "小王/导出1.mp4 小王/工程.prproj 小王/新的.txt" {
		t.Errorf("新文件也应该在原来的文件夹里：%s", got)
	}
}

func TestSameNamedPeersKeepApart(t *testing.T) {
	quick(t)
	a, c, b := newTestApp(t, "小王"), newTestApp(t, "小王"), newTestApp(t, "B")
	serve(t, a, b)
	serve(t, c, b)
	writeShareFile(t, a, "分享/EP01/说明.txt", "第一个小王")
	writeShareFile(t, c, "分享/EP01/说明.txt", "第二个小王")
	syncFrom(b, a)
	syncFrom(b, c)
	startBackup(t, b, a.me().ID, "分享/EP01")
	startBackup(t, b, c.me().ID, "分享/EP01")
	waitDownloads(t, b)
	second := "小王（" + store.DeviceCode(c.me().ID)[:4] + "）"
	want := []string{"小王/EP01/说明.txt", second + "/EP01/说明.txt"}
	slices.Sort(want)
	if got := tree(b.pj()); got != strings.Join(want, " ") {
		t.Errorf("两个小王的文件不应该混在一起：%s", got)
	}
	v := b.downloadsView()
	if v[0].Peer != c.me().ID || v[1].Peer != a.me().ID {
		t.Errorf("列表里要带上设备 ID，网页才分得清是哪个小王：%+v", v)
	}
	offline(b, a)
	writeShareFile(t, a, "分享/再来.txt", "x")
	b.dl.mu.Lock()
	j := &dlJob{Peer: a.me().ID, PeerName: "小王", Files: []*dlFile{{}}}
	b.dl.mu.Unlock()
	if got := b.pj().sourceOf(j, b.pj().peers()).wait; got != "在等 小王（"+store.DeviceCode(a.me().ID)[:4]+"） 上线" {
		t.Errorf("等的是哪个小王也要说清楚：%s", got)
	}
}

// C 从 B 的“备份”里转手 A 的文件：存进 C 那边 A 的文件夹（就算两边的文件夹名字不一样），原主人仍然是 A。
func TestRelayedBackupGoesToOwnersFolder(t *testing.T) {
	quick(t)
	a, b, c := newTestApp(t, "小王"), newTestApp(t, "B"), newTestApp(t, "C")
	serve(t, a, b)
	serve(t, a, c)
	serve(t, b, c)
	addMedia(t, a.pj(), "EP01.mp4", "片子")
	writeShareFile(t, a, "分享/字幕.txt", "字幕")
	syncFrom(c, a)
	startBackup(t, c, a.me().ID, "分享/字幕.txt") // C 先认识了叫“小王”的 A
	waitDownloads(t, c)
	regressionCheck(t, a.setNickname("王导"))
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享") // B 认识他时已经叫“王导”
	waitDownloads(t, b)
	if got := tree(b.pj()); got != "王导/EP01.mp4 王导/字幕.txt" {
		t.Fatal(got)
	}
	offline(c, a)
	syncFrom(c, b)
	startBackup(t, c, b.me().ID, "备份/王导")
	waitDownloads(t, c)
	if got := tree(c.pj()); got != "小王/EP01.mp4 小王/字幕.txt" {
		t.Errorf("应该存进 C 这边小王的文件夹，已经有的不重复：%s", got)
	}
	if e := under(c.pj(), a.me().ID); len(e) != 1 || !e[0].Local || ownNames(c.pj()) != "" || under(c.pj(), b.me().ID) != nil && len(under(c.pj(), b.me().ID)) != 0 {
		t.Errorf("转手来的仍然是 A 的文件：%+v", e)
	}
}

// ---- 归属（#32、#11） ----

// 对方刚导出、列表里还没有就拿走了：先记成他的，不会变成自己的分享；等他的列表里出现再补全名称和版本。
func TestTakenBeforeListed(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	src := writeShareFile(t, a, "分享/EP01_v03.mp4", "刚导出的片子") // 修改时间就是现在，A 自己的列表还没列出来
	syncFrom(b, a)
	a.pj().rescan()
	if len(a.pj().listing()) != 0 {
		t.Fatal("测试前提不成立：A 已经列出来了")
	}
	startBackup(t, b, a.me().ID, "分享/EP01_v03.mp4")
	waitDownloads(t, b)
	if got := ownNames(b.pj()); got != "" {
		t.Errorf("同事的片子变成了“我的分享”：%s", got)
	}
	e := under(b.pj(), a.me().ID)
	if len(e) != 1 || e[0].Version != 3 || !e[0].Local {
		t.Fatalf("应该在 A 名下，标着本机有：%+v", e)
	}
	if l := b.pj().listing(); len(l) != 1 || l[0].Origin != a.me().ID || len(l[0].Group) != 16 {
		t.Errorf("发给同事的列表里也要记着原主人是 A：%+v", l)
	}

	setTime(t, src, time.Now().Add(-time.Hour))
	a.pj().rescan()
	regressionCheck(t, a.pj().getVersions().SetName(a.pj().listing()[0].Group, "第一集"))
	syncFrom(b, a)
	l := b.pj().listing()
	if l[0].Title != "第一集" || l[0].Group != a.pj().listing()[0].Group {
		t.Errorf("在 A 的列表里见到以后，应该补全名称和版本组：%+v", l[0])
	}
}

// 从序列帧里只挑几张：对方的列表里永远不会有，也算他的。
func TestFramesFromSequence(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	var pick []string
	for i := range 40 {
		name := fmt.Sprintf("分享/渲染/shot010_%04d.png", 1001+i)
		setTime(t, writeShareFile(t, a, name, name), time.Now().Add(-time.Hour))
		if i < 5 {
			pick = append(pick, name)
		}
	}
	a.pj().rescan()
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, pick...)
	waitDownloads(t, b)
	groups := map[string]bool{}
	for _, e := range under(b.pj(), a.me().ID) {
		groups[e.Group] = true
	}
	if ownNames(b.pj()) != "" || len(groups) != 5 {
		t.Errorf("挑来的 5 张应该在 A 名下、各是各的：自己的=%q，A 名下 %d 组", ownNames(b.pj()), len(groups))
	}
}

// 换了共享文件夹、自己把“备份”搬过去，归属记录却没有了；或者自己往“备份”里放东西：不知道是谁的，不算自己的，也不发给同事。
// 见到原主人的列表、或者再从来源备份一次，就补记回来。
func TestUnclaimedFiles(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "EP01.mp4", "片子")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享/EP01.mp4")
	waitDownloads(t, b)
	from := b.pj().config().ShareDir
	next := t.TempDir()
	if _, err := b.pj().changeFolder(next); err != nil {
		t.Fatal(err)
	}
	regressionCheck(t, os.CopyFS(filepath.Join(next, store.BackupDirName), os.DirFS(filepath.Join(from, store.BackupDirName))))
	setTime(t, filepath.Join(next, store.BackupDirName, "A", "EP01.mp4"), time.Now().Add(-time.Hour))
	mine := filepath.Join(next, store.BackupDirName, "自己放的.mp4")
	regressionCheck(t, os.WriteFile(mine, []byte("自己放的"), 0o644))
	setTime(t, mine, time.Now().Add(-time.Hour))

	offline(b, a)
	b.pj().members.setVideos(a.me().ID, nil) // 重启过，还没见到 A 的列表
	for _, name := range []string{"backups.json", "backups.json.bak"} {
		os.Remove(filepath.Join(b.pj().getStore().Dir(), name))
	}
	reopen(t, b.pj())
	if got := ownNames(b.pj()); got != "" || len(b.pj().listing()) != 0 {
		t.Errorf("“备份”里不知道是谁的，不应该算自己的、发给同事：%s %+v", got, b.pj().listing())
	}
	var sent []media.VideoEntry
	json.Unmarshal(peerGet(b, "/peer/videos", nil).Body.Bytes(), &sent)
	if len(sent) != 0 {
		t.Errorf("发给同事的列表里不应该有：%+v", sent)
	}
	if n := len(b.pj().getVersions().Listing(b.pj().videos.List(), nil, true)); n != 0 {
		t.Errorf("也不应该进自己的版本组：%d", n)
	}

	syncFrom(b, a)
	if l := b.pj().listing(); len(l) != 1 || l[0].Origin != a.me().ID || l[0].Name != "EP01.mp4" {
		t.Errorf("见到 A 的列表以后应该认出来：%+v", l)
	}
	if got := ownNames(b.pj()); got != "" {
		t.Errorf("自己放的那个仍然不算：%s", got)
	}
	// 挪到“分享”里就是自己的分享
	regressionCheck(t, os.Rename(mine, filepath.Join(next, store.OutDirName, "自己放的.mp4")))
	b.pj().rescan()
	if got := ownNames(b.pj()); got != "自己放的.mp4" {
		t.Errorf("挪到“分享”以后应该算自己的：%s", got)
	}
}

// 归属记录丢了，对方的列表里又没有：再从来源备份一次，文件是复用的，归属也要补上。
func TestReuseClaimsOwner(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "分享/刚导出.mp4", "片子")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享/刚导出.mp4")
	waitDownloads(t, b)
	// 记录丢了，重新打开
	regressionCheck(t, os.Remove(filepath.Join(b.pj().getStore().Dir(), "backups.json")))
	setTime(t, filepath.Join(b.pj().config().ShareDir, store.BackupDirName, "A", "刚导出.mp4"), time.Now().Add(-time.Hour))
	setTime(t, filepath.Join(a.pj().config().ShareDir, "分享", "刚导出.mp4"), time.Now().Add(-time.Hour))
	reopen(t, b.pj())
	if len(b.pj().listing()) != 0 {
		t.Fatal("测试前提不成立：归属还在")
	}
	startBackup(t, b, a.me().ID, "分享/刚导出.mp4")
	v := waitDownloads(t, b)[0]
	if l := b.pj().listing(); v.Saved != 0 || len(l) != 1 || l[0].Origin != a.me().ID {
		t.Errorf("复用的文件也要补记是 A 的：%+v %+v", v, l)
	}
}

// 自己的文件删了，从同事的备份里拿回来：还是自己的。“备份”里碰巧有一份和自己一样的，自己那份也照样算。
func TestOwnFileStaysOwn(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	serve(t, b, a)
	addMedia(t, a.pj(), "EP01.mp4", "片子")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享")
	waitDownloads(t, b)
	regressionCheck(t, os.Remove(filepath.Join(a.pj().config().ShareDir, "分享", "EP01.mp4")))
	a.pj().rescan()
	syncFrom(a, b)
	startBackup(t, a, b.me().ID, "备份/A/EP01.mp4")
	waitDownloads(t, a)
	mine, _ := a.pj().videoView()
	if e := findName(t, mine, "EP01.mp4"); e.Backup || e.Old || e.Missing {
		t.Errorf("拿回来的还是自己的文件：%+v", e)
	}

	root := writeShareFile(t, a, "放在根目录.mp4", "同样的内容")
	copyInBackup := writeShareFile(t, a, "备份/A/另一份.mp4", "同样的内容")
	setTime(t, root, time.Now().Add(-time.Hour))
	setTime(t, copyInBackup, time.Now().Add(-time.Hour))
	a.pj().rescan()
	if got := ownNames(a.pj()); !strings.Contains(got, "放在根目录.mp4") {
		t.Errorf("“备份”里也有一份时，自己那份不能跟着不见：%s", got)
	}
}

// ---- 旧导出（#33） ----

// 用同名文件反复导出、B 每次都备份：旧的标成旧导出、新的在前；真的删掉了的才叫备份版。
func TestOldExports(t *testing.T) {
	quick(t)
	a, b, c, d := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C"), newTestApp(t, "D")
	serve(t, a, b)
	serve(t, b, a)
	serve(t, a, c)
	serve(t, b, c)
	serve(t, b, d) // D 从没见过 A
	src := filepath.Join(a.pj().config().ShareDir, "分享", "EP01.mp4")
	at := time.Now().Add(-10 * time.Hour)
	export := func(content string) {
		at = at.Add(time.Hour)
		regressionCheck(t, os.WriteFile(src, []byte(content), 0o644))
		setTime(t, src, at)
		a.pj().rescan()
		syncFrom(b, a)
		startBackup(t, b, a.me().ID, "分享/EP01.mp4")
		waitDownloads(t, b)
	}
	for _, content := range []string{"第一次", "第二次导出", "第三次导出，最新"} {
		export(content)
	}
	show := func(list []*media.VideoEntry) string {
		var out []string
		for _, e := range list {
			tag := "现在的"
			if e.Backup {
				tag = "备份版"
			}
			if e.Old {
				tag = "旧导出"
			}
			out = append(out, fmt.Sprintf("%s v%d %d", tag, e.Version, e.Size))
		}
		return strings.Join(out, "，")
	}
	one, two, three := len("第一次"), len("第二次导出"), len("第三次导出，最新")
	online := fmt.Sprintf("现在的 v1 %d，旧导出 v1 %d，旧导出 v1 %d", three, two, one)
	syncFrom(c, a)
	syncFrom(c, b)
	syncFrom(a, b)
	syncFrom(d, b)
	if got := show(under(c.pj(), a.me().ID)); got != online {
		t.Errorf("原主人在线：%s\n应该是：%s", got, online)
	}
	mine, _ := a.pj().videoView()
	if got := show(mine); got != online {
		t.Errorf("原主人自己：%s\n应该是：%s", got, online)
	}
	never := fmt.Sprintf("备份版 v1 %d，旧导出 v1 %d，旧导出 v1 %d", three, two, one)
	if got := show(under(d.pj(), a.me().ID)); got != never {
		t.Errorf("没见过原主人：%s\n应该是：%s", got, never)
	}
	// 收起成员、只留着正在看的那一个时，也要认得出是旧导出
	old := findSize(under(c.pj(), a.me().ID), one)
	_, peers := c.pj().visibleVideos(map[string]int{a.me().ID: 0}, old.FP)
	for _, p := range peers {
		if p.ID == a.me().ID && (len(p.Videos) != 1 || !p.Videos[0].Old || p.Videos[0].Backup) {
			t.Errorf("收起时正在看的旧导出：%+v", p.Videos)
		}
	}

	regressionCheck(t, os.Remove(src))
	a.pj().rescan()
	syncFrom(c, a)
	if got := show(under(c.pj(), a.me().ID)); got != never {
		t.Errorf("原主人删掉以后，最新的一份是备份版：%s\n应该是：%s", got, never)
	}
}

func findSize(list []*media.VideoEntry, size int) *media.VideoEntry {
	for _, v := range list {
		if v.Size == int64(size) {
			return v
		}
	}
	return &media.VideoEntry{}
}

// 文件名里带版本号、各是各的文件：删掉 v01 留着 v02，v01 是备份版，不是旧导出。
func TestDeletedVersionIsNotOldExport(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "EP01_v01.mp4", "第一版")
	addMedia(t, a.pj(), "EP01_v02.mp4", "第二版的内容")
	for _, e := range a.pj().listing() {
		if e.Suggest != "" {
			regressionCheck(t, a.pj().getVersions().Answer(e.FP, true))
		}
	}
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享")
	waitDownloads(t, b)
	regressionCheck(t, os.Remove(filepath.Join(a.pj().config().ShareDir, "分享", "EP01_v01.mp4")))
	a.pj().rescan()
	syncFrom(b, a)
	if e := findName(t, under(b.pj(), a.me().ID), "EP01_v01.mp4"); !e.Backup || e.Old {
		t.Errorf("删掉的旧版本应该是备份版：%+v", e)
	}
}

// ---- 记录文件（#1、SPEC B.10） ----

func TestBackupRecordsSurviveDamage(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "EP01.mp4", "片子")
	addMedia(t, a.pj(), "EP02.mp4", "第二集")
	syncFrom(b, a)
	for _, name := range []string{"分享/EP01.mp4", "分享/EP02.mp4"} {
		startBackup(t, b, a.me().ID, name)
		waitDownloads(t, b)
	}
	offline(b, a)
	b.pj().members.setVideos(a.me().ID, nil)
	file := filepath.Join(b.pj().getStore().Dir(), "backups.json")
	reopen := func() error {
		_, err := b.pj().openShare(b.pj().config().ShareDir, false, nil)
		b.pj().rescan()
		return err
	}

	// 断电后常见的样子：全是 0。用上一份恢复，只差最后一次的
	regressionCheck(t, os.WriteFile(file, make([]byte, 300), 0o644))
	regressionCheck(t, reopen())
	if l := b.pj().listing(); len(l) != 1 || l[0].Name != "EP01.mp4" || ownNames(b.pj()) != "" {
		t.Errorf("应该用上一份恢复，没恢复的也不能变成自己的：%+v", l)
	}
	// 两份都坏了：从空的开始，也不能变成自己的分享
	regressionCheck(t, os.WriteFile(file, []byte("{"), 0o644))
	regressionCheck(t, os.WriteFile(file+".bak", []byte("{"), 0o644))
	regressionCheck(t, reopen())
	if ownNames(b.pj()) != "" || len(b.pj().listing()) != 0 {
		t.Errorf("归属记录全丢了，同事的片子也不能变成“我的分享”：%s", ownNames(b.pj()))
	}
	syncFrom(b, a)
	if l := b.pj().listing(); len(l) != 2 || l[0].Origin != a.me().ID {
		t.Errorf("见到原主人以后应该都补回来：%+v", l)
	}
	b.flush()

	// 读不出来（没有权限、被占用）：按共享文件夹打不开处理，原来的记录不能被盖掉
	if os.Getuid() == 0 {
		t.Skip("管理员不受文件权限限制")
	}
	before := readFile(t, file)
	regressionCheck(t, os.Chmod(file, 0))
	if err := reopen(); err == nil || strings.Contains(err.Error(), "denied") {
		t.Errorf("归属读不出来时应该报错，过一会儿再试，不显示英文：%v", err)
	}
	b.flush()
	regressionCheck(t, os.Chmod(file, 0o644))
	if readFile(t, file) != before {
		t.Error("读不出来的时候不能往回写")
	}
	regressionCheck(t, reopen())
	if len(b.pj().listing()) != 2 {
		t.Error("恢复以后归属应该还在")
	}
}

// 来源文件夹记不下来时要告诉用户，不能悄悄开始：不然改名以后就对不上了。
func TestSourceFolderSaveFailure(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "a.txt", "a")
	syncFrom(b, a)
	old := saveJSON
	t.Cleanup(func() { saveJSON = old })
	saveJSON = func(p string, v any) error {
		if filepath.Base(p) == "sources.json" {
			return errors.New("sources 写不进去")
		}
		return old(p, v)
	}
	if _, err := b.pj().startDownloads(a.me().ID, []string{"a.txt"}); err == nil || len(b.downloadsView()) != 0 {
		t.Errorf("应该报错，不留下任务：%v", err)
	}
	// 自动备份每 5 秒会再试一次，不能每次都写日志
	addMedia(t, a.pj(), "x.png", "x")
	syncFrom(b, a)
	localPost(t, b, "/autobackup", `{"on":true}`)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	for range 5 {
		b.pj().autoBackup()
	}
	log.SetOutput(os.Stderr)
	if n := strings.Count(logs.String(), "\n"); n != 1 || !strings.Contains(logs.String(), "sources 写不进去") {
		t.Errorf("同一个原因应该只写一行日志：%s", logs.String())
	}
	saveJSON = old
	startBackup(t, b, a.me().ID, "a.txt")
	waitDownloads(t, b)
	if tree(b.pj()) != "A/a.txt" {
		t.Error(tree(b.pj()))
	}
}

// 对方给的清单里有奇怪的内容（往外跳的路径、假的原主人、空项）时，不出错，也不写到“备份”外面。
func TestStrangeListing(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("deep") == "1" {
			fmt.Fprint(w, `{"files":[{"path":"../../../外面.txt","size":1},{"path":"备份/某人/x.txt","size":1},{"path":"","size":1},{"path":"/etc/passwd","size":1},{"path":"分享/..","size":1}],"owners":{"某人":"不是设备 ID"}}`)
			return true
		}
		if r.URL.Path == "/peer/file" {
			w.Header().Set("Content-Length", "1")
			fmt.Fprint(w, "x")
			return true
		}
		if strings.HasPrefix(r.URL.Path, "/peer/check/") {
			fmt.Fprint(w, "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881")
			return true
		}
		return false
	})
	startBackup(t, b, a.me().ID, "素材")
	v := waitDownloads(t, b)[0]
	root := filepath.Join(b.pj().config().ShareDir, store.BackupDirName)
	b.dl.mu.Lock()
	for _, f := range b.dl.jobs[0].Files {
		if !inside(root, f.Local) || f.Local == root {
			t.Errorf("写到“备份”外面去了：%s", f.Local)
		}
	}
	b.dl.mu.Unlock()
	if v.State != "done" || !strings.Contains(tree(b.pj()), "某人/x.txt") {
		t.Errorf("%+v %s", v, tree(b.pj()))
	}
	if len(b.pj().getSources().owners()) != 1 {
		t.Errorf("假的设备 ID 不应该记下来：%v", b.pj().getSources().owners())
	}
}

// 备份进行中共享文件夹被关掉（硬盘拔了，程序按打不开处理）：不崩溃，恢复以后接着备份。
func TestShareClosedDuringBackup(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	writeShareFile(t, a, "分享/刚导出.mp4", "片子")
	pj := b.pj()
	closeShare := func() { pj.shut("共享文件夹不存在了") }
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/peer/check/") {
			closeShare() // 正在核对的时候
		}
		return false
	})
	startBackup(t, b, a.me().ID, "分享/刚导出.mp4")
	b.scheduleDownloads()
	b.dl.bg.Wait()
	if _, err := pj.startDownloads(a.me().ID, []string{"分享"}); err == nil {
		t.Error("共享文件夹打不开时应该报错")
	}
	b.downloadsView()
	pj.claimBackups()
	pj.flushBackups()
	pj.autoBackup()
	s.set(nil)
	reopen(t, pj)
	if v := waitDownloads(t, b)[0]; v.State != "done" {
		t.Errorf("恢复以后应该备份完：%+v", v)
	}
	if e := under(pj, a.me().ID); len(e) != 1 || !e[0].Local {
		t.Errorf("归属也要记得是 A 的：%+v", e)
	}
}

// 换共享文件夹时归属记录会一起带过去。“备份”没搬过去的，不能当成用户自己删的，自动备份要在新文件夹里补上；
// 搬过去了的不用再传，之后真的删掉了才不再备份。
func TestAutoBackupAfterFolderChange(t *testing.T) {
	for _, moved := range []bool{false, true} {
		t.Run(fmt.Sprintf("搬了备份=%v", moved), func(t *testing.T) {
			a, b := autoPair(t)
			addMedia(t, a.pj(), "x.mp4", "x")
			if got := runAuto(t, a, b); got != "x.mp4" {
				t.Fatal(got)
			}
			clearAll(t, b)
			b.flush()
			from, next := b.pj().config().ShareDir, t.TempDir()
			sync := filepath.Join(next, store.SyncDirName)
			regressionCheck(t, os.MkdirAll(filepath.Join(sync, "records"), 0o755))
			regressionCheck(t, os.WriteFile(filepath.Join(sync, "backups.json"), []byte(readFile(t, filepath.Join(from, store.SyncDirName, "backups.json"))), 0o644))
			if moved {
				regressionCheck(t, os.CopyFS(filepath.Join(next, store.BackupDirName), os.DirFS(filepath.Join(from, store.BackupDirName))))
				setTime(t, filepath.Join(next, store.BackupDirName, "A", "x.mp4"), time.Now().Add(-time.Hour))
			}
			_, err := b.pj().changeFolder(next)
			regressionCheck(t, err)
			if got := runAuto(t, a, b); got != "x.mp4" || len(b.downloadsView()) != map[bool]int{false: 1, true: 0}[moved] {
				t.Errorf("新文件夹里应该有一份，搬过来的不用再传：%q %+v", got, b.downloadsView())
			}
			clearAll(t, b)
			regressionCheck(t, os.Remove(filepath.Join(next, store.BackupDirName, "A", "x.mp4")))
			if got := runAuto(t, a, b); got != "" {
				t.Errorf("这次是用户自己删的，不应该再备份：%q", got)
			}
		})
	}
}

// 归属记录隔两秒才写一次。换共享文件夹之前要先写下，换回来时才认得是谁的。
func TestFlushBeforeChangingFolder(t *testing.T) {
	a, b := autoPair(t)
	addMedia(t, a.pj(), "x.mp4", "x")
	syncFrom(b, a)
	b.pj().autoBackup()
	until(t, b, "自动备份好", func() bool { return backedUp(b) == "x.mp4" })
	b.dl.bg.Wait()
	offline(b, a)
	b.pj().members.setVideos(a.me().ID, nil)
	old := b.pj().config().ShareDir
	for _, dir := range []string{t.TempDir(), old} {
		_, err := b.pj().changeFolder(dir)
		regressionCheck(t, err)
		b.dl.bg.Wait() // 换好以后在后台扫描
	}
	if l := b.pj().listing(); len(l) != 1 || l[0].Origin != a.me().ID {
		t.Errorf("换回来以后应该还认得：%+v", l)
	}
}
