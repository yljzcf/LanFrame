package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"lanreview/internal/store"
)

func TestNormalizeCode(t *testing.T) {
	for _, code := range []string{"lax43-ep", "LAX43-EP", " LAX43 -EP\n", "ＬＡＸ４３－ＥＰ", "\u200bLax43-ep\u200b", "LAX43\u3000-EP"} {
		if got, err := normalizeCode(code); err != nil || got != "lax43-ep" {
			t.Errorf("normalizeCode(%q) = %q %v", code, got, err)
		}
	}
	for _, code := range []string{"", "12345", "1 2 3 4 5", strings.Repeat("长", 65)} {
		if _, err := normalizeCode(code); err == nil {
			t.Errorf("%q 应该不行", code)
		}
	}
	x, _ := projectKey("春节项目一二")
	y, _ := projectKey("春节项目一三")
	if projectID(x) == projectID(y) {
		t.Error("不同的码应该是不同的项目")
	}
}

// writeNote 在一个项目里写一条批注，返回批注 ID。
func writeNote(t *testing.T, pj *Project, text string) string {
	t.Helper()
	me := pj.app.me()
	body := `{"video":{"fp":"0123456789abcdef0123456789abcdef","name":"x.mp4","owner":"` + me.ID + `","fps":25},"content":{"frame":1,"seconds":0.04,"text":"` + text + `"}}`
	w := localDo(pj.app, "POST", "/api/p/"+pj.id+"/annotations", body)
	var created struct{ ID string }
	if json.Unmarshal(w.Body.Bytes(), &created); w.Code != http.StatusOK || created.ID == "" {
		t.Fatalf("写批注失败：%d %s", w.Code, w.Body.String())
	}
	return created.ID
}

// addMedia 在项目的"分享"里放一个已经写完的视频。
func addMedia(t *testing.T, pj *Project, name, content string) {
	t.Helper()
	p := filepath.Join(pj.config().ShareDir, store.OutDirName, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	os.Chtimes(p, past, past)
	pj.rescan()
}

func peerNamed(pj *Project, name string) *Peer {
	for _, p := range pj.peers() {
		if p.Name == name {
			return &p
		}
	}
	return nil
}

// A 同时在甲、乙两个项目里，B 只在甲，C 只在乙：B 只拿得到甲的视频和批注，C 只拿得到乙的。
func TestProjectsAreIsolated(t *testing.T) {
	a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
	const codeB = "乙项目的码 22"
	jia, yi := a.pj(), addTestProject(t, a, codeB, "乙")
	if err := c.removeProject(c.pj().id); err != nil {
		t.Fatal(err)
	}
	cYi := addTestProject(t, c, strings.ToUpper(codeB), "乙")
	noteJia, noteYi := writeNote(t, jia, "甲的批注"), writeNote(t, yi, "乙的批注")
	addMedia(t, jia, "甲.mp4", "甲的视频")
	addMedia(t, yi, "乙.mp4", "乙的视频")

	addr := serve(t, a, b)
	serve(t, a, c)
	serve(t, c, b)
	for range 2 {
		syncFrom(b, a)
		syncFrom(c, a)
		syncFrom(b, c)
	}
	st := b.pj().getStore()
	if !st.Has(noteJia) || st.Has(noteYi) {
		t.Error("B 应该只有甲的批注")
	}
	if st := cYi.getStore(); st.Has(noteJia) || !st.Has(noteYi) {
		t.Error("C 应该只有乙的批注")
	}
	if p := peerNamed(b.pj(), "A"); p == nil || len(p.Videos) != 1 || p.Videos[0].Name != "甲.mp4" {
		t.Errorf("B 应该只看到甲的视频：%+v", p)
	}
	if p := peerNamed(b.pj(), "C"); p != nil {
		t.Error("B 和 C 没有共同的项目，不应该互为成员")
	}

	// B 拿着甲的通行证，要不到乙的东西；没有码就握不出乙的通行证
	yiFP := yi.videos.List()[0].FP
	resp, err := b.pj().peerDo(context.Background(), b.client, a.me().ID, addr, "/peer/video/"+yiFP, nil)
	if err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("B 不应该拿得到乙的视频：%v %v", resp, err)
	}
	fake := &Project{app: b, id: yi.id, key: []byte("猜的密钥")}
	if _, err := fake.peerDo(context.Background(), b.client, a.me().ID, addr, "/peer/videos", nil); !errors.Is(err, errNotMember) {
		t.Errorf("不知道码的人不应该拿得到通行证：%v", err)
	}
}

