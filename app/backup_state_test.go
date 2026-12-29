package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"lanreview/internal/store"
)

// halfway 让 /peer/file 和 /peer/video/ 每次只给一半就停住，直到对方断开。
func halfway(h http.Handler) func(w http.ResponseWriter, r *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/peer/file" && !strings.HasPrefix(r.URL.Path, "/peer/video/") {
			return false
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes()[:rec.Body.Len()/2])
		http.NewResponseController(w).Flush()
		<-r.Context().Done()
		return true
	}
}

// ---- 取消留着断点（#34） ----

func TestCancelKeepsProgress(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	content := strings.Repeat("0123456789", 100000) // 1MB
	writeShareFile(t, a, "大片.mov", content)
	h := a.routes()
	s.set(halfway(h))
	startBackup(t, b, a.me().ID, "大片.mov")
	id := b.downloadsView()[0].ID
	until(t, b, "传到一半", func() bool { return b.downloadsView()[0].Got == 500000 })
	regressionCheck(t, b.cancelDownload(id))
	b.dl.bg.Wait()
	v := b.downloadsView()[0]
	if v.State != "canceled" || v.Got != 500000 || v.Err != "" || v.DoneAt != 0 || len(parts(b.pj())) != 1 {
		t.Fatalf("取消后应该留着传好的一半：%+v，断点 %v", v, parts(b.pj()))
	}

	var ranges []string
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/peer/file" {
			ranges = append(ranges, r.Header.Get("Range"))
		}
		return false
	})
	regressionCheck(t, b.retryDownload(id))
	if v := waitDownloads(t, b)[0]; v.State != "done" || v.DoneAt == 0 {
		t.Fatalf("%+v", v)
	}
	if len(ranges) != 1 || ranges[0] != "bytes=500000-" {
		t.Errorf("重试应该从断点接着传：%q", ranges)
	}
	if readFile(t, filepath.Join(b.pj().config().ShareDir, "备份", "A", "大片.mov")) != content || len(parts(b.pj())) != 0 {
		t.Error("内容不对，或者留下了临时文件")
	}
	if err := b.cancelDownload(id); err == nil {
		t.Error("已经备份好的不应该能取消")
	}
}

// 取消以后没点“重试”，而是重新选了一次：也接着原来那一半传，不多占一份硬盘。
func TestSelectAgainAfterCancelContinues(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	addMedia(t, a.pj(), "片子.mp4", strings.Repeat("0123456789", 1000))
	writeShareFile(t, a, "素材/大文件.bin", strings.Repeat("abcdefghij", 1000))
	syncFrom(b, a)
	fp := under(b.pj(), a.me().ID)[0].FP
	h := a.routes()
	for name, start := range map[string]func(){
		"浏览文件": func() { startBackup(t, b, a.me().ID, "素材") },
		"列表上点": func() { regressionCheck(t, b.pj().startVideoBackup(a.me().ID, fp, false)) },
	} {
		clearAll(t, b)
		s.set(halfway(h))
		start()
		until(t, b, "传到一半", func() bool { return b.downloadsView()[0].Got == 5000 })
		regressionCheck(t, b.cancelDownload(b.downloadsView()[0].ID))
		b.dl.bg.Wait()
		var ranges []string
		s.set(func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/peer/file" || strings.HasPrefix(r.URL.Path, "/peer/video/") {
				ranges = append(ranges, r.Header.Get("Range"))
			}
			return false
		})
		start()
		if v := waitDownloads(t, b)[0]; v.State != "done" || len(ranges) != 1 || ranges[0] != "bytes=5000-" || len(parts(b.pj())) != 0 {
			t.Errorf("%s：应该接着传：%+v %q %v", name, v, ranges, parts(b.pj()))
		}
		if n := len(b.downloadsView()); name == "列表上点" && n != 1 {
			t.Errorf("同一个文件不应该多出一条记录：%d", n)
		}
	}
}

// 删除、清除记录，自动清理旧记录，退出项目，关掉自动备份：没传完的部分都要一起删，不能留下看不见的大文件。
func TestLeftoverPartsAreRemoved(t *testing.T) {
	quick(t)
	for name, remove := range map[string]func(b *App, id string) error{
		"删除记录": func(b *App, id string) error { _, err := b.deleteDownload(id); return err },
		"清除记录": func(b *App, id string) error { return b.clearDownloads([]string{id}) },
		"旧记录太多": func(b *App, id string) error {
			for range autoKeepDone {
				b.dl.jobs = append(b.dl.jobs, &dlJob{ID: store.RandomHex(4), Project: b.pj().id, Auto: true, Files: []*dlFile{{Done: true}}})
			}
			b.dl.trimAuto(b.pj().id)
			return nil
		},
		"退出项目": func(b *App, id string) error { return b.removeProject(b.pj().id) },
	} {
		t.Run(name, func(t *testing.T) {
			a, b := newTestApp(t, "A"), newTestApp(t, "B")
			s := spyOn(t, a, b)
			addMedia(t, a.pj(), "片子.mp4", strings.Repeat("0123456789", 1000))
			syncFrom(b, a)
			s.set(halfway(a.routes()))
			regressionCheck(t, b.pj().startVideoBackup(a.me().ID, under(b.pj(), a.me().ID)[0].FP, true))
			until(t, b, "传到一半", func() bool { return b.downloadsView()[0].Got == 5000 })
			id := b.downloadsView()[0].ID
			pj := b.pj()
			if name != "退出项目" { // 退出项目时正在传的也要停下、删掉
				regressionCheck(t, b.cancelDownload(id))
				b.dl.bg.Wait()
				if len(parts(pj)) != 1 {
					t.Fatal("测试前提不成立：没有断点")
				}
			}
			regressionCheck(t, remove(b, id))
			b.dl.bg.Wait()
			if left := parts(pj); len(left) != 0 {
				t.Errorf("留下了没传完的部分：%v", left)
			}
		})
	}
}

