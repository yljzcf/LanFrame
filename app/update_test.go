package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lanreview/internal/update"
)

// releaseTo 给 a 的更新缓存放进一个签好名的新版本，本机系统和另一个系统各一个安装包，返回安装包内容。
func releaseTo(t *testing.T, a *App, priv ed25519.PrivateKey, ver string) map[string][]byte {
	pkgs := map[string][]byte{runtime.GOOS: []byte("本机系统的新版本 " + ver), "plan9": []byte("另一个系统的新版本 " + ver)}
	m := update.Manifest{Version: ver, Files: map[string]update.File{}}
	for _, v := range []string{ver, "0.3.0", "0.2.9"} { // 带着之前几版的更新说明
		m.Notes = append(m.Notes, update.Notes{Version: v, Groups: []update.NoteGroup{{Title: "修复", Items: []string{v + " 的说明"}}}})
	}
	for goos, data := range pkgs {
		sum := sha256.Sum256(data)
		m.Files[goos] = update.File{Name: "lan-video-review-" + goos + ".zip", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	}
	raw, err := update.Sign(m, priv)
	if err != nil {
		t.Fatal(err)
	}
	pm, err := update.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.upd.cache.Put(raw, pm); err != nil {
		t.Fatal(err)
	}
	for goos, data := range pkgs {
		path, _, _ := a.upd.cache.Path(goos)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return pkgs
}

// 同事 A 已经有新版本，B 同步时看到后从 A 那里拿到清单和两个系统的安装包，可以更新，也能再转给别人。
func TestUpdateFromPeer(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	old := version
	version = "0.3.0"
	t.Cleanup(func() { version = old })
	t.Setenv("LANFRAME_UPDATE_BASE", "http://127.0.0.1:1") // 不让测试连真的 GitHub

	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	pkgs := releaseTo(t, a, priv, "0.3.1")
	srv := httptest.NewServer(a.routes())
	defer srv.Close()
	addr := srv.Listener.Addr().String()

	info, err := b.fetchInfo(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "0.3.0" || info.Update != "0.3.1" {
		t.Fatalf("/peer/info 里的版本是 %q、%q", info.Version, info.Update)
	}

	b.peers.seen(a.me().ID, "A", addr)
	b.syncPeer(b.peers.Snapshot()[0])
	if p := b.peers.Snapshot()[0]; p.Update != "0.3.1" {
		t.Fatalf("同步后应该记下 A 缓存的版本，现在是 %q", p.Update)
	}
	b.checkUpdate(updateKick{})
	st := b.updateState()
	if !st.Ready || st.Latest != "0.3.1" {
		t.Fatalf("B 应该已经下载好 0.3.1：%+v", st)
	}
	if len(st.Notes) != 1 || st.Notes[0].Version != "0.3.1" || st.Notes[0].Groups[0].Items[0] != "0.3.1 的说明" {
		t.Fatalf("更新说明应该跟着清单从同事那里拿到，只列比正在运行的新的：%+v", st.Notes)
	}
	version = "0.2.9"
	if st := b.updateState(); len(st.Notes) != 2 || st.Notes[1].Version != "0.3.0" {
		t.Fatalf("跳过的版本也要列出来：%+v", st.Notes)
	}
	version = "0.3.0"
	for goos, data := range pkgs {
		path, _, ok := b.upd.cache.Path(goos)
		got, _ := os.ReadFile(path)
		if !ok || string(got) != string(data) {
			t.Errorf("B 缓存里 %s 的安装包不对", goos)
		}
	}
	// 安装前还有来自其他标签页的上传时必须等待。更新已经开始后，也不再接收新上传。
	b.upd.uploads = 1
	if err := b.applyUpdate(); err == nil || !strings.Contains(err.Error(), "正在上传") || b.upd.applying {
		t.Fatalf("不应中断上传去更新：%v", err)
	}
	b.upd.uploads, b.upd.applying = 0, true
	if code, msg := upload(t, b, "等待.mp4", "abc", 0); code != 409 || !strings.Contains(msg, "正在更新") {
		t.Fatalf("更新期间不应接收上传：%d %s", code, msg)
	}
	b.upd.applying = false
	// B 现在也能把新版本给别人
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "http://192.168.1.10:28380/peer/update", nil)
	r.RemoteAddr = "192.168.1.30:50000"
	b.routes().ServeHTTP(w, r)
	if m, err := update.Parse(w.Body.Bytes()); err != nil || m.Version != "0.3.1" {
		t.Fatalf("B 的 /peer/update 应该返回 0.3.1 的清单：%v", err)
	}
}

// 手动装了最新版、缓存里没有这个版本的电脑，也从同事那里拿到清单和两个安装包，好再提供给别人；
// 这不算更新，界面上不提示、不显示进度和错误。比自己旧的版本不要。
func TestRelayRunningVersion(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	old := version
	version = "0.3.1"
	t.Cleanup(func() { version = old })
	t.Setenv("LANFRAME_UPDATE_BASE", "http://127.0.0.1:1")

	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	pkgs := releaseTo(t, a, priv, "0.3.1")
	srv := httptest.NewServer(a.routes())
	defer srv.Close()
	addr := srv.Listener.Addr().String()

	b.peers.seen(a.me().ID, "A", addr)
	b.syncPeer(b.peers.Snapshot()[0])
	b.checkUpdate(updateKick{})
	if v := b.upd.cache.Complete(); v != "0.3.1" {
		t.Fatalf("B 应该把正在运行的 0.3.1 的安装包都下载下来，现在缓存里下载全的是 %q", v)
	}
	for goos, data := range pkgs {
		path, _, _ := b.upd.cache.Path(goos)
		if got, _ := os.ReadFile(path); string(got) != string(data) {
			t.Errorf("B 缓存里 %s 的安装包不对", goos)
		}
	}
	if st := b.updateState(); st.Ready || st.Latest != "" || st.Busy != "" || st.Error != "" {
		t.Fatalf("已经是这个版本了，不应该提示更新：%+v", st)
	}
	if st := b.updateState(); len(st.Notes) != 3 || st.Notes[0].Version != version {
		t.Fatalf("更新以后也要看得到这一版和之前几版的说明：%+v", st.Notes)
	}

	version = "0.3.2"
	c := newTestApp(t, "C")
	c.peers.seen(a.me().ID, "A", addr)
	c.syncPeer(c.peers.Snapshot()[0])
	c.checkUpdate(updateKick{})
	if v := c.upd.cache.Version(); v != "" {
		t.Fatalf("比自己旧的 %s 不应该进缓存", v)
	}
}

// 安装包还没下载全时，不对同事说有新版本，免得他们来要时还没下完；下载全之前每分钟接着下。
func TestPeerInfoWaitsForPackages(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	old := version
	version = "0.3.0"
	t.Cleanup(func() { version = old })

	a := newTestApp(t, "A")
	pkgs := releaseTo(t, a, priv, "0.3.1")
	path, _, _ := a.upd.cache.Path("plan9")
	os.Remove(path)
	info := func() string {
		r := httptest.NewRequest("GET", "http://192.168.1.10:28380/peer/info", nil)
		r.RemoteAddr = "192.168.1.30:50000"
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		var info peerInfo
		if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info.Update
	}
	if v := info(); v != "" || a.upd.unfinished() == nil {
		t.Fatalf("另一个系统的安装包还没下载好，不应该对外说有 %q，并且要接着下", v)
	}
	os.WriteFile(path, pkgs["plan9"], 0o644)
	if v := info(); v != "0.3.1" || a.upd.unfinished() != nil {
		t.Fatalf("安装包都下载好后应该对外说有 0.3.1，现在是 %q", v)
	}
}

// 同事给的安装包和签名的清单对不上（被改过），不能用；伪造签名的清单直接不理。
func TestUpdateFromBadPeer(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	old := version
	version = "0.3.0"
	t.Cleanup(func() { version = old })
	t.Setenv("LANFRAME_UPDATE_BASE", "http://127.0.0.1:1")

	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	releaseTo(t, a, priv, "0.3.1")
	path, _, _ := a.upd.cache.Path(runtime.GOOS)
	data, _ := os.ReadFile(path)
	data[0] ^= 1
	os.WriteFile(path, data, 0o644)
	srv := httptest.NewServer(a.routes())
	defer srv.Close()

	b.peers.seen(a.me().ID, "A", srv.Listener.Addr().String())
	b.syncPeer(b.peers.Snapshot()[0])
	b.checkUpdate(updateKick{})
	if st := b.updateState(); st.Ready || st.Error == "" {
		t.Fatalf("被改过的安装包不应该能用，并且要说明原因：%+v", st)
	}

	// 换一个伪造的 0.3.2：别的私钥签的
	c := newTestApp(t, "C")
	_, fake, _ := ed25519.GenerateKey(rand.Reader)
	restore := update.SetPublicKey(fake.Public().(ed25519.PublicKey))
	releaseTo(t, c, fake, "0.3.2")
	restore()
	srv2 := httptest.NewServer(c.routes())
	defer srv2.Close()
	b.peers.seen(c.me().ID, "C", srv2.Listener.Addr().String())
	for _, p := range b.peers.Snapshot() {
		if p.ID == c.me().ID {
			b.syncPeer(p)
		}
	}
	b.checkUpdate(updateKick{manual: true})
	if v := b.upd.cache.Version(); v != "0.3.1" {
		t.Fatalf("伪造的版本不应该进缓存，现在缓存的是 %s", v)
	}
}

// 没有缓存新版本时 /peer/update 返回 404；浏览器访问不了。
func TestPeerUpdateGuards(t *testing.T) {
	a := newTestApp(t, "A")
	h := a.routes()
	for _, c := range []struct {
		path, fetchSite string
		want            int
	}{
		{"/peer/update", "", 404},
		{"/peer/update/lan-video-review-mac.zip", "", 404},
		{"/peer/update", "cross-site", 403},
	} {
		r := httptest.NewRequest("GET", "http://192.168.1.10:28380"+c.path, nil)
		r.RemoteAddr = "192.168.1.20:50000"
		if c.fetchSite != "" {
			r.Header.Set("Sec-Fetch-Site", c.fetchSite)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s 返回 %d，应该是 %d", c.path, w.Code, c.want)
		}
	}
	// 下载页优先给缓存里的安装包
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	releaseTo(t, a, priv, "0.3.1")
	files := a.downloadFiles()
	if len(files) != 2 || filepath.Dir(files[0].Path) != filepath.Join(a.dataDir, "updates", "0.3.1") {
		t.Fatalf("下载页的安装包不对：%+v", files)
	}
	var st map[string]json.RawMessage
	r := httptest.NewRequest("GET", "http://localhost:28380/api/state", nil)
	r.RemoteAddr = "127.0.0.1:50000"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st["update"] == nil {
		t.Fatalf("/api/state 里应该有 update：%s", w.Body.String())
	}
}

// 同事已经在用新版本、这台也下载好了，才弹窗提醒：网页开着由网页弹，没开着用系统弹窗；点"稍后"过一阵再提醒。
func TestUrgeUpdate(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	old := version
	version = "0.3.0"
	t.Cleanup(func() { version = old })
	b := newTestApp(t, "B")
	asked := make(chan string, 10)
	answer := make(chan bool)
	b.upd.ask = func(ctx context.Context, title, msg, ok, later string) bool {
		asked <- title + "|" + msg + "|" + ok
		select {
		case do := <-answer:
			return do
		case <-ctx.Done():
			return false
		}
	}
	pageGoneNow := func() {
		b.upd.mu.Lock()
		b.upd.pageAt = time.Now().Add(-pageGone - time.Second)
		b.upd.mu.Unlock()
	}
	popped := func() string {
		b.remindUpdate()
		select {
		case s := <-asked:
			return s
		case <-time.After(50 * time.Millisecond):
			return ""
		}
	}
	peer := func(name, ver string) {
		id := fakeID()
		b.peers.seen(id, name, "192.168.1.20:1")
		b.peers.update(id, func(p *Device) { p.Version = ver })
	}

	pageGoneNow()
	peer("小王", "0.3.1")
	if b.updateState().Urge || popped() != "" {
		t.Fatal("新版本还没下载好，不应该弹")
	}
	b.peers = newPeers()
	releaseTo(t, b, priv, "0.3.1")
	peer("没更新的", "0.3.0")
	if b.updateState().Urge {
		t.Fatal("没有人更新，不应该弹窗，提示条就够了")
	}
	peer("小王", "0.3.1")
	peer("小李", "0.3.1")
	s := b.updateState()
	if !s.Urge || len(s.By) != 2 {
		t.Fatalf("有两个人更新了，应该弹窗：%+v", s)
	}

	localDo(b, "GET", "/api/state?v=1", "")
	if popped() != "" {
		t.Fatal("网页开着，由网页弹，不应该弹系统的")
	}
	pageGoneNow()
	localDo(b, "GET", "/api/state", "") // 在后台的标签页，看不见
	if s := popped(); !strings.Contains(s, "0.3.1") || !strings.Contains(s, "等 2 人") || !strings.HasSuffix(s, "|更新") {
		t.Fatalf("应该弹系统的提示框：%q", s)
	}
	if popped() != "" {
		t.Fatal("上一个还没回答，不应该再弹")
	}
	localDo(b, "GET", "/api/state?v=1", "") // 打开了网页：系统的收掉，由网页接着提醒，不算点了"稍后"
	b.upd.closeAsk()
	if b.upd.mu.Lock(); b.upd.asking != nil {
		t.Fatal("打开网页后应该收掉系统的提示框")
	}
	b.upd.mu.Unlock()
	if !b.updateState().Urge {
		t.Fatal("网页应该接着提醒")
	}
	pageGoneNow()
	if popped() == "" {
		t.Fatal("网页关了，应该再弹系统的")
	}
	answer <- false // 稍后
	for i := 0; b.updateState().Urge; i++ {
		if i == 200 {
			t.Fatal("点了稍后，应该先不提醒")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if popped() != "" {
		t.Fatal("点了稍后，应该先不弹")
	}

	later := func() { // 过了 4 小时
		b.upd.mu.Lock()
		b.upd.urgeAt = time.Now().Add(-time.Second)
		b.upd.mu.Unlock()
	}
	later()
	if !b.updateState().Urge {
		t.Fatal("过了一阵应该再提醒")
	}
	if w := localDo(b, "POST", "/api/update/later", "{}"); w.Code != 200 || b.updateState().Urge {
		t.Fatalf("网页上点了稍后，应该先不提醒：%d", w.Code)
	}
}

// 新版本先只给管理员试：同事查不到、管理员的电脑也不往外说；对大家发布以后照常传。
func TestEarlyRelease(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	oldVersion, oldAdmin := version, libraryAdmin
	version = "0.3.0"
	t.Cleanup(func() { version, libraryAdmin = oldVersion, oldAdmin })
	mo, lin, src := newTestApp(t, "莫"), newTestApp(t, "小林"), newTestApp(t, "源头")
	libraryAdmin = mo.me().ID

	files := map[string][]byte{} // GitHub 上的文件
	publish := func(ver string) {
		for goos, data := range releaseTo(t, src, priv, ver) {
			files["/download/v"+ver+"/lan-video-review-"+goos+".zip"] = data
		}
		raw, _ := src.upd.cache.Manifest()
		files["/download/v"+ver+"/update.json"] = raw
	}
	publish("0.3.0")
	files["/latest/download/update.json"] = files["/download/v0.3.0/update.json"]
	publish("0.3.1")
	files["/releases.atom"] = []byte(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>tag:github.com,2008:Repository/1/v0.3.1</id></entry><entry><id>tag:github.com,2008:Repository/1/v0.3.0</id></entry></feed>`)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if data, ok := files[r.URL.Path]; ok {
			w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(hub.Close)
	t.Setenv("LANFRAME_UPDATE_BASE", hub.URL)
	mo.upd.github, lin.upd.github = http.DefaultClient, http.DefaultClient
	check := func(a *App) updateState {
		a.checkUpdate(updateKick{github: true, manual: true})
		return a.updateState()
	}

	feed := files["/releases.atom"]
	delete(files, "/releases.atom")
	if st := check(mo); st.Error == "" || st.Ready {
		t.Fatalf("查不到测试版时要说出来，不能说已是最新：%+v", st)
	}
	files["/releases.atom"] = feed
	if st := check(mo); st.Latest != "0.3.1" || !st.Ready || !st.Early || st.Error != "" {
		t.Fatalf("管理员应该收到还没发布的 0.3.1：%+v", st)
	}
	if st := check(lin); st.Latest != "" || st.Ready {
		t.Fatalf("同事不该知道：%+v", st)
	}
	srv := httptest.NewServer(mo.routes())
	t.Cleanup(srv.Close)
	get := func(path string) (int, string) {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	quiet := func(when string) {
		t.Helper()
		if v := mo.offered(); v != "" {
			t.Errorf("%s：不能告诉同事有 %s", when, v)
		}
		for _, p := range []string{"/peer/update", "/peer/update/lan-video-review-plan9.zip", "/download/lan-video-review-plan9.zip"} {
			if code, _ := get(p); code != http.StatusNotFound {
				t.Errorf("%s：%s 不能给，回了 %d", when, p, code)
			}
		}
	}
	quiet("下载好以后")
	mo.upd.public = "" // 换上新版本刚重启，还没查过 GitHub
	quiet("重启以后")
	version = "0.3.1"
	quiet("自己换上以后")
	version = "0.3.0"

	files["/latest/download/update.json"] = files["/download/v0.3.1/update.json"] // 对大家发布
	if st := check(mo); st.Early || mo.offered() != "0.3.1" {
		t.Errorf("发布以后照常告诉同事：%+v %q", st, mo.offered())
	}
	if code, _ := get("/peer/update"); code != http.StatusOK {
		t.Error("发布以后照常给", code)
	}
	if st := check(lin); st.Latest != "0.3.1" || !st.Ready || st.Early {
		t.Errorf("发布以后同事照常收到：%+v", st)
	}
}