// 联系没有共同项目的电脑时，发出去的东西里没有验证码、密钥和项目标记；对方也看不出有几个项目。
func TestStrangerLearnsNothing(t *testing.T) {
	a := newTestApp(t, "A")
	addTestProject(t, a, "第二个项目 2", "二")
	stranger, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent strings.Builder
	h := stranger.routes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		sent.WriteString(r.URL.String() + string(body))
		for k, v := range r.Header {
			sent.WriteString(k + strings.Join(v, ","))
		}
		mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	introduce(stranger, a, srv.URL)
	syncFrom(a, stranger)
	out := strings.ToLower(sent.String())
	if !strings.Contains(out, "/peer/hello") {
		t.Fatal("应该握过手")
	}
	if strings.Contains(out, strings.ToLower(tokenHeader)) {
		t.Error("没有共同的项目，不应该发出通行证")
	}
	for _, c := range a.config().Projects {
		n, _ := normalizeCode(c.Code)
		for _, secret := range []string{n, c.Key, c.ID} {
			if strings.Contains(out, secret) {
				t.Errorf("发出去的东西里有 %s", secret)
			}
		}
	}

	w := httptest.NewRecorder()
	body := `{"id":"` + stranger.me().ID + `","nonce":"` + store.RandomHex(16) + `"}`
	a.peerHello(w, httptest.NewRequest("POST", "/peer/hello", strings.NewReader(body)))
	var resp helloResp
	json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Proofs) != proofBlock {
		t.Errorf("证明的个数应该补成 %d，看不出有几个项目：%d", proofBlock, len(resp.Proofs))
	}
	info := peerGetWith(a, "", "/peer/info", nil).Body.String()
	for _, c := range a.config().Projects {
		if strings.Contains(info, c.ID) || strings.Contains(info, c.Name) {
			t.Errorf("/peer/info 里不应该有项目的信息：%s", info)
		}
	}
}

// 对方重启以后通行证都没了：自动重新握手，不用等下一轮。
func TestRehelloAfterRestart(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	syncFrom(b, a)
	id := writeNote(t, a.pj(), "重启后写的")
	a.sessions = newSessions()
	syncFrom(b, a)
	if !b.pj().getStore().Has(id) {
		t.Fatal("对方重启后应该能接着同步")
	}
}

