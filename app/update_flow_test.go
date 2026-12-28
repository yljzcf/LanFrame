package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"lanreview/internal/store"
	"lanreview/internal/update"
)

// newUpdateTest 是一台正在运行 0.3.0、缓存里已经下好 0.3.1 的电脑。不连真的 GitHub，也不会真的去换程序。
func newUpdateTest(t *testing.T) (a *App, pkgs map[string][]byte) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(update.SetPublicKey(pub))
	old := version
	version = "0.3.0"
	t.Cleanup(func() { version = old })
	t.Setenv("LANFRAME_UPDATE_BASE", "http://127.0.0.1:1")
	a = newTestApp(t, "测试")
	a.upd.replace = func(string, []string, time.Duration) error {
		t.Error("不应该走到换程序这一步")
		return errors.New("测试里不换")
	}
	return a, releaseTo(t, a, priv, "0.3.1")
}

// meet 记下一台在线的电脑，运行的版本是 ver，互通版本是 proto。
func meet(t *testing.T, a *App, name, ver string, proto int) (id string) {
	t.Helper()
	he, _, err := store.LoadIdentity(t.TempDir()) // 要用真的设备 ID，编的会被拒绝
	if err != nil {
		t.Fatal(err)
	}
	a.peers.seen(he.ID, name, "192.168.1.20:1")
	a.peers.update(he.ID, func(p *Device) { p.Version, p.Proto = ver, proto })
	return he.ID
}

// 换上新版本之前要再核对一次安装包。坏了的删掉重下，下好以后就能换了，不用用户自己去删文件。
func TestApplyVerifiesPackage(t *testing.T) {
	b, pkgs := newUpdateTest(t)
	a := newTestApp(t, "有好的安装包")
	raw, m := b.upd.cache.Manifest()
	a.upd.cache.Put(raw, m)
	for goos, data := range pkgs {
		p, _, _ := a.upd.cache.Path(goos)
		os.WriteFile(p, data, 0o644)
	}
	srv := httptest.NewServer(a.routes())
	defer srv.Close()
	b.peers.seen(a.me().ID, "小王", srv.Listener.Addr().String())
	b.syncPeer(b.peers.Snapshot()[0])

	// 断电后常见的样子：大小对，内容全是 0
	bad, f, _ := b.upd.cache.Path(runtime.GOOS)
	os.WriteFile(bad, make([]byte, f.Size), 0o644)
	if !b.updateState().Ready {
		t.Fatal("只看大小时以为已经下好了")
	}
	w := localDo(b, "POST", "/api/update/apply", "{}")
	if w.Code != http.StatusBadRequest || strings.TrimSpace(w.Body.String()) != "安装包损坏了，正在重新下载，好了再点一次更新" {
		t.Fatalf("应该说明安装包坏了：%d %s", w.Code, w.Body)
	}
	if st := b.updateState(); st.Ready || st.Applying {
		t.Fatalf("坏的应该删掉，不再说已经下好了：%+v", st)
	}
	if !b.upd.pending.manual {
		t.Fatal("应该马上重新下载")
	}
	b.checkUpdate(b.upd.pending)
	if data, _ := os.ReadFile(bad); !b.updateState().Ready || string(data) != string(pkgs[runtime.GOOS]) {
		t.Fatal("应该重新下载好了")
	}
	replaced := ""
	b.upd.replace = func(pkg string, args []string, watch time.Duration) error {
		replaced = pkg
		if want := []string{"-child", "-restart", "-no-browser", "-port", "0", "-data", b.dataDir, "-no-tray"}; !slices.Equal(args, want) {
			t.Errorf("启动新版本的参数是 %q", args)
		}
		return errors.New("测试里不换")
	}
	if localDo(b, "POST", "/api/update/apply", "{}"); replaced != bad {
		t.Fatalf("安装包是好的，应该换上它，实际换的是 %q", replaced)
	}

	// 启动后、点“检查”时也会核对，不用等用户点更新才发现
	os.WriteFile(bad, make([]byte, f.Size), 0o644)
	b.upd.verify()
	if b.updateState().Ready {
		t.Fatal("坏的应该查出来")
	}
}

