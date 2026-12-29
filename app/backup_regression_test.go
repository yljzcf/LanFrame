package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRegressionRetryAfterFolderChange(t *testing.T) {
	a, b, old := downloadPair(t, nil)
	path := "分享/说明.txt"
	writeShareFile(t, a, path, "正文")
	startBackup(t, b, a.me().ID, path)
	id := b.downloadsView()[0].ID
	regressionCheck(t, b.cancelDownload(id))
	next := t.TempDir()
	_, err := b.pj().changeFolder(next)
	regressionCheck(t, err)
	if err := b.retryDownload(id); err == nil || !strings.Contains(err.Error(), "已更换") {
		t.Fatalf("换目录后重试应提示从来源发起，实际 %v", err)
	}
	if fileExists(filepath.Join(old, "说明.txt")) || fileExists(filepath.Join(next, "备份", "A", "说明.txt")) {
		t.Fatal("重试不应直接写入任一文件夹")
	}
}

func TestRegressionConcurrentFolderChange(t *testing.T) {
	started, proceed := make(chan struct{}), make(chan struct{})
	a, b, old := downloadPair(t, func(a *App) http.Handler {
		h := a.routes()
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/peer/files" && r.URL.Query().Get("deep") == "1" {
				close(started)
				select {
				case <-proceed:
				case <-time.After(5 * time.Second):
				}
			}
			h.ServeHTTP(w, r)
		})
	})
	writeShareFile(t, a, "分享/字幕.txt", "正文")
	result := make(chan error, 1)
	go func() {
		_, err := b.pj().startDownloads(a.me().ID, []string{"分享/字幕.txt"})
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("未进入准备阶段")
	}
	next := t.TempDir()
	_, err := b.pj().changeFolder(next)
	close(proceed)
	startErr := <-result
	if err == nil || startErr != nil {
		t.Fatalf("准备时应阻止更换，备份请求本身继续：%v / %v", err, startErr)
	}
	jobs := waitDownloads(t, b)
	if len(jobs) != 1 || jobs[0].State != "done" || !fileExists(filepath.Join(old, "字幕.txt")) {
		t.Errorf("备份未在原项目中完成：%+v", jobs)
	}
}

func TestRegressionOverlappingSelection(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	writeShareFile(t, a, "分享/素材/旁白.txt", "正文")
	startBackup(t, b, a.me().ID, "分享/素材", "分享/素材/旁白.txt")
	jobs := waitDownloads(t, b)
	entries, err := os.ReadDir(filepath.Join(dest, "素材"))
	regressionCheck(t, err)
	if len(entries) != 1 || len(jobs) != 1 {
		t.Errorf("勾选父目录和子文件生成 %d 个任务、%d 个副本", len(jobs), len(entries))
	}
}

func TestRegressionCancelHistory(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	const path = "分享/台词.txt"
	writeShareFile(t, a, path, "第一版")
	startBackup(t, b, a.me().ID, path)
	old := b.downloadsView()[0]
	regressionCheck(t, b.cancelDownload(old.ID))
	startBackup(t, b, a.me().ID, path)
	fresh := b.downloadsView()[0]
	if fresh.Location != old.Location {
		t.Fatal("应复用目标文件名")
	}
	// 模拟新任务刚写入的断点。旧任务此前已取消，删除旧记录不应改变新断点。
	regressionCheck(t, os.MkdirAll(dest, 0755))
	partial := b.dl.find(fresh.ID).Files[0].partPath()
	if partial == b.dl.find(old.ID).Files[0].partPath() {
		t.Fatal("断点路径没有隔离")
	}
	regressionCheck(t, os.WriteFile(partial, []byte("第一"), 0644))
	prev := trashPath
	t.Cleanup(func() { trashPath = prev })
	trashPath = func(string) error { t.Fatal("不应触发系统废纸篓操作"); return nil }
	_, err := b.deleteDownload(old.ID)
	regressionCheck(t, err)
	if !fileExists(partial) || len(b.downloadsView()) != 1 {
		t.Error("旧记录显示只删除记录，清理时移除了同路径新任务的临时文件")
	}
}