// ---- 保存（#36） ----

func TestSavesAreBatched(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	for i := range 300 {
		writeShareFile(t, a, fmt.Sprintf("帧/f%03d.txt", i), fmt.Sprint(i))
	}
	writeShareFile(t, a, "单个.txt", "x")
	syncFrom(b, a)
	var main, lists atomic.Int32
	oldJSON, oldSafe := saveJSON, saveSafe
	t.Cleanup(func() { saveJSON, saveSafe = oldJSON, oldSafe })
	saveJSON = func(p string, v any) error {
		if p == b.dl.path {
			main.Add(1)
		}
		return oldJSON(p, v)
	}
	saveSafe = func(p string, data []byte) error { lists.Add(1); return oldSafe(p, data) }
	startBackup(t, b, a.me().ID, "帧")
	if v := waitDownloads(t, b)[0]; v.State != "done" || v.Saved != 300 {
		t.Fatalf("%+v", v)
	}
	if m, l := main.Load(), lists.Load(); m > 3 || l > 3 {
		t.Errorf("300 个文件不应该一个写一次：任务列表写了 %d 次，清单写了 %d 次", m, l)
	}
	if st, _ := os.Stat(b.dl.path); st.Size() > 2000 {
		t.Errorf("文件多的清单应该另存，downloads.json 却有 %d 字节", st.Size())
	}
	lists.Store(0)
	startBackup(t, b, a.me().ID, "单个.txt")
	waitDownloads(t, b)
	if n := lists.Load(); n != 0 {
		t.Errorf("已经结束的任务，清单不应该跟着重写：%d 次", n)
	}

	// 重启以后都还在，能移走；清掉以后清单文件也删
	saveJSON, saveSafe = oldJSON, oldSafe
	b2 := restart(t, b)
	v := b2.downloadsView()
	if len(v) != 2 || v[1].Files != 300 || v[1].Saved != 300 || v[1].DoneAt == 0 {
		t.Fatalf("重启以后：%+v", v)
	}
	clearAll(t, b2)
	if left, _ := os.ReadDir(b2.dl.listDir()); len(left) != 0 {
		t.Errorf("清单文件应该一起删掉：%v", left)
	}
}

// 自动备份常常是一连串小文件：不能每个都写一次盘、扫描一遍整个文件夹，由后台隔两秒写一次，全部备份完再扫描。
func TestAutoBackupSavesInBatches(t *testing.T) {
	a, b := autoPair(t)
	for i := range 20 {
		addMedia(t, a.pj(), fmt.Sprintf("图%c.png", 'a'+i), fmt.Sprint(i))
	}
	syncFrom(b, a)
	var saves atomic.Int32
	old := saveJSON
	t.Cleanup(func() { saveJSON = old })
	saveJSON = func(p string, v any) error {
		if p == b.dl.path {
			saves.Add(1)
		}
		return old(p, v)
	}
	b.pj().autoBackup()
	until(t, b, "20 个都自动备份好", func() bool { return len(strings.Fields(backedUp(b))) == 20 })
	b.dl.bg.Wait()
	if n := saves.Load(); n > 1 {
		t.Errorf("20 个小文件不应该一个写一次盘：%d 次", n)
	}
	if e := under(b.pj(), a.me().ID); len(e) != 20 || !e[0].Local || !e[19].Local {
		t.Errorf("全部备份完应该马上扫描一次，按钮都变成对勾：%+v", e)
	}
	b.flush()
	if d := loadDownloads(b.dataDir, b.config().Projects); len(d.jobs) != 20 || !d.jobs[19].Files[0].Done {
		t.Errorf("后台保存以后都应该记下：%d 项", len(d.jobs))
	}
}

// 退出前最后两秒传完、没来得及记下来的：重启后认得出来，不重传成“(1)”。没有原始校验值的文件保留。
func TestFinishedJustBeforeCrash(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	for i := range 3 {
		setTime(t, writeShareFile(t, a, fmt.Sprintf("素材/%d.txt", i), fmt.Sprint("内容", i)), time.Now().Add(-time.Hour))
	}
	startBackup(t, b, a.me().ID, "素材")
	saved := readFile(t, b.dl.path) // 刚开始时记下的样子
	waitDownloads(t, b)
	regressionCheck(t, os.WriteFile(b.dl.path, []byte(saved), 0o644))
	// 其中一个是真的还没传
	regressionCheck(t, os.Remove(filepath.Join(b.pj().config().ShareDir, "备份", "A", "素材", "2.txt")))

	b2 := restart(t, b)
	b2.peers = b.peers
	b2.dl.resumed[b2.pj().id] = true // 后台还没看到这几个文件，就已经轮到它们了
	syncFrom(b2, a)
	s.clear()
	v := waitDownloads(t, b2)[0]
	if v.State != "done" || v.Saved != 3 || s.count("/peer/file?") != 1 {
		t.Errorf("只应该补传缺的那一个：%+v，传了 %d 次", v, s.count("/peer/file?"))
	}
	if got := tree(b2.pj()); got != "A/素材/0.txt A/素材/1.txt A/素材/2.txt" {
		t.Errorf("不应该多出副本：%s", got)
	}
	trashed := stubTrash(t)
	if res, err := b2.deleteDownload(v.ID); err != nil || res.Moved != 1 || len(*trashed) != 1 || !strings.Contains(res.Note, "2 个文件缺少原始校验值") || tree(b2.pj()) != "A/素材/0.txt A/素材/1.txt" {
		t.Errorf("缺少校验值的两个文件要保留，只移走重新传的文件：%+v %v %v", res, err, *trashed)
	}
}

