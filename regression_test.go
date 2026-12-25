package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func regressionCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func regressionSetTime(t *testing.T, path string, stamp time.Time) {
	t.Helper()
	regressionCheck(t, os.Chtimes(path, stamp, stamp))
}

func TestRegressionResumeSameSecond(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	const name = "镜头.txt"
	source := writeShareFile(t, a, "分享/"+name, "AAAABBBB")
	stamp := time.Now().Add(-time.Hour).Truncate(time.Second)
	regressionSetTime(t, source, stamp)
	regressionCheck(t, b.pj().startDownloads(a.me().ID, []string{"分享/" + name}))
	regressionCheck(t, os.MkdirAll(dest, 0755))
	// 用旧版本前四字节模拟中断，在调度下载前等长替换源文件。
	target := filepath.Join(dest, name)
	regressionCheck(t, os.WriteFile(target+partExt, []byte("AAAA"), 0644))
	regressionCheck(t, os.WriteFile(source, []byte("CCCCDDDD"), 0644))
	regressionSetTime(t, source, stamp.Add(500*time.Millisecond))
	jobs := waitDownloads(t, b)
	if len(jobs) != 1 {
		t.Fatalf("下载任务数 %d", len(jobs))
	}
	if jobs[0].State != "done" || readFile(t, filepath.Join(dest, jobs[0].Name)) != "CCCCDDDD" {
		t.Fatalf("未保存正确的新版本 %+v", jobs[0])
	}
}

func TestRegressionSameSizeNewVersion(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	const path = "分享/对白.txt"
	source := writeShareFile(t, a, path, "AAAA")
	stamp := time.Now().Add(-time.Hour).Truncate(time.Second)
	regressionSetTime(t, source, stamp)
	regressionCheck(t, b.pj().startDownloads(a.me().ID, []string{path}))
	waitDownloads(t, b)
	target := filepath.Join(dest, "对白.txt")
	if readFile(t, target) != "AAAA" {
		t.Fatal("第一次下载不正确")
	}
	regressionCheck(t, os.WriteFile(source, []byte("BBBB"), 0644))
	regressionSetTime(t, source, stamp.Add(time.Second))
	regressionCheck(t, b.pj().startDownloads(a.me().ID, []string{path}))
	jobs := waitDownloads(t, b)
	if readFile(t, target) != "AAAA" {
		t.Error("旧文件被覆盖")
	}
	files, err := os.ReadDir(dest)
	regressionCheck(t, err)
	for _, f := range files {
		if !f.IsDir() && filepath.Ext(f.Name()) == ".txt" && readFile(t, filepath.Join(dest, f.Name())) == "BBBB" {
			return
		}
	}
	t.Errorf("没有保存新版 BBBB，最近的下载状态为 %s", jobs[0].State)
}

func TestRegressionNestedProject(t *testing.T) {
	a := newTestApp(t, "甲")
	root := t.TempDir()
	dir := filepath.Join(root, "去年", "短片")
	regressionCheck(t, os.MkdirAll(dir, 0755))
	_, err := a.pj().changeFolder(dir)
	regressionCheck(t, err)
	addMedia(t, a.pj(), "定稿.png", "poster")
	regressionCheck(t, a.removeProject(a.pj().id))
	_, _, err = a.addProject(context.Background(), newProject{Code: "今年新项目abc", Name: "今年", Dir: root})
	if err == nil {
		t.Fatal("不应接受包含旧项目的上级目录")
	}
	if !fileExists(filepath.Join(dir, "分享", "定稿.png")) {
		t.Error("旧项目素材被挪离原位置")
	}
}

func TestRegressionFolderRollback(t *testing.T) {
	a := newTestApp(t, "甲")
	p := a.pj()
	old := p.config().ShareDir
	dir := t.TempDir()
	// 同名普通文件会阻止新项目建立“分享”子文件夹。
	regressionCheck(t, os.WriteFile(filepath.Join(dir, "分享"), []byte("test"), 0644))
	if _, err := p.changeFolder(dir); err == nil {
		t.Fatal("测试前提不成立，目录切换成功了")
	}
	cfg, err := loadConfig(a.dataDir)
	regressionCheck(t, err)
	if p.config().ShareDir != old || cfg.Projects[0].ShareDir != old || p.getStore() == nil {
		t.Errorf("切换失败后，内存仍指向原目录 %v，磁盘仍指向原目录 %v，批注库已加载 %v", p.config().ShareDir == old, cfg.Projects[0].ShareDir == old, p.getStore() != nil)
	}
}