// 加入：先看到有人在用，确认过才加入，名称跟着对方；改名、换负责人会同步。
func TestJoinAndEditInfo(t *testing.T) {
	a := newTestApp(t, "A")
	b, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	b.setNickname("B")
	serve(t, a, b)
	w := localDo(b, "POST", "/api/projects/find", `{"code":"测试项目001"}`)
	var found struct {
		Name    string
		Members []string
	}
	json.Unmarshal(w.Body.Bytes(), &found)
	if found.Name != "测试项目" || len(found.Members) != 1 || found.Members[0] != "A" {
		t.Fatalf("应该找到 A 的项目：%s", w.Body.String())
	}
	if len(b.config().Projects) != 0 {
		t.Fatal("只是查一下，不应该加进去")
	}
	parent := t.TempDir()
	q := newProject{Code: testCode, Name: "我以为是新的", Dir: parent, NewFolder: true}
	if _, _, err := b.addProject(context.Background(), q); !errors.Is(err, errOthersUseCode) {
		t.Fatalf("没确认过，不应该直接加入：%v", err)
	}
	q.Join = true
	pj, _, err := b.addProject(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if c := pj.config(); c.Name != "测试项目" || c.ShareDir != filepath.Join(parent, "测试项目") {
		t.Fatalf("名称和文件夹应该跟着找到的项目：%+v", c)
	}
	if _, _, err := b.addProject(context.Background(), q); err == nil {
		t.Fatal("已经在项目里了，不应该能再加一次")
	}

	syncFrom(b, a)
	if err := pj.editInfo("改过的名字", a.me().ID); err != nil {
		t.Fatal(err)
	}
	serve(t, b, a)
	syncFrom(a, b)
	info := a.pj().getStore().Info()
	if a.pj().config().Name != "改过的名字" || info.Lead != a.me().ID || info.LeadName != "A" || info.ByName != "B" {
		t.Fatalf("B 改的项目信息应该同步给 A：%+v", info)
	}
	if err := pj.editInfo("改过的名字", b.peers.Snapshot()[0].ID+"x"); err == nil {
		t.Fatal("负责人应该只能从成员里选")
	}
}

// 归档：对方看到离线，拿不到东西；恢复以后照旧。移除：文件夹不动，用同一个码、同一个文件夹能加回来。重启后都还记得。
func TestArchiveRestoreRemove(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	id := writeNote(t, a.pj(), "留着")
	serve(t, a, b)
	syncFrom(b, a)
	pid := a.pj().id
	dir := a.pj().config().ShareDir
	if !peerNamed(b.pj(), "A").Online {
		t.Fatal("A 应该在线")
	}
	if err := a.archiveProject(pid); err != nil {
		t.Fatal(err)
	}
	syncFrom(b, a)
	if peerNamed(b.pj(), "A").Online {
		t.Error("A 归档以后，在这个项目里应该是离线")
	}
	a2, err := newApp(a.dataDir, 0)
	if err != nil || len(a2.active()) != 0 || !a2.config().Projects[0].Archived {
		t.Fatalf("重启后应该还是归档的：%v", err)
	}
	if err := a.restoreProject(pid); err != nil {
		t.Fatal(err)
	}
	syncFrom(b, a)
	if !peerNamed(b.pj(), "A").Online || !a.pj().getStore().Has(id) {
		t.Error("恢复以后应该照旧")
	}

	if err := a.removeProject(pid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, store.SyncDirName, "records", id+".json")); err != nil || len(a.config().Projects) != 0 {
		t.Fatalf("移除只是从列表里拿掉，批注文件应该还在：%v", err)
	}
	if _, _, err := a.addProject(context.Background(), newProject{Code: "别的项目 33", Name: "x", Dir: dir}); err == nil {
		t.Error("移除过的项目的文件夹，别的项目不应该能用")
	}
	pj, _, err := a.addProject(context.Background(), newProject{Code: testCode, Name: "随便", Dir: dir})
	if err != nil || !pj.getStore().Has(id) || pj.config().Name != "测试项目" {
		t.Fatalf("用同一个码、同一个文件夹应该能加回来：%v", err)
	}
	a3, err := newApp(a.dataDir, 0)
	if err != nil || len(a3.active()) != 1 || !a3.pj().getStore().Has(id) {
		t.Fatalf("重启后项目应该还在：%v", err)
	}
}