// 同事不在线也一样：重启以后直接算完成，归属也补上，不用等他上线。
func TestFinishedJustBeforeCrashOwnerAway(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "分享/刚导出.mp4", "片子") // A 自己的列表里还没有，没有别的地方能认出是他的
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享/刚导出.mp4")
	saved := readFile(t, b.dl.path)
	waitDownloads(t, b)
	regressionCheck(t, os.WriteFile(b.dl.path, []byte(saved), 0o644)) // 断电，任务和归属都没来得及记下
	regressionCheck(t, os.Remove(filepath.Join(b.pj().getStore().Dir(), "backups.json")))

	b2 := restart(t, b)
	b2.scheduleDownloads()
	b2.dl.bg.Wait()
	if v := b2.downloadsView()[0]; v.State != "done" || v.Saved != 1 || v.DoneAt == 0 || v.Got != v.Size {
		t.Errorf("文件已经在了，不用等 A 上线：%+v", v)
	}
	if l := b2.pj().listing(); len(l) != 1 || l[0].Origin != a.me().ID || ownNames(b2.pj()) != "" {
		t.Errorf("仍然是 A 的文件，马上能看到：%+v", l)
	}
	if d := loadDownloads(b.dataDir, b.config().Projects); !d.jobs[0].Files[0].Done {
		t.Error("认出来以后应该记下")
	}
}

// 排队以后对方又导出过一次，传到一半断了：接着新的这一份传，不是每断一次都从头来；进度也按新的大小算。
func TestResumeAfterSourceChanged(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	setTime(t, writeShareFile(t, a, "大片.mov", "旧的一版"), time.Now().Add(-time.Hour))
	startBackup(t, b, a.me().ID, "大片.mov")
	content := strings.Repeat("0123456789", 1000)
	writeShareFile(t, a, "大片.mov", content)
	s.set(halfway(a.routes()))
	until(t, b, "传到一半", func() bool { return b.downloadsView()[0].Got == 5000 })
	if v := b.downloadsView()[0]; v.Size != 10000 {
		t.Errorf("大小应该跟着对方现在的文件：%+v", v)
	}
	var ranges []string
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/peer/file" {
			ranges = append(ranges, r.Header.Get("Range"))
		}
		return false
	})
	s.cut()
	if v := waitDownloads(t, b)[0]; v.State != "done" || len(ranges) != 1 || ranges[0] != "bytes=5000-" {
		t.Errorf("断了应该接着传：%+v %q", v, ranges)
	}
	if got := readFile(t, filepath.Join(b.pj().config().ShareDir, "备份", "A", "大片.mov")); got != content {
		t.Error("内容不对")
	}
}

func stubTrash(t *testing.T) *[]string {
	t.Helper()
	var list []string
	old := trashPath
	t.Cleanup(func() { trashPath = old })
	trashPath = func(p string) error { list = append(list, p); return os.RemoveAll(p) }
	return &list
}

// 任务列表坏了用上一份；读不出来时先不往回写、不让新建，能读了自动接上；写不进去时告诉用户，不留下记不住的任务。
func TestDownloadListFile(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "一.txt", "1")
	writeShareFile(t, a, "二.txt", "2")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "一.txt")
	waitDownloads(t, b)
	projects := b.config().Projects
	regressionCheck(t, os.WriteFile(b.dl.path, make([]byte, 100), 0o644))
	if d := loadDownloads(b.dataDir, projects); len(d.jobs) != 1 || d.broken != nil {
		t.Errorf("坏了应该用上一份：%+v", d.jobs)
	}

	old := saveJSON
	t.Cleanup(func() { saveJSON = old })
	saveJSON = func(p string, v any) error {
		if p == b.dl.path {
			return &fs.PathError{Op: "write", Path: p, Err: syscall.ENOSPC}
		}
		return old(p, v)
	}
	w := localPost(t, b, "/downloads", fmt.Sprintf(`{"peer":%q,"paths":["二.txt"]}`, a.me().ID))
	if w.Code != http.StatusBadRequest || strings.TrimSpace(w.Body.String()) != "磁盘满了，没有保存。腾出空间后再试" || len(b.downloadsView()) != 1 {
		t.Errorf("记不下来应该告诉用户、不留下任务：%d %s", w.Code, w.Body.String())
	}
	if err := b.clearDownloads([]string{b.downloadsView()[0].ID}); err == nil || !strings.Contains(err.Error(), "没能记下来") {
		t.Errorf("清除以后没存成也要说：%v", err)
	}
	saveJSON = func(p string, v any) error { // 真实的错误里带着随机的临时文件名
		return &fs.PathError{Op: "open", Path: p + store.RandomHex(4) + ".tmp", Err: syscall.ENOSPC}
	}
	var logs bytes.Buffer
	log.SetOutput(&logs)
	for range 5 {
		b.flush()
	}
	log.SetOutput(os.Stderr)
	if n := strings.Count(logs.String(), "没有保存成功"); n > 1 {
		t.Errorf("同一个原因每 2 秒写一行日志，写了 %d 行", n)
	}
	saveJSON = old
	b.flush()
	if got := readFile(t, b.dl.path); got != "[]" {
		t.Errorf("磁盘好了以后应该补上：%s", got)
	}

	if os.Getuid() == 0 {
		t.Skip("管理员不受文件权限限制")
	}
	startBackup(t, b, a.me().ID, "二.txt")
	waitDownloads(t, b)
	before := readFile(t, b.dl.path)
	regressionCheck(t, os.Chmod(b.dl.path, 0))
	b2 := restart(t, b)
	b2.peers = b.peers
	syncFrom(b2, a)
	if _, err := b2.pj().startDownloads(a.me().ID, []string{"一.txt"}); err == nil || !strings.Contains(err.Error(), "读不出来") {
		t.Errorf("读不出来时先不让新建：%v", err)
	}
	b2.flush()
	logs.Reset()
	log.SetOutput(&logs)
	for range 5 {
		b2.dl.retryLoad(b2.config().Projects)
	}
	log.SetOutput(os.Stderr)
	if logs.Len() != 0 {
		t.Errorf("每秒再读一次，不能每次都写日志：%s", logs.String())
	}
	regressionCheck(t, os.Chmod(b.dl.path, 0o644))
	if readFile(t, b.dl.path) != before {
		t.Error("读不出来的时候不能往回写")
	}
	b2.dl.retryLoad(b2.config().Projects)
	if v := b2.downloadsView(); len(v) != 1 || v[0].Name != "二.txt" {
		t.Errorf("能读了应该接上：%+v", v)
	}
}

func TestAutoSkipListFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "autobackup.json")
	s := loadAuto(path)
	regressionCheck(t, s.skipFP("f1"))
	regressionCheck(t, s.skipFP("f2"))
	regressionCheck(t, os.WriteFile(path, []byte("{"), 0o644))
	if s := loadAuto(path); !s.skipped("f1") || s.skipped("f2") {
		t.Error("坏了应该用上一份")
	}
	regressionCheck(t, loadAuto(path).skipFP("f2"))
	if os.Getuid() == 0 {
		t.Skip("管理员不受文件权限限制")
	}
	regressionCheck(t, os.Chmod(path, 0))
	s = loadAuto(path)
	if s.ready() || s.skipFP("f3") == nil {
		t.Error("读不出来时不知道哪些是用户不要的：不能自动备份，也不能往回写")
	}
	regressionCheck(t, os.Chmod(path, 0o644))
	if !s.ready() || !s.skipped("f1") || !s.skipped("f2") {
		t.Error("能读了应该接上")
	}
}

// ---- 移走（#37） ----

func TestDeleteTellsWhatHappened(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	for _, n := range []string{"一.txt", "二.txt", "三.txt", "工程.prproj"} {
		writeShareFile(t, a, "素材/"+n, n)
	}
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "素材")
	id := waitDownloads(t, b)[0].ID
	dir := filepath.Join(b.pj().config().ShareDir, "备份", "A", "素材")
	regressionCheck(t, os.Rename(filepath.Join(dir, "一.txt"), filepath.Join(dir, "一-留着.txt")))
	regressionCheck(t, os.WriteFile(filepath.Join(dir, "工程.prproj"), []byte("在本机改过"), 0o644))
	trashed := stubTrash(t)
	w := localDo(b, "POST", "/api/downloads/"+id+"/delete", "")
	var res map[string]any
	regressionCheck(t, json.Unmarshal(w.Body.Bytes(), &res))
	if w.Code != 200 || res["moved"] != 2.0 || res["missing"] != 1.0 || res["note"] != "「工程.prproj」在本机改过，已经保留" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	if got := tree(b.pj()); got != "A/素材/一-留着.txt A/素材/工程.prproj" || len(*trashed) != 2 {
		t.Errorf("改过名的、改过内容的都应该留着：%s %v", got, *trashed)
	}
	if len(b.downloadsView()) != 0 {
		t.Error("记录应该删掉")
	}

	// 换了共享文件夹以后，旧位置上的文件不动，只删记录
	startBackup(t, b, a.me().ID, "素材/三.txt")
	id = waitDownloads(t, b)[0].ID
	before, next := b.pj().config().ShareDir, t.TempDir()
	_, err := b.pj().changeFolder(next)
	regressionCheck(t, err)
	gone, err := b.deleteDownload(id)
	if err != nil || gone.Moved != 0 || !strings.Contains(gone.Note, "原来的共享文件夹") || len(b.downloadsView()) != 0 ||
		!fileExists(filepath.Join(before, "备份", "A", "素材", "三.txt")) {
		t.Errorf("旧位置上的文件应该留着、说清楚：%+v %v", gone, err)
	}

	// 硬盘没接上时，不能当成“文件不见了”把记录删掉
	startBackup(t, b, a.me().ID, "素材/二.txt")
	id = waitDownloads(t, b)[0].ID
	share := b.pj().config().ShareDir
	regressionCheck(t, os.Rename(share, share+"-挪走"))
	if _, err := b.deleteDownload(id); err == nil || len(b.downloadsView()) != 1 {
		t.Errorf("共享文件夹不在，应该先提示：%v", err)
	}
	regressionCheck(t, os.Rename(share+"-挪走", share))
}

// 移不走时说清楚是哪个，记录还在，处理好以后能再试；系统给的英文不显示出来。
func TestTrashFails(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "一.txt", "1")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "一.txt")
	id := waitDownloads(t, b)[0].ID
	old := trashPath
	t.Cleanup(func() { trashPath = old })
	trashPath = func(string) error { return errors.New("The operation couldn’t be completed.") }
	if _, err := b.deleteDownload(id); err == nil || !strings.HasPrefix(err.Error(), "「一.txt」没能移到") || strings.Contains(err.Error(), "The") {
		t.Errorf("%v", err)
	}
	if v := b.downloadsView(); len(v) != 1 || v[0].State != "done" {
		t.Errorf("没移走的记录应该还在：%+v", v)
	}
	trashPath = os.Remove
	if res, err := b.deleteDownload(id); err != nil || res.Moved != 1 {
		t.Errorf("%+v %v", res, err)
	}
}

// 核对大文件期间：列表里显示正在核对，再点一次提示稍等，状态接口照样很快。
func TestDeleteWhileChecking(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "一.txt", "1")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "一.txt")
	id := waitDownloads(t, b)[0].ID
	reached, proceed := make(chan struct{}), make(chan struct{})
	old := trashPath
	t.Cleanup(func() { trashPath = old })
	trashPath = func(string) error { close(reached); <-proceed; return nil }
	done := make(chan error, 1)
	go func() { _, err := b.deleteDownload(id); done <- err }()
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("还没核对就结束了：%v", err)
	}
	if v := b.downloadsView(); v[0].State != "removing" {
		t.Errorf("应该显示正在核对：%+v", v[0])
	}
	if _, err := b.deleteDownload(id); err != errRemoving {
		t.Errorf("再点一次：%v", err)
	}
	if err := b.retryDownload(id); err != errRemoving {
		t.Errorf("这时重试：%v", err)
	}
	close(proceed)
	regressionCheck(t, <-done)
}