func TestRegressionDisplayActualName(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	writeShareFile(t, a, "分享/说明.txt", "data")
	regressionCheck(t, os.MkdirAll(dest, 0755))
	regressionCheck(t, os.WriteFile(filepath.Join(dest, "说明.txt"), []byte("previous"), 0644))
	regressionCheck(t, b.pj().startDownloads(a.me().ID, []string{"分享/说明.txt"}))
	item := waitDownloads(t, b)[0]
	actual := b.dl.jobs[0].Files[0].Local
	if readFile(t, actual) != "data" {
		t.Fatal("下载结果不正确")
	}
	if filepath.Base(actual) != item.Name {
		t.Errorf("下载记录显示 %q，文件实际保存为 %q", item.Name, filepath.Base(actual))
	}
}

func TestRegressionPreserveLocalEdits(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	writeShareFile(t, a, "分享/笔记.txt", "original")
	regressionCheck(t, b.pj().startDownloads(a.me().ID, []string{"分享/笔记.txt"}))
	item := waitDownloads(t, b)[0]
	path := filepath.Join(dest, "笔记.txt")
	if readFile(t, path) != "original" {
		t.Fatal("下载结果不正确")
	}
	regressionCheck(t, os.WriteFile(path, []byte("locally edited"), 0644))
	originalTrash := trashPath
	t.Cleanup(func() { trashPath = originalTrash })
	var planned []string
	trashPath = func(p string) error { planned = append(planned, p); return nil }
	// 允许拒绝、要求二次确认或仅清理记录，未经新确认不应移动修改过的文件。
	err := b.deleteDownload(item.ID)
	if len(planned) > 0 {
		t.Errorf("本地文件改动后仍被列为移入废纸篓的目标 %q，返回 %v", filepath.Base(planned[0]), err)
	}
}

func TestRegressionReenableWithoutClearing(t *testing.T) {
	a, b := autoPair(t)
	addMedia(t, a.pj(), "片名.png", "test image")
	syncFrom(b, a)
	b.pj().autoBackup()
	regressionCheck(t, b.cancelDownload(b.downloadsView()[0].ID))
	for _, body := range []string{`{"on":false}`, `{"on":true}`} {
		if w := localPost(t, b, "/autobackup", body); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	if got := runAuto(t, a, b); got == "" {
		t.Error("保留取消记录时，重新开启自动备份没有重新下载")
	}
}

func TestRegressionDepartedFileLink(t *testing.T) {
	a := newTestApp(t, "甲")
	active := a.pj()
	other := addTestProject(t, a, "另一个项目的码", "二")
	addMedia(t, active, "片名.png", "poster")
	addMedia(t, other, "片名.png", "poster")
	fp := other.videos.List()[0].FP
	regressionCheck(t, a.removeProject(other.id))
	query := url.Values{"v": {fp}, "o": {a.me().ID}, "n": {"二"}}
	w := localDo(a, "GET", "/api/find?"+query.Encode(), "")
	if w.Code != 200 {
		t.Fatalf("查找失败 %d", w.Code)
	}
	var resp struct{ Project string }
	regressionCheck(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if resp.Project == active.id {
		t.Error("指向已退出项目的链接直接命中了另一项目")
	}
}

func TestRegressionLegacyResume(t *testing.T) {
	a, b, dest := downloadPair(t, func(a *App) http.Handler {
		h := a.routes()
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/peer/file" {
				h.ServeHTTP(w, r)
				return
			}
			// 旧端提供范围请求，不提供内容校验。
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			rec.Header().Del(verifyHeader)
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			io.Copy(w, rec.Body)
		})
	})
	const name = "分镜.txt"
	writeShareFile(t, a, "分享/"+name, "CCCCDDDD")
	regressionCheck(t, b.pj().startDownloads(a.me().ID, []string{"分享/" + name}))
	regressionCheck(t, os.MkdirAll(dest, 0755))
	regressionCheck(t, os.WriteFile(filepath.Join(dest, name)+partExt, []byte("AAAA"), 0644))
	jobs := waitDownloads(t, b)
	if len(jobs) != 1 || jobs[0].State != "done" || readFile(t, filepath.Join(dest, name)) != "CCCCDDDD" {
		t.Fatalf("旧版文件未完整重传 %+v", jobs)
	}
}

func TestRegressionReuseDoesNotOwnFile(t *testing.T) {
	a, b, dest := downloadPair(t, nil)
	const name = "说明.txt"
	writeShareFile(t, a, "分享/"+name, "相同")
	regressionCheck(t, os.MkdirAll(dest, 0755))
	path := filepath.Join(dest, name)
	regressionCheck(t, os.WriteFile(path, []byte("相同"), 0644))
	regressionCheck(t, b.pj().startDownloads(a.me().ID, []string{"分享/" + name}))
	item := waitDownloads(t, b)[0]
	if item.State != "done" || item.Name != name || item.Saved != 0 {
		t.Fatalf("应复用已存在的文件 %+v", item)
	}
	old := trashPath
	t.Cleanup(func() { trashPath = old })
	trashPath = func(p string) error { t.Errorf("不应移动已有文件 %q", p); return nil }
	regressionCheck(t, b.deleteDownload(item.ID))
	if readFile(t, path) != "相同" {
		t.Fatal("不应删除已有文件")
	}
}