func TestRegressionFailedFolderPrepared(t *testing.T) {
	a := newTestApp(t, "甲")
	p := a.pj()
	old := p.config().ShareDir
	dest := t.TempDir()
	for _, n := range []string{"备份", "剪辑工程.prproj"} {
		regressionCheck(t, os.WriteFile(filepath.Join(dest, n), []byte("示例"), 0644))
	}
	_, err := p.changeFolder(dest)
	if err == nil {
		t.Fatal("预期同名普通文件导致新目录无法初始化")
	}
	if fileExists(filepath.Join(dest, "分享", "剪辑工程.prproj")) && !fileExists(filepath.Join(dest, "剪辑工程.prproj")) {
		t.Errorf("切换报错，原配置正确=%v，但目标目录内的工程已被移入分享", p.config().ShareDir == old)
	}
}

func TestRegressionReDownloadNewName(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	const path = "分享/说明.txt"
	file := writeShareFile(t, a, path, "AAAA")
	first := time.Now().Add(-time.Hour).Truncate(time.Second)
	setTime(t, file, first)
	for i := 0; i < 3; i++ {
		if i == 1 {
			regressionCheck(t, os.WriteFile(file, []byte("BBBB"), 0644))
			setTime(t, file, first.Add(5*time.Millisecond))
		}
		startBackup(t, b, a.me().ID, path)
		if job := waitDownloads(t, b)[0]; job.State != "done" {
			t.Fatalf("任务出错 %s", job.State)
		}
	}
	entries, err := os.ReadDir(dest)
	regressionCheck(t, err)
	copies := 0
	for _, f := range entries {
		if !f.IsDir() && readFile(t, filepath.Join(dest, f.Name())) == "BBBB" {
			copies++
		}
	}
	if copies != 1 {
		t.Errorf("同名改版后相同新版重复备份得到 %d 份 BBBB，本地共 %d 份", copies, len(entries))
	}
}

func TestRegressionExistingFolderWithSameProject(t *testing.T) {
	a := newTestApp(t, "甲")
	root := t.TempDir()
	dir := filepath.Join(root, a.pj().config().Name)
	regressionCheck(t, os.MkdirAll(dir, 0755))
	p := a.pj()
	_, err := p.changeFolder(dir)
	regressionCheck(t, err)
	pc := p.config()
	regressionCheck(t, a.removeProject(pc.ID))
	regressionCheck(t, os.WriteFile(filepath.Join(dir, "补充.txt"), []byte("退出期间增加"), 0644))
	_, _, err = a.addProject(context.Background(), newProject{Code: pc.Code, Name: pc.Name, NewFolder: true, Dir: root})
	if err == nil || a.project(pc.ID) != nil || !fileExists(filepath.Join(dir, "补充.txt")) {
		t.Fatal("未确认就使用了旧项目目录")
	}
	w := localDo(a, "POST", "/api/projects", fmt.Sprintf(`{"code":%q,"name":%q,"newFolder":true,"dir":%q}`, pc.Code, pc.Name, root))
	if w.Code != http.StatusPreconditionFailed || strings.TrimSpace(w.Body.String()) != realPath(dir) {
		t.Fatalf("应要求核对原目录 %d %s", w.Code, w.Body.String())
	}
	p, _, err = a.addProject(context.Background(), newProject{Code: pc.Code, Name: pc.Name, Dir: dir})
	regressionCheck(t, err)
	if p.config().ShareDir != dir || !strings.Contains(peerGet(a, "/peer/files?path=分享", nil).Body.String(), "补充.txt") {
		t.Fatal("明确使用旧目录后未恢复")
	}
}