// ---- 状态和提示（#39、#56） ----

func TestCheckingState(t *testing.T) {
	quick(t)
	checkingFrom = 0
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	writeShareFile(t, a, "大片.mov", strings.Repeat("x", 5000))
	proceed := make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	t.Cleanup(release) // 中途失败时也放行，不然收尾会一直等着
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/peer/check/") {
			<-proceed
		}
		return false
	})
	startBackup(t, b, a.me().ID, "大片.mov")
	until(t, b, "进入核对", func() bool { return b.downloadsView()[0].State == "checking" })
	if v := b.downloadsView()[0]; v.Got != v.Size || v.Speed != 0 || v.Err != "" {
		t.Errorf("%+v", v)
	}
	release()
	waitDownloads(t, b)
}

func TestRetryMessages(t *testing.T) {
	quick(t)
	retryBase = 300 * time.Millisecond
	a, b := newTestApp(t, "小王"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	writeShareFile(t, a, "一.txt", "1")
	startBackup(t, b, a.me().ID, "一.txt")
	id := b.downloadsView()[0].ID
	s.set(func(w http.ResponseWriter, r *http.Request) bool { panic(http.ErrAbortHandler) }) // 连上就断
	until(t, b, "失败一次", func() bool { return b.downloadsView()[0].State == "retrying" })
	v := b.downloadsView()[0]
	if !strings.Contains(v.Err, "稍后自动重试（第 1 次，共 10 次）") || strings.ContainsAny(v.Err, "/:%") || v.Wait != "" {
		t.Errorf("重试的原因应该是中文、不带网址：%q", v.Err)
	}
	offline(b, a)
	if v := b.downloadsView()[0]; v.State != "waiting" || v.Wait != "在等 小王 上线" || v.Err != "" {
		t.Errorf("对方离线以后不再挂着重试的红字：%+v", v)
	}
	regressionCheck(t, b.cancelDownload(id))
	if v := b.downloadsView()[0]; v.State != "canceled" || v.Err != "" || v.Wait != "" {
		t.Errorf("取消以后也不挂着：%+v", v)
	}
}

// 备份很多小文件时对方退出了：整个任务一起等，不能一个文件接一个文件地去连，几秒里连几万次、写几万行日志。
func TestUnreachablePeerIsNotHammered(t *testing.T) {
	quick(t)
	retryBase = 50 * time.Millisecond
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	for i := range 200 {
		writeShareFile(t, a, fmt.Sprintf("帧/f%03d.txt", i), fmt.Sprint(i))
	}
	startBackup(t, b, a.me().ID, "帧")
	for _, c := range []struct {
		what string
		hook func(w http.ResponseWriter, r *http.Request) bool
	}{
		{"连不上", func(w http.ResponseWriter, r *http.Request) bool { panic(http.ErrAbortHandler) }},
		{"他的共享文件夹打不开", func(w http.ResponseWriter, r *http.Request) bool {
			http.Error(w, "对方的共享文件夹暂时打不开", http.StatusServiceUnavailable)
			return true
		}},
	} {
		s.set(c.hook)
		s.clear()
		until(t, b, c.what, func() bool { return strings.Contains(b.downloadsView()[0].Err, "（第 3 次，共 10 次）") })
		if n := s.count("/"); n > 20 {
			t.Errorf("%s：试了 3 次，却发了 %d 个请求", c.what, n)
		}
		s.set(nil)
		until(t, b, "又接着传", func() bool { v := b.downloadsView()[0]; return v.Done > 0 && v.State != "retrying" })
	}
	if v := waitDownloads(t, b)[0]; v.State != "done" || v.Done != 200 {
		t.Errorf("恢复以后应该全部传完：%+v", v)
	}
}

// 他断开以后又上线了：马上接着传，不用等完上次失败以后的那段时间，也不再挂着旧的红字。
func TestBackOnlineContinuesAtOnce(t *testing.T) {
	quick(t)
	retryBase = time.Hour
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	writeShareFile(t, a, "一.txt", "1")
	startBackup(t, b, a.me().ID, "一.txt")
	s.set(func(w http.ResponseWriter, r *http.Request) bool { panic(http.ErrAbortHandler) })
	until(t, b, "失败一次", func() bool { return b.downloadsView()[0].State == "retrying" })
	s.set(nil)
	offline(b, a)
	b.scheduleDownloads()
	syncFrom(b, a)
	if v := b.downloadsView()[0]; v.State != "queued" || v.Err != "" {
		t.Errorf("又上线了，以前没成功的不算了：%+v", v)
	}
	if v := waitDownloads(t, b)[0]; v.State != "done" {
		t.Errorf("%+v", v)
	}
}

// 界面上不能出现网址、对方的地址和英文。
func TestWhyFailed(t *testing.T) {
	const broken = "传到一半断开了"
	for _, c := range []struct {
		err  error
		want string
	}{
		{errSource{fmt.Errorf("%s 握手返回 %d", "192.168.1.5:28380", 503)}, errPeerGone.Error()},
		{errSource{&url.Error{Op: "Get", URL: "http://192.168.1.5:28380/peer/file", Err: io.EOF}}, errPeerGone.Error()},
		{errSource{&url.Error{Op: "Get", URL: "http://192.168.1.5:28380/peer/file", Err: syscall.EPERM}}, errPeerGone.Error()}, // 被防火墙拦了，不是文件夹没有权限
		{errSource{errStalled}, "30 秒没有收到数据"},
		{fmt.Errorf("read: %w", io.ErrUnexpectedEOF), broken},
		{&net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, broken},
		{errStalled, "30 秒没有收到数据"},
		{errLocal{errors.New("文件正被别的程序占用，关掉那个程序后再试")}, "文件正被别的程序占用，关掉那个程序后再试"},
	} {
		if got := whyFailed(c.err); got != c.want {
			t.Errorf("%v：%s，应该是 %s", c.err, got, c.want)
		}
	}
	_, err := http.Get("http://127.0.0.1:1/peer/file?path=%E5%88%86")
	if got := whyFailed(err); got != errPeerGone.Error() {
		t.Errorf("%v：%s", err, got)
	}
}

// 每种原因分别说清楚：连不上、内容对不上、对方返回的说明。
func TestGiveUpAfterTenTries(t *testing.T) {
	for want, hook := range map[string]func(w http.ResponseWriter, r *http.Request) bool{
		"试了 10 次都没成功：收到的内容和原文件对不上，要从头再传一次": func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasPrefix(r.URL.Path, "/peer/check/") {
				fmt.Fprint(w, strings.Repeat("0", 64))
				return true
			}
			return false
		},
		"试了 10 次都没成功：对方的共享文件夹暂时打不开": func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/peer/file" {
				http.Error(w, "对方的共享文件夹暂时打不开", http.StatusServiceUnavailable)
				return true
			}
			return false
		},
	} {
		t.Run(want, func(t *testing.T) {
			quick(t)
			retryBase = time.Microsecond
			a, b := newTestApp(t, "A"), newTestApp(t, "B")
			s := spyOn(t, a, b)
			writeShareFile(t, a, "一.txt", "1")
			s.set(hook)
			startBackup(t, b, a.me().ID, "一.txt")
			v := waitDownloads(t, b)[0]
			if v.State != "failed" || v.Err != want || v.FailedN != 1 || v.DoneAt == 0 || v.Got != 0 {
				t.Errorf("%+v", v)
			}
		})
	}
}

