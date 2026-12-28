package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lanreview/internal/store"
)

// 换了共享文件夹：传输列表里还留着以前的记录，也要给新文件夹重新备份；有一个安排不上的，后面的照常。
func TestAutoBackupAfterChangeWithRecords(t *testing.T) {
	a, b := autoPair(t)
	out := filepath.Join(a.pj().config().ShareDir, store.OutDirName)
	for i := range 3 {
		addMedia(t, a.pj(), fmt.Sprintf("素材%d.mp4", i), fmt.Sprint("素材", i))
		setTime(t, filepath.Join(out, fmt.Sprintf("素材%d.mp4", i)), time.Now().Add(-time.Duration(30+i)*time.Hour))
	}
	addMedia(t, a.pj(), "成片.mp4", "第一次导出")
	setTime(t, filepath.Join(out, "成片.mp4"), time.Now().Add(-20*time.Hour))
	a.pj().rescan()
	runAuto(t, a, b)
	// 旧的改名留着，又导出一个同名的：本机同一个位置，先后记过两个内容
	regressionCheck(t, os.Rename(filepath.Join(out, "成片.mp4"), filepath.Join(out, "成片_旧.mp4")))
	a.pj().rescan()
	addMedia(t, a.pj(), "成片.mp4", "第二次导出，改过了")
	runAuto(t, a, b)

	_, err := b.pj().changeFolder(t.TempDir())
	regressionCheck(t, err)
	b.dl.bg.Wait()
	if got := runAuto(t, a, b); got != "成片.mp4 成片_旧.mp4 素材0.mp4 素材1.mp4 素材2.mp4" {
		t.Errorf("新文件夹里应该重新备份一份：%s", got)
	}
}

// 原主人刚打开程序、还在整理文件时，按指纹问他会说没有。要等他整理完，不能当成失败。
func TestWaitForOwnerScanning(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "片子.mp4", "片子")
	syncFrom(b, a)
	setScanning := func(on bool) {
		b.pj().members.mu.Lock()
		defer b.pj().members.mu.Unlock()
		b.pj().members.m[a.me().ID].scanning = on
	}
	setScanning(true)
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, under(b.pj(), a.me().ID)[0].FP, false))
	b.scheduleDownloads()
	b.dl.bg.Wait()
	if v := b.downloadsView()[0]; v.State != "waiting" || v.Wait != "A 正在整理文件，稍等" {
		t.Fatalf("应该等他：%+v", v)
	}
	setScanning(false)
	if v := waitDownloads(t, b)[0]; v.State != "done" {
		t.Errorf("整理完就该接着备份：%+v", v)
	}
}

// 自己的文件还没查完时不备份：不知道哪些已经有了、哪些是自己的，会多存一份，还会把自己的当成同事的。
func TestBackupWaitsForOwnScan(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "片子.mp4", "片子")
	syncFrom(b, a)
	fp := under(b.pj(), a.me().ID)[0].FP
	b.pj().mu.Lock()
	b.pj().scanned = nil
	b.pj().mu.Unlock()
	setVar(t, &scanWait, 0)
	if err := b.pj().startVideoBackup(a.me().ID, fp, false); err != errScanFirst {
		t.Errorf("备份一个：%v", err)
	}
	if _, err := b.pj().startDownloads(a.me().ID, []string{store.OutDirName}); err != errScanFirst {
		t.Errorf("备份文件夹：%v", err)
	}
	setVar(t, &scanWait, 5*time.Second)
	time.AfterFunc(100*time.Millisecond, b.pj().rescan) // 很快就能查完的，等一下就行
	if err := b.pj().startVideoBackup(a.me().ID, fp, false); err != nil {
		t.Errorf("查完了：%v", err)
	}
	waitDownloads(t, b)
}

// 本机记着的位置上后来换成了别的文件，不能说“本机已经有了”。
func TestHasCopyWhenReplaced(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	src := filepath.Join(a.pj().config().ShareDir, store.OutDirName, "X.mp4")
	addMedia(t, a.pj(), "X.mp4", "第一次导出")
	syncFrom(b, a)
	first := under(b.pj(), a.me().ID)[0].FP
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, first, false))
	waitDownloads(t, b)
	clearAll(t, b)
	regressionCheck(t, os.Remove(filepath.Join(b.pj().config().ShareDir, store.BackupDirName, "A", "X.mp4")))
	b.pj().rescan()
	regressionCheck(t, os.WriteFile(src, []byte("第二次导出，不一样"), 0o644))
	setTime(t, src, time.Now().Add(-30*time.Minute))
	a.pj().rescan()
	syncFrom(b, a)
	second := findName(t, under(b.pj(), a.me().ID), "X.mp4").FP
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, second, false))
	waitDownloads(t, b)
	b.pj().rescan()
	if b.pj().hasCopy(first) || !b.pj().hasCopy(second) {
		t.Errorf("第一次的已经没有了，第二次的有：%v %v", b.pj().hasCopy(first), b.pj().hasCopy(second))
	}
}