func TestRegressionDeletedQuote(t *testing.T) {
	a := newTestApp(t, "甲")
	root := annotate(t, a, "删除前的原文", "")
	w := localPost(t, a, "/annotations", `{"replyTo":"`+root+`","content":{"text":"收到"}}`)
	if w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	var reply struct{ ID string }
	regressionCheck(t, json.Unmarshal(w.Body.Bytes(), &reply))
	if w = localPost(t, a, "/annotations/"+root+"/delete", "{}"); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	st := a.pj().getStore()
	items, _ := st.Annotations("0123456789abcdef0123456789abcdef", "")
	if len(items) != 1 || items[0].Content.Text != "收到" || items[0].Quote != nil {
		t.Fatalf("不应通过回复显示被删除的内容 %+v", items)
	}
	if raw := st.Get(reply.ID); raw == nil || raw.Quote == nil || raw.Quote.Text != "删除前的原文" {
		t.Fatal("展示层过滤不应改动签名记录")
	}
}

func TestRegressionRenamedFileLink(t *testing.T) {
	a := newTestApp(t, "甲")
	first := a.pj()
	other := addTestProject(t, a, "另一个项目的码", "旧名字")
	for _, p := range []*Project{first, other} {
		addMedia(t, p, "片名.png", "poster")
	}
	ref := other.linkRef()
	regressionCheck(t, other.editInfo(first.config().Name, ""))
	q := url.Values{"v": {other.videos.List()[0].FP}, "o": {a.me().ID}, "n": {"旧名字"}, "p": {ref}}
	check := func(project string, ambiguous bool) {
		t.Helper()
		w := localDo(a, "GET", "/api/find?"+q.Encode(), "")
		var v struct {
			Project   string
			Ambiguous bool
		}
		regressionCheck(t, json.Unmarshal(w.Body.Bytes(), &v))
		if v.Project != project || v.Ambiguous != ambiguous {
			t.Fatalf("定位错误 %+v", v)
		}
	}
	check(other.id, false)
	q.Del("p")
	q.Set("n", first.config().Name)
	check("", true)
	regressionCheck(t, a.removeProject(other.id))
	q.Set("p", ref)
	check("", false)
}

func TestRegressionOldShareSettings(t *testing.T) {
	a := newTestApp(t, "甲")
	path := filepath.Join(a.dataDir, "config.json")
	data := strings.Replace(readFile(t, path), `"shareDir":`, `"noFileShare":true,"noAutoBackup":true,"shareDir":`, 1)
	if !strings.Contains(data, "noFileShare") {
		t.Fatal("没有写入旧版设置")
	}
	regressionCheck(t, os.WriteFile(path, []byte(data), 0600))
	b, err := newApp(a.dataDir, 0)
	regressionCheck(t, err)
	if !b.pj().fileShareOn() || b.pj().config().AutoBackup {
		t.Fatal("升级应允许同事备份，而本机的自动备份仍须手动开启")
	}
	for _, action := range []string{"archive", "restore"} {
		if w := localDo(b, "POST", "/api/projects/"+b.pj().id+"/"+action, "{}"); w.Code < 400 {
			t.Fatalf("旧接口仍有效 %s", action)
		}
	}
}

func TestRegressionNestedProjectAfterScan(t *testing.T) {
	a := newTestApp(t, "甲")
	const rel = "分享/他人项目/分享/旧稿.png"
	old := writeShareFile(t, a, rel, "poster")
	regressionSetTime(t, old, time.Now().Add(-time.Hour))
	writeShareFile(t, a, "分享/他人项目/批注/records/example.json", "{}")
	writeShareFile(t, a, "分享/普通/批注", "笔记")
	recent := writeShareFile(t, a, "分享/普通/新稿.png", "new")
	regressionSetTime(t, recent, time.Now().Add(-time.Hour))
	if err := os.Symlink(old, filepath.Join(filepath.Dir(recent), "链接.png")); err != nil {
		t.Log(err)
	}
	a.pj().rescan()
	if got := a.pj().listing(); len(got) != 1 || got[0].Name != "新稿.png" {
		t.Fatalf("应只列出新项目素材 %+v", got)
	}
	for _, path := range []string{"/peer/file", "/peer/check/file"} {
		if w := peerGet(a, path+"?path="+url.QueryEscape(rel), nil); w.Code < 400 {
			t.Errorf("不应访问移入的项目 %s", path)
		}
	}
}
