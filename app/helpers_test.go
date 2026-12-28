package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 测试里到处都用的函数：建实例、连起来同步、放文件、调接口、等备份做完。只有一两个测试文件用的，留在它们自己那里。

const testCode = "测试项目 001"

// stranger 是一个没有在场的人。测试里的批注写在他的视频上：那个文件并不存在，写成自己的话，列表里会多一项“文件已不在”。
var stranger = strings.Repeat("A", 43)

// newTestApp 是一个设置好昵称、在一个项目里的实例，不启动发现和同步的后台循环，测试里手动调用。
func newTestApp(t *testing.T, name string) *App {
	t.Helper()
	a, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setNickname(name); err != nil {
		t.Fatal(err)
	}
	addTestProject(t, a, testCode, "测试项目")
	settleAfter(t, a)
	return a
}

// addTestProject 让 a 加入一个项目，共享文件夹是新的临时文件夹。
func addTestProject(t *testing.T, a *App, code, name string) *Project {
	t.Helper()
	pj, _, err := a.addProject(context.Background(), newProject{Code: code, Name: name, Dir: t.TempDir(), Join: true})
	if err != nil {
		t.Fatal(err)
	}
	a.dl.bg.Wait() // 加好以后在后台扫描
	return pj
}

// restart 像重启过一样，用同一份配置再开一个。共享文件夹由后台打开、扫描，测试里当场做完。
func restart(t *testing.T, a *App) *App {
	t.Helper()
	b, err := newApp(a.dataDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	settleAfter(t, b)
	for _, pj := range b.active() {
		pj.work(0)
	}
	return b
}

// serve 让 b 能连上 a，返回 a 的地址。
func serve(t *testing.T, a, b *App) string {
	t.Helper()
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return introduce(a, b, srv.URL)
}

func introduce(a, b *App, url string) string {
	addr := strings.TrimPrefix(url, "http://")
	b.peers.seen(a.me().ID, a.config().Nickname, addr)
	return addr
}

// syncFrom 让 b 和 a 同步一轮。
func syncFrom(b, a *App) {
	for _, d := range b.peers.Snapshot() {
		if d.ID == a.me().ID {
			b.syncPeer(d)
		}
	}
}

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

// quick 把测试里会等的几个时间改短。
func quick(t *testing.T) {
	t.Helper()
	oldRetry, oldGone, oldStall, oldCheck, oldBeat, oldFree := retryBase, goneAfter, stallTimeout, checkingFrom, beatEvery, freeSpace
	retryBase, goneAfter = 10*time.Millisecond, 50*time.Millisecond
	freeSpace = func(string) (uint64, error) { return 100 << 30, nil }
	t.Cleanup(func() {
		retryBase, goneAfter, stallTimeout, checkingFrom, beatEvery, freeSpace = oldRetry, oldGone, oldStall, oldCheck, oldBeat, oldFree
	})
}

func offline(b, a *App) {
	b.peers.update(a.me().ID, func(p *Device) { p.LastSeen = 0 })
}

// tree 列出“备份”里的所有文件（相对路径，不含隐藏文件）。
func tree(pj *Project) string {
	root := filepath.Join(pj.config().ShareDir, store.BackupDirName)
	out := []string{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return strings.Join(out, " ")
}

func setTime(t *testing.T, p string, at time.Time) {
	t.Helper()
	regressionCheck(t, os.Chtimes(p, at, at))
}

func under(pj *Project, owner string) []*media.VideoEntry {
	_, peers := pj.videoView()
	for _, p := range peers {
		if p.ID == owner {
			return p.Videos
		}
	}
	return nil
}

func findName(t *testing.T, list []*media.VideoEntry, name string) *media.VideoEntry {
	t.Helper()
	for _, v := range list {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("列表里没有 %s：%+v", name, list)
	return nil
}

// startBackup 从 peer 那里备份选中的文件和文件夹，返回要告诉用户的话。
func startBackup(t *testing.T, a *App, peer string, paths ...string) string {
	t.Helper()
	note, err := a.pj().startDownloads(peer, paths)
	if err != nil {
		t.Fatal(err)
	}
	return note
}

// clearAll 清掉所有已经结束的备份记录。
func clearAll(t *testing.T, a *App) {
	t.Helper()
	ids := []string{}
	for _, v := range a.downloadsView() {
		ids = append(ids, v.ID)
	}
	if err := a.clearDownloads(ids); err != nil {
		t.Fatal(err)
	}
}

// waitDownloads 不停地安排传输，直到所有备份都结束、收尾也做完，返回备份列表。
func waitDownloads(t *testing.T, a *App) []dlView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		a.scheduleDownloads()
		a.dl.mu.Lock()
		all := true
		for _, j := range a.dl.jobs {
			if !j.finished() || j.active > 0 {
				all = false
			}
		}
		a.dl.mu.Unlock()
		if all {
			a.dl.bg.Wait()
			return a.downloadsView()
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("10 秒内没备份完：%+v", a.downloadsView())
	return nil
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// localPost 模拟本机网页发来的修改请求，path 是第一个项目里的接口。
func localPost(t *testing.T, a *App, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return localDo(a, http.MethodPost, "/api/p/"+a.pj().id+path, body)
}

func localDo(a *App, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:28380"+target, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("X-LanFrame", "1")
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	return w
}

// fakeID 是一个格式合法、但没有对应电脑的设备 ID。
func fakeID() string {
	b, _ := hex.DecodeString(store.RandomHex(32))
	return base64.RawURLEncoding.EncodeToString(b)
}

// annotate 让 a 在网页上写一条批注，返回批注 ID。shot 是截图的文件名，没有就给空的。
func annotate(t *testing.T, a *App, text, shot string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"video":   store.VideoRef{FP: "0123456789abcdef0123456789abcdef", Name: "x.mp4", Owner: stranger, OwnerName: "主人", FPS: 25},
		"content": store.Content{Frame: 10, Seconds: 0.4, Text: text, Shot: shot},
	})
	w := localPost(t, a, "/annotations", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("写批注失败：%d %s", w.Code, w.Body.String())
	}
	var created struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &created)
	return created.ID
}

// writeNote 在一个项目里写一条批注，返回批注 ID。
func writeNote(t *testing.T, pj *Project, text string) string {
	t.Helper()
	body := `{"video":{"fp":"0123456789abcdef0123456789abcdef","name":"x.mp4","owner":"` + stranger + `","fps":25},"content":{"frame":1,"seconds":0.04,"text":"` + text + `"}}`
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

func regressionCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustIdentity(t *testing.T) *store.Identity {
	t.Helper()
	id, _, err := store.LoadIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// writeShareFile 在 a 的共享文件夹里放一个文件，rel 用 / 分隔。
func writeShareFile(t *testing.T, a *App, rel, content string) string {
	t.Helper()
	p := filepath.Join(a.pj().config().ShareDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// peerGet 模拟局域网里同一个项目的程序来要东西（带着通行证）。
func peerGet(a *App, target string, header map[string]string) *httptest.ResponseRecorder {
	a.sessions.add("通行证", a.pj().id, "")
	return peerGetWith(a, "通行证", target, header)
}