// 新版本在这台电脑上打不开：换回旧版本，说明原因，不再反复提醒更新到它；用户点“检查”以后可以再试。
func TestBrokenUpdate(t *testing.T) {
	a, _ := newUpdateTest(t)
	meet(t, a, "小王", "0.3.1", protocol)
	if !a.updateState().Urge {
		t.Fatal("小王更新了，应该提醒")
	}
	a.upd.replace = func(string, []string, time.Duration) error { return update.ErrBroken }
	w := localDo(a, "POST", "/api/update/apply", "{}")
	if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusBadRequest || got != "新版本 0.3.1 在这台电脑上打不开，已经换回 0.3.0，照常能用" {
		t.Fatalf("应该说明打不开、已经换回来：%d %s", w.Code, got)
	}
	a.checkUpdate(updateKick{}) // 定时的检查不能把原因冲掉
	st := a.updateState()
	if st.Applying || !st.Ready || st.Urge || !strings.Contains(st.Blocked, "打不开") || st.Download == "" {
		t.Fatalf("应该说明不能换上的原因，不再弹窗提醒：%+v", st)
	}
	a.checkUpdate(updateKick{manual: true})
	if st := a.updateState(); strings.Contains(st.Blocked, "打不开") || !st.Urge {
		t.Fatalf("点了检查，应该可以再试：%+v", st)
	}

	a.upd.replace = func(string, []string, time.Duration) error { return update.ErrStuck }
	if w := localDo(a, "POST", "/api/update/apply", "{}"); !strings.Contains(w.Body.String(), "0.3.0 也没能放回原来的位置") || !strings.Contains(w.Body.String(), "重新下载安装包") {
		t.Fatalf("没能换回来，应该说明怎么办：%s", w.Body)
	}
	if a.updateState().Applying {
		t.Fatal("失败以后不应该还显示正在更新")
	}
}

// 安装包下好就被删掉（多半是杀毒软件）：两次以后不再下载，说明原因；用户点“检查”以后再试。
func TestPackageKeepsVanishing(t *testing.T) {
	a, pkgs := newUpdateTest(t)
	mine, f, _ := a.upd.cache.Path(runtime.GOOS)
	os.Remove(mine)
	var hits atomic.Int32
	early := false // 还没改成正式的名字就被删了
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path.Base(r.URL.Path) != f.Name {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		data := pkgs[runtime.GOOS]
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data[:4])
		w.(http.Flusher).Flush()
		for i := 0; early && i < 200; i++ {
			if os.Remove(mine+".part") == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		w.Write(data[4:])
	}))
	defer srv.Close()
	t.Setenv("LANFRAME_UPDATE_BASE", srv.URL)

	for _, early = range []bool{false, true} {
		hits.Store(0)
		a.upd.startOver()
		for range 5 { // 每分钟看一次有没有要接着下的
			if len(a.upd.unfinished()) > 0 {
				a.checkUpdate(updateKick{})
			}
			os.Remove(mine)
		}
		if hits.Load() != 2 {
			t.Fatalf("early=%v：下好又不见了两次就应该停下，实际下载了 %d 次", early, hits.Load())
		}
		st := a.updateState()
		if st.Ready || !strings.Contains(st.Error, "杀毒软件") || !strings.Contains(st.Error, "“检查”") {
			t.Fatalf("early=%v：应该说明安装包可能被杀毒软件删了、怎么办：%+v", early, st)
		}
	}
	early = false
	a.checkUpdate(updateKick{manual: true})
	if st := a.updateState(); hits.Load() != 3 || !st.Ready || st.Error != "" {
		t.Fatalf("点了检查，应该再下载一次：%+v", st)
	}
}