// 最后结束的那个失败了，也要记完成时间；失败的不算成已传完；重试成功以后换成新的完成时间。
func TestPartialFailure(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	writeShareFile(t, a, "素材/a.txt", "aaaa")
	last := writeShareFile(t, a, "素材/z.txt", "zzzz")
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Query().Get("path"), "z.txt") {
			time.Sleep(100 * time.Millisecond) // 失败的那个最后才结束
		}
		return false
	})
	startBackup(t, b, a.me().ID, "素材")
	regressionCheck(t, os.Remove(last))
	v := waitDownloads(t, b)[0]
	if v.State != "partial" || v.DoneAt == 0 || v.FailedN != 1 || v.Got != 4 || v.Size != 8 || v.Err != "" {
		t.Errorf("%+v", v)
	}
	if len(v.Failed) != 1 || v.Failed[0] != "素材/z.txt：对方已经没有这个文件了" {
		t.Errorf("要说清楚是哪个、为什么：%v", v.Failed)
	}
	writeShareFile(t, a, "素材/z.txt", "zzzz")
	regressionCheck(t, b.retryDownload(v.ID))
	if x := b.downloadsView()[0]; x.DoneAt != 0 {
		t.Errorf("重试时应该清掉完成时间：%+v", x)
	}
	if x := waitDownloads(t, b)[0]; x.State != "done" || x.DoneAt < v.DoneAt || x.FailedN != 0 {
		t.Errorf("%+v", x)
	}
}

// 整个任务停下时，收完了但没核对成的那个，不能显示成已经传完。
func TestStoppedJobIsNotFull(t *testing.T) {
	files := []*dlFile{{Size: 10, got: 10}, {Size: 10, got: 4}, {Size: 10, Done: true}}
	if got := (&dlJob{Err: "对方已经不在这个项目里了", Files: files}).tallyLocked(); got.got != 14 || got.failed != 2 || got.done != 1 {
		t.Errorf("进度应该是 14，没成功 2 个、备份好 1 个：%+v", got)
	}
	if got := (&dlJob{Files: files}).tallyLocked().got; got != 24 {
		t.Errorf("还在进行的照实显示：%d，应该是 24", got)
	}
}

// 本机存不下：整个任务停下，说清原因，不显示英文；只是某一个文件的问题时，别的照样备份。
func TestLocalWriteErrors(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "素材/一.txt", "1")
	writeShareFile(t, a, "素材/二.txt", "2")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "素材")
	d := b.dl
	d.mu.Lock()
	j := d.jobs[0]
	d.mu.Unlock()
	dir := filepath.Join(b.pj().config().ShareDir, "备份", "A", "素材")
	for _, c := range []struct {
		err  error
		stop bool
	}{
		{&fs.PathError{Op: "write", Path: "/x", Err: syscall.ENOSPC}, true},
		{&fs.PathError{Op: "open", Path: "/x", Err: syscall.EROFS}, true},
		{&fs.PathError{Op: "open", Path: "/x", Err: syscall.EACCES}, true},
		{&fs.PathError{Op: "rename", Path: "/x", Err: syscall.ENAMETOOLONG}, false},
	} {
		if stopsAll(c.err) != c.stop {
			t.Errorf("%v 要不要停下整个任务：%v", c.err, !c.stop)
		}
	}
	if got := localError(dir, &fs.PathError{Op: "write", Path: "/x", Err: syscall.ENOSPC}).Error(); got != "没法把文件存到 "+dir+"：磁盘满了，没有保存。腾出空间后再试" {
		t.Error(got)
	}
	if os.Getuid() == 0 {
		t.Skip("管理员不受文件权限限制")
	}
	regressionCheck(t, b.pj().makeBackupDir(dir))
	regressionCheck(t, os.Chmod(dir, 0o500))
	defer os.Chmod(dir, 0o755)
	v := waitDownloads(t, b)[0]
	if v.State != "failed" || v.Err == "" || v.DoneAt == 0 || strings.Contains(v.Err, "denied") {
		t.Errorf("%+v", v)
	}
	regressionCheck(t, os.Chmod(dir, 0o755))
	regressionCheck(t, b.retryDownload(j.ID))
	if v := waitDownloads(t, b)[0]; v.State != "done" || v.Err != "" {
		t.Errorf("放开权限以后重试：%+v", v)
	}
}