// 取消过一次、又重新备份好了：再点旧的那条“重试”不会多存一份；重新打开程序以后删掉旧的那条，也不动备份好的文件。
func TestCanceledThenBackedUpAgain(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	src := writeShareFile(t, a, "分享/素材/镜头.mov", "第一次导出")
	setTime(t, src, time.Now().Add(-2*time.Hour))
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享/素材")
	old := b.downloadsView()[0].ID
	regressionCheck(t, b.cancelDownload(old))
	startBackup(t, b, a.me().ID, "分享/素材")
	done := waitDownloads(t, b)[0].ID
	regressionCheck(t, b.clearDownloads([]string{done}))
	b.flush()
	b2 := restart(t, b)
	b2.scheduleDownloads()
	b2.dl.bg.Wait()
	trashed := stubTrash(t)
	if v := b2.downloadsView()[0]; v.State != "canceled" || v.Saved != 0 {
		t.Errorf("取消的那次什么都没写下：%+v", v)
	}
	if res, err := b2.deleteDownload(old); err != nil || res.Moved != 0 || len(*trashed) != 0 {
		t.Errorf("不该动后来备份好的：%+v %v", res, err)
	}

	serve(t, a, b2)
	syncFrom(b2, a)
	startBackup(t, b2, a.me().ID, "分享/素材")
	clearAll(t, b2)
	regressionCheck(t, os.WriteFile(src, []byte("第二次导出，改过了"), 0o644))
	setTime(t, src, time.Now().Add(-time.Hour))
	regressionCheck(t, os.RemoveAll(filepath.Join(b2.pj().config().ShareDir, store.BackupDirName, "A")))
	b2.pj().rescan()
	startBackup(t, b2, a.me().ID, "分享/素材")
	old = b2.downloadsView()[0].ID
	regressionCheck(t, b2.cancelDownload(old))
	regressionCheck(t, os.WriteFile(src, []byte("第三次导出，又改过"), 0o644))
	setTime(t, src, time.Now().Add(-30*time.Minute))
	startBackup(t, b2, a.me().ID, "分享/素材")
	waitDownloads(t, b2)
	regressionCheck(t, b2.retryDownload(old))
	waitDownloads(t, b2)
	if got := tree(b2.pj()); got != "A/素材/镜头.mov" {
		t.Errorf("同样的内容又存了一份：%s", got)
	}
}

// 上次对方读不了的子文件夹，重试时发现已经没有要传的了：照样有完成时间，提示和排序都靠它。
func TestRetryWithNothingLeft(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件夹权限模拟读不了")
	}
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "素材/a.txt", "a")
	locked := filepath.Join(a.pj().config().ShareDir, "素材", "录音")
	regressionCheck(t, os.Mkdir(locked, 0))
	defer os.Chmod(locked, 0o755)
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "素材")
	v := waitDownloads(t, b)[0]
	regressionCheck(t, os.Chmod(locked, 0o755))
	regressionCheck(t, b.retryDownload(v.ID))
	if v = waitDownloads(t, b)[0]; v.State != "done" || v.DoneAt == 0 {
		t.Errorf("应该算备份好了：%+v", v)
	}
}

// 传好以后没能改成正式的名字：不能记成“备份过”，不然会当成用户自己删掉的，再也不自动备份。
// 这期间用户自己放了同名文件的，另起名字，不盖掉。
func TestFinishFile(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "片子.mp4", "片子")
	syncFrom(b, a)
	fp := under(b.pj(), a.me().ID)[0].FP
	dir := filepath.Join(b.pj().config().ShareDir, store.BackupDirName, "A")
	old := markDownloaded
	t.Cleanup(func() { markDownloaded = old })
	markDownloaded = func(p string) error { return os.Remove(p) } // 临时文件没了，改名一定失败
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, fp, false))
	b.scheduleDownloads()
	b.dl.bg.Wait()
	if b.pj().getBackups().StoredIn(fp, b.pj().config().ShareDir) {
		t.Error("没存成，不能记成备份过")
	}
	markDownloaded = func(string) error {
		return os.WriteFile(filepath.Join(dir, "片子.mp4"), []byte("用户自己放的"), 0o644)
	}
	if v := waitDownloads(t, b)[0]; v.State != "done" || v.Name != "片子 (1).mp4" {
		t.Errorf("应该另起名字：%+v", v)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "片子.mp4")); string(data) != "用户自己放的" {
		t.Errorf("用户自己放的被盖掉了：%s", data)
	}
	if entries, _ := os.ReadDir(dir); strings.Contains(fmt.Sprint(entries), partExt) {
		t.Errorf("不该留下没传完的：%v", entries)
	}
}