func TestFoldedStateKeepsCurrentAndBackup(t *testing.T) {
	a, b := newTestApp(t, "分享者"), newTestApp(t, "查看者")
	addMedia(t, a.pj(), "展示.png", "first")
	addMedia(t, a.pj(), "略过.png", "second")
	addMedia(t, b.pj(), "自己.png", "own")
	serve(t, a, b)
	syncFrom(b, a)
	peer := a.me().ID
	fp := a.pj().videos.List()[0].FP
	type listing struct {
		Folded map[string]int
		Mine   []json.RawMessage
		Peers  []Peer
	}
	get := func(args string) listing {
		t.Helper()
		w := localDo(b, "GET", "/api/state?p="+b.pj().id+args, "")
		var result struct{ Project listing }
		regressionCheck(t, json.Unmarshal(w.Body.Bytes(), &result))
		if len(result.Project.Peers) != 1 {
			t.Fatalf("成员摘要丢失 %s", w.Body.String())
		}
		return result.Project
	}
	args := "&brief=1&fold=" + peer + "," + b.me().ID
	if x := get(args); x.Peers[0].Videos == nil {
		t.Error("收起的成员也要给空列表：null 表示还没取到，网页会一直写“正在读取”")
	}
	if x := get(args); len(x.Mine) != 0 || len(x.Peers[0].Videos) != 0 || x.Folded[peer] != 2 || x.Folded[b.me().ID] != 1 {
		t.Fatalf("折叠不应返回完整列表 %+v", x)
	}
	regressionCheck(t, b.pj().startVideoBackup(peer, fp, false))
	if waitDownloads(t, b)[0].State != "done" {
		t.Fatal("折叠不能阻止备份")
	}
	b.pj().rescan()
	if x := get(args + "&keep=" + fp); len(x.Peers[0].Videos) != 1 || x.Peers[0].Videos[0].FP != fp || !x.Peers[0].Videos[0].Local || x.Folded[peer] != 2 {
		t.Fatalf("未保留选中项或重复计数 %+v", x)
	}
	addMedia(t, a.pj(), "新增.png", "later")
	syncFrom(b, a)
	if x := get(""); len(x.Peers[0].Videos) != 3 || len(x.Mine) != 1 {
		t.Fatal("展开后需要返回最新完整清单")
	}
}

func TestBackupSelectionAndVersions(t *testing.T) {
	paths, err := selectedPaths([]string{"素材/子/1", "素材2/file", "素材", "素材/", "素材/子"})
	regressionCheck(t, err)
	if strings.Join(paths, ",") != "素材2/file,素材" {
		t.Fatalf("清单去重后不对 %v", paths)
	}
	a, b, dest := downloadPair(t, nil)
	name := "分享/项目.txt"
	src := writeShareFile(t, a, name, "旧版")
	startBackup(t, b, a.me().ID, name)
	old := waitDownloads(t, b)[0]
	regressionCheck(t, os.WriteFile(src, []byte("新版"), 0644))
	startBackup(t, b, a.me().ID, name)
	latest := waitDownloads(t, b)[0]
	regressionCheck(t, b.clearDownloads([]string{old.ID}))
	if list := b.downloadsView(); len(list) != 1 || list[0].ID != latest.ID {
		t.Fatal("不应清掉未确认的记录")
	}
	clearAll(t, b)
	startBackup(t, b, a.me().ID, name)
	v := waitDownloads(t, b)[0]
	if v.Saved != 0 || v.Name != "项目 (1).txt" || readFile(t, filepath.Join(dest, v.Name)) != "新版" {
		t.Fatalf("改名后的副本应可安全复用 %+v", v)
	}
}

func TestClearOnlyConfirmedJobs(t *testing.T) {
	a, b, _ := downloadPair(t, nil)
	for _, name := range []string{"甲.txt", "乙.txt"} {
		writeShareFile(t, a, name, name)
		startBackup(t, b, a.me().ID, name)
	}
	first := b.dl.jobs[0].ID
	if len(waitDownloads(t, b)) != 2 {
		t.Fatal("任务数量错误")
	}
	w := localDo(b, "POST", "/api/downloads/clear", "{}")
	if w.Code != http.StatusBadRequest || len(b.downloadsView()) != 2 {
		t.Fatal("缺少确认的范围不能清记录")
	}
	w = localDo(b, "POST", "/api/downloads/clear", fmt.Sprintf(`{"ids":[%q]}`, first))
	if v := b.downloadsView(); w.Code != 200 || len(v) != 1 || v[0].ID == first {
		t.Fatalf("只能清除确认范围内的记录 %s", w.Body.String())
	}
}