// 两个项目的文件夹不能重叠：一样的、套在里面的、套在外面的、换个写法指到同一处的都不行。
func TestFoldersDoNotOverlap(t *testing.T) {
	a := newTestApp(t, "A")
	share := a.pj().config().ShareDir
	in := filepath.Join(share, store.OutDirName, "里面")
	os.MkdirAll(in, 0o755)
	link := filepath.Join(t.TempDir(), "链接")
	if err := os.Symlink(share, link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{share, in, filepath.Dir(share), filepath.Dir(filepath.Dir(share)), link, share + string(filepath.Separator)} {
		if _, _, err := a.addProject(context.Background(), newProject{Code: "另一个项目 2", Name: "二", Dir: dir}); err == nil {
			t.Errorf("%s 不应该能用", dir)
		}
	}
	if len(a.config().Projects) != 1 {
		t.Fatalf("没加成的不应该留在配置里：%+v", a.config().Projects)
	}
	// 在已有的项目文件夹里新建也不行；同名的文件夹里已经有东西时要说清楚
	if _, _, err := a.addProject(context.Background(), newProject{Code: "另一个项目 2", Name: "二", Dir: share, NewFolder: true}); err == nil || fileExists(filepath.Join(share, "二")) {
		t.Errorf("不应该在别的项目的文件夹里建：%v", err)
	}
	parent := t.TempDir()
	os.MkdirAll(filepath.Join(parent, "二", "已有"), 0o755)
	if _, _, err := a.addProject(context.Background(), newProject{Code: "另一个项目 2", Name: "二", Dir: parent, NewFolder: true}); err == nil || !strings.Contains(err.Error(), "已经有") {
		t.Errorf("同名文件夹里有东西，应该提示：%v", err)
	}
	pj := addTestProject(t, a, "另一个项目 2", "二")
	if _, err := pj.changeFolder(in); err == nil {
		t.Error("换文件夹时也不能换到别的项目里面")
	}
}

// 下载存到各自项目的"备份"里；归档时停下，恢复后接着下；移除项目时从列表里拿掉。
func TestDownloadsFollowProject(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	const code2 = "第二个项目 2"
	a2, b2 := addTestProject(t, a, code2, "二"), addTestProject(t, b, code2, "二")
	addMedia(t, a.pj(), "一.mp4", "一")
	addMedia(t, a2, "二.mp4", "二")
	serve(t, a, b)
	syncFrom(b, a)
	if err := b2.startDownloads(a.me().ID, []string{store.OutDirName + "/二.mp4"}); err != nil {
		t.Fatal(err)
	}
	if err := b.pj().startDownloads(a.me().ID, []string{store.OutDirName + "/二.mp4"}); err == nil {
		t.Error("第一个项目里没有 二.mp4，不应该拿得到")
	}
	if err := b.archiveProject(b2.id); err != nil {
		t.Fatal(err)
	}
	b.scheduleDownloads()
	if v := b.downloadsView(); len(v) != 1 || v[0].State != "archived" || v[0].Project != b2.id {
		t.Fatalf("项目归档了，下载应该停着：%+v", v)
	}
	if err := b.restoreProject(b2.id); err != nil {
		t.Fatal(err)
	}
	syncFrom(b, a)
	if v := waitDownloads(t, b); v[0].State != "done" {
		t.Fatalf("恢复后应该接着下完：%+v", v)
	}
	if got := readFile(t, filepath.Join(b.project(b2.id).config().ShareDir, store.BackupDirName, "A", "二.mp4")); got != "二" {
		t.Errorf("内容不对：%q", got)
	}
	if err := b.removeProject(b2.id); err != nil {
		t.Fatal(err)
	}
	if v := b.downloadsView(); len(v) != 0 {
		t.Errorf("移除项目后，它的下载应该从列表里拿掉：%+v", v)
	}
}

// 分享链接在哪个项目里：原主人名下的优先，同一个人在两个项目里都放了时看项目名称。
func TestFindVideoProject(t *testing.T) {
	a := newTestApp(t, "A")
	second := addTestProject(t, a, "第二个项目 2", "二")
	addMedia(t, a.pj(), "x.mp4", "同一个文件")
	addMedia(t, second, "y.mp4", "同一个文件")
	fp := second.videos.List()[0].FP
	find := func(name string) string {
		var r struct{ Project string }
		json.Unmarshal(localDo(a, "GET", "/api/find?v="+fp+"&o="+a.me().ID+"&n="+name, "").Body.Bytes(), &r)
		return r.Project
	}
	if find("二") != second.id || find("测试项目") != a.pj().id {
		t.Error("应该按项目名称分清楚")
	}
	if localDo(a, "GET", "/api/find?v=ffffffffffffffffffffffffffffffff&o=x&n=二", "").Body.String() != "{\"project\":\"\"}\n" {
		t.Error("没有的文件应该返回空的")
	}
}