// 自动备份因为本机存不下失败了，不能一个接一个地试下去；用户处理好、点了重试再接着。
func TestAutoBackupStopsOnLocalError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("管理员不受文件权限限制")
	}
	a, b := autoPair(t)
	for _, n := range []string{"a.png", "b.png", "c.png"} {
		addMedia(t, a.pj(), n, n)
	}
	syncFrom(b, a)
	dir := filepath.Join(b.pj().config().ShareDir, "备份", "A")
	regressionCheck(t, b.pj().makeBackupDir(dir))
	regressionCheck(t, os.Chmod(dir, 0o500))
	defer os.Chmod(dir, 0o755)
	for range 5 {
		b.pj().autoBackup()
		waitDownloads(t, b)
	}
	v := b.downloadsView()
	if len(v) != 1 || v[0].State != "failed" || !v[0].Auto {
		t.Fatalf("失败一个就该停下：%+v", v)
	}
	regressionCheck(t, os.Chmod(dir, 0o755))
	regressionCheck(t, b.retryDownload(v[0].ID))
	if got := runAuto(t, a, b); got != "a.png b.png c.png" {
		t.Errorf("处理好以后应该接着备份：%s", got)
	}
}

// 因为连不上对方停下的，和本机存得下存不下没关系：别的文件照常自动备份。
func TestAutoBackupGoesOnAfterUnreachable(t *testing.T) {
	quick(t)
	retryBase = time.Microsecond
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	localPost(t, b, "/autobackup", `{"on":true}`)
	addMedia(t, a.pj(), "a.png", "a")
	addMedia(t, a.pj(), "b.png", "b")
	syncFrom(b, a)
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		http.Error(w, "对方的共享文件夹暂时打不开", http.StatusServiceUnavailable)
		return true
	})
	b.pj().autoBackup()
	if v := waitDownloads(t, b); len(v) != 1 || v[0].State != "failed" || v[0].Err != "试了 10 次都没成功：对方的共享文件夹暂时打不开" {
		t.Fatalf("%+v", v)
	}
	s.set(nil)
	if !b.pj().autoBackup() {
		t.Fatal("另一个文件应该接着自动备份")
	}
	if v := waitDownloads(t, b)[0]; v.State != "done" || len(strings.Fields(backedUp(b))) != 1 {
		t.Errorf("%+v %s", v, backedUp(b))
	}
}

// 没有任务认领的断点（任务记录坏过、删记录时硬盘没接上）过一天清掉，有任务的、刚动过的、用户自己的都不动。
func TestSweepParts(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	writeShareFile(t, a, "大片.mov", strings.Repeat("0123456789", 1000))
	s.set(halfway(a.routes()))
	startBackup(t, b, a.me().ID, "大片.mov")
	until(t, b, "传到一半", func() bool { return b.downloadsView()[0].Got == 5000 })
	regressionCheck(t, b.cancelDownload(b.downloadsView()[0].ID))
	b.dl.bg.Wait()
	mine := parts(b.pj())[0]
	dir, old := filepath.Dir(mine), time.Now().Add(-48*time.Hour)
	setTime(t, mine, old)
	put := func(name string, at time.Time) string {
		p := filepath.Join(dir, name)
		regressionCheck(t, os.WriteFile(p, []byte("x"), 0o644))
		setTime(t, p, at)
		return p
	}
	orphan := put(".lan-"+strings.Repeat("ab", 12)+partExt, old)
	fresh := put(".lan-"+strings.Repeat("cd", 12)+partExt, time.Now())
	user := put("我的文件"+partExt, old)
	b.pj().sweepParts()
	if fileExists(orphan) || !fileExists(mine) || !fileExists(fresh) || !fileExists(user) {
		t.Errorf("没主的删了=%v，任务的还在=%v，刚动过的还在=%v，用户的还在=%v", !fileExists(orphan), fileExists(mine), fileExists(fresh), fileExists(user))
	}
}

// 对方有读不了的子文件夹：不能显示“已备份”，要写明是哪个；他放开以后点重试能补上。
func TestUnreadableSubfolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("管理员不受文件权限限制")
	}
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "素材/a.txt", "a")
	locked := filepath.Dir(writeShareFile(t, a, "素材/录音/b.wav", "b"))
	writeShareFile(t, a, "素材/录音/c.wav", "c")
	regressionCheck(t, os.Chmod(locked, 0))
	defer os.Chmod(locked, 0o755)
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "素材")
	v := waitDownloads(t, b)[0]
	if v.State != "partial" || v.FailedN != 1 || len(v.Failed) != 1 || v.Failed[0] != "对方的「录音」文件夹读不了，没有备份" {
		t.Fatalf("漏了一个文件夹，不能算备份好了：%+v", v)
	}
	if err := b.retryDownload(v.ID); err == nil || err.Error() != "对方的「录音」文件夹还是读不了，请他检查一下这个文件夹的权限" {
		t.Errorf("还是读不了时要说清楚：%v", err)
	}
	if x := b.downloadsView()[0]; x.State != "partial" {
		t.Errorf("状态不应该变：%+v", x)
	}
	regressionCheck(t, os.Chmod(locked, 0o755))
	regressionCheck(t, b.retryDownload(v.ID))
	v = waitDownloads(t, b)[0]
	if v.State != "done" || v.Files != 3 || tree(b.pj()) != "A/素材/a.txt A/素材/录音/b.wav A/素材/录音/c.wav" {
		t.Errorf("放开以后重试应该补齐：%+v %s", v, tree(b.pj()))
	}

	// 选中的整个文件夹都读不了
	regressionCheck(t, os.Chmod(locked, 0))
	startBackup(t, b, a.me().ID, "素材/录音")
	if v := b.downloadsView()[0]; v.State != "failed" || v.DoneAt == 0 || len(v.Failed) != 1 {
		t.Errorf("%+v", v)
	}
}