// 在线的同事换了新的互通版本：提醒更新，但“稍后”照样有效，程序也照样能用。
func TestMustUpdate(t *testing.T) {
	a, pkgs := newUpdateTest(t)
	mine, _, _ := a.upd.cache.Path(runtime.GOOS)
	os.Remove(mine)
	id := meet(t, a, "", "0.3.1", protocol+1) // 还没起名
	if a.updateState().Must {
		t.Fatal("新版本还没下载好，更新不了，先不说必须更新")
	}
	os.WriteFile(mine, pkgs[runtime.GOOS], 0o644)
	if st := a.updateState(); !st.Must || !st.Urge {
		t.Fatalf("没法和他同步了，应该提醒更新：%+v", st)
	}

	msgs := make(chan string, 1)
	a.upd.ask = func(ctx context.Context, title, msg, ok, later string) bool {
		msgs <- msg + "|" + ok + "|" + later
		return false
	}
	a.upd.pageAt = time.Now().Add(-pageGone - time.Second)
	a.remindUpdate()
	if msg := <-msgs; !strings.HasPrefix(msg, "有同事用的是新版本，更新后才能继续和同事同步。先不更新也能用") || !strings.HasSuffix(msg, "|更新|稍后") {
		t.Fatalf("系统弹窗应该说清楚更新后才能同步：%q", msg)
	}
	a.upd.closeAsk()
	if st := a.updateState(); st.Urge || !st.Must {
		t.Fatalf("点了稍后，先不弹窗，但还是要更新才能同步：%+v", st)
	}
	// 不更新也能用：看列表、写批注都不受影响
	if w := localPost(t, a, "/annotations", `{"video":{"fp":"0123456789abcdef0123456789abcdef","owner":"x","name":"a.mp4"},"content":{"text":"照常能写"}}`); w.Code != http.StatusOK {
		t.Fatalf("没更新时也应该能写批注：%d %s", w.Code, w.Body)
	}
	if w := localDo(a, "GET", "/api/state", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"must":true`) {
		t.Fatalf("状态里应该有 must：%d %s", w.Code, w.Body)
	}

	a.peers.update(id, func(p *Device) { p.LastSeen -= onlineTimeout.Milliseconds() + 1000 })
	if a.updateState().Must {
		t.Fatal("他下线了，现在没有人要等这台更新")
	}
	meet(t, a, "旧版本的人", "0.2.9", protocol-1)
	if a.updateState().Must {
		t.Fatal("对方的更旧，该更新的是他")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// 找同事要的走直接连的那一路，找 GitHub 的走代理那一路，不能弄混：代理连不到局域网，GitHub 不走代理可能连不上。
func TestUpdateClients(t *testing.T) {
	a, _ := newUpdateTest(t)
	t.Setenv("LANFRAME_UPDATE_BASE", "https://github.test/releases")
	for _, goos := range []string{runtime.GOOS, "plan9"} {
		p, _, _ := a.upd.cache.Path(goos)
		os.Remove(p)
	}
	// 小王有这台要的安装包，小李那里还有更新的版本
	a.peers.update(meet(t, a, "小王", "0.3.1", protocol), func(p *Device) { p.Update = "0.3.1" })
	a.peers.update(meet(t, a, "小李", "0.3.2", protocol), func(p *Device) { p.Update, p.Addr = "0.3.2", "192.168.1.21:1" })
	record := func(hosts *[]string) *http.Client {
		return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			*hosts = append(*hosts, r.URL.Host+" "+path.Base(r.URL.Path))
			return nil, errors.New("connection refused")
		})}
	}
	var lan, github []string
	a.upd.lan, a.upd.github = record(&lan), record(&github)
	a.checkUpdate(updateKick{github: true})
	if want := []string{"192.168.1.21:1 update", "192.168.1.20:1 lan-video-review-" + runtime.GOOS + ".zip"}; !slices.Equal(lan, want) {
		t.Errorf("直接连的应该是找同事要的清单和安装包：%q，应该是 %q", lan, want)
	}
	if want := []string{"github.test update.json", "github.test lan-video-review-" + runtime.GOOS + ".zip"}; !slices.Equal(github, want) {
		t.Errorf("走代理的应该是 GitHub 上的清单和安装包：%q，应该是 %q", github, want)
	}
}

// 给用户看的原因里不能有网址和英文。
func TestUpdateErrorText(t *testing.T) {
	refused := &url.Error{Op: "Get", URL: "http://192.168.1.5:28380/peer/update", Err: syscall.ECONNREFUSED}
	for want, err := range map[string]error{
		"连不上 小王":    refused,
		"小王 返回 503": update.StatusError(503),
		"刚下载好的文件不见了，可能被杀毒软件删除": fmt.Errorf("%w（rename x: no such file）", update.ErrVanished),
		"磁盘满了，没有保存。腾出空间后再试":    &os.PathError{Op: "write", Path: "/x/y.part", Err: syscall.ENOSPC},
		"更新清单的签名不对，可能是伪造的":     errors.New("更新清单的签名不对，可能是伪造的"),
		"没有成功，原因已写进日志，请稍后再试":   errors.New("something odd"),
	} {
		if got := sourceError("小王", err); got != want {
			t.Errorf("%v：给用户看的是 %q，应该是 %q", err, got, want)
		}
	}
	if got := sourceError(callPeer(Device{}), refused); got != "连不上 同事" {
		t.Errorf("没起名的同事也要有个叫法：%q", got)
	}
	a, _ := newUpdateTest(t)
	mine, _, _ := a.upd.cache.Path(runtime.GOOS)
	os.Remove(mine)
	a.checkUpdate(updateKick{github: true}) // 假的 GitHub 地址连不上
	if st := a.updateState(); st.Error != "新版本 0.3.1 下载失败：连不上 GitHub" {
		t.Errorf("给用户看的是 %q", st.Error)
	}
}