// ---- 安全和共享文件夹（#15、#4） ----

// 核对内容时对方回一个跳转，指向这台电脑自己的接口：不能照着走。
func TestChecksumDoesNotFollowRedirect(t *testing.T) {
	quick(t)
	retryBase = time.Microsecond
	a, b := newTestApp(t, "坏人"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	var hits atomic.Int32
	victim := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer victim.Close()
	writeShareFile(t, a, "一.txt", "1")
	startBackup(t, b, a.me().ID, "一.txt")
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/peer/check/") || r.URL.Query().Get("deep") == "1" {
			http.Redirect(w, r, victim.URL+"/api/projects/x/remove", http.StatusTemporaryRedirect)
			return true
		}
		return false
	})
	if v := waitDownloads(t, b)[0]; v.State != "failed" || v.Saved != 0 {
		t.Errorf("%+v", v)
	}
	if _, err := b.pj().startDownloads(a.me().ID, []string{"一.txt"}); err == nil {
		t.Error("清单跳到别处时应该报错")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("跟着跳转走了 %d 次", n)
	}
}

// 共享文件夹被改名、移走以后，点备份、续传都不能在原位置重新建出一个空的；放回来自动接着传。
func TestVanishedShareIsNotRecreated(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "素材/一.txt", "1")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "素材")
	share := b.pj().config().ShareDir
	regressionCheck(t, os.Rename(share, share+"-改名"))
	defer os.RemoveAll(share + "-改名")
	until(t, b, "发现共享文件夹不见了", func() bool {
		v := b.downloadsView()[0]
		return v.State == "waiting" && strings.Contains(v.Wait, "共享文件夹不见了")
	})
	if _, err := b.pj().startDownloads(a.me().ID, []string{"素材"}); err != errNoShare {
		t.Errorf("点备份应该说共享文件夹不见了：%v", err)
	}
	if w := localPost(t, b, "/open-backup", ""); w.Code == http.StatusOK {
		t.Error("打开“备份”文件夹也不能把它建出来")
	}
	if fileExists(share) {
		t.Fatal("在原位置重新建出了共享文件夹")
	}
	// 原位置有个别的同名空文件夹，也不往里写
	regressionCheck(t, os.Mkdir(share, 0o755))
	for range 5 {
		b.scheduleDownloads()
		b.dl.bg.Wait()
	}
	if left, _ := os.ReadDir(share); len(left) != 0 {
		t.Errorf("往一个不相干的文件夹里写了东西：%v", left)
	}
	regressionCheck(t, os.Remove(share))
	regressionCheck(t, os.Rename(share+"-改名", share))
	if v := waitDownloads(t, b)[0]; v.State != "done" || tree(b.pj()) != "A/素材/一.txt" {
		t.Errorf("放回来以后应该自动接着备份：%+v", v)
	}
}

// Windows 的来源标记会把修改时间改成现在，所以先写标记、再改时间；文件改成正式名字时已经是完整的样子。
func TestMarkBeforeTime(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.Local)
	setTime(t, writeShareFile(t, a, "一.txt", "1"), at)
	old := markDownloaded
	t.Cleanup(func() { markDownloaded = old })
	var marked string
	markDownloaded = func(p string) error {
		marked = p
		now := time.Now()
		return os.Chtimes(p, now, now)
	}
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "一.txt")
	waitDownloads(t, b)
	st, err := os.Stat(filepath.Join(b.pj().config().ShareDir, "备份", "A", "一.txt"))
	if err != nil || !st.ModTime().Equal(at) {
		t.Errorf("修改时间应该和对方一致：%v %v", st.ModTime(), err)
	}
	if !strings.HasSuffix(marked, partExt) {
		t.Errorf("标记应该在改名之前写好：%s", marked)
	}
}

// 从原主人那里传到一半他下线了，换成存着备份的同事接着传，不从头来。
func TestSwitchSourceKeepsProgress(t *testing.T) {
	quick(t)
	a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
	content := bytes.Repeat([]byte("0123456789"), 1000)
	addMedia(t, a.pj(), "片子.mp4", string(content))
	serve(t, a, b)
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "分享/片子.mp4")
	waitDownloads(t, b)
	// B 的磁盘存不下毫秒，修改时间差了一点
	setTime(t, filepath.Join(b.pj().config().ShareDir, "备份", "A", "片子.mp4"), time.Now().Add(-59*time.Minute).Truncate(2*time.Second))
	b.pj().rescan()

	s := spyOn(t, a, c)
	fromB := spyOn(t, b, c)
	s.set(halfway(a.routes()))
	regressionCheck(t, c.pj().startVideoBackup(a.me().ID, under(c.pj(), a.me().ID)[0].FP, false))
	until(t, c, "传到一半", func() bool { return c.downloadsView()[0].Got == 5000 })
	offline(c, a)
	var mu sync.Mutex
	var sent []string
	hb := b.routes()
	fromB.set(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/peer/video/") {
			return false
		}
		rec := httptest.NewRecorder()
		hb.ServeHTTP(rec, r)
		mu.Lock()
		sent = append(sent, fmt.Sprintf("%d %d 字节", rec.Code, rec.Body.Len()))
		mu.Unlock()
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
		return true
	})
	s.cut()
	if v := waitDownloads(t, c)[0]; v.State != "done" {
		t.Fatalf("%+v", v)
	}
	if len(sent) != 1 || sent[0] != "206 5000 字节" {
		t.Errorf("换人以后应该只传剩下的一半：%q", sent)
	}
	if got := readFile(t, filepath.Join(c.pj().config().ShareDir, "备份", "A", "片子.mp4")); got != string(content) {
		t.Error("内容不对")
	}
}
