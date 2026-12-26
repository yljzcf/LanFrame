package update

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// fakeGitHub 起一个假的 GitHub。client 直接连时，不管域名是什么都连到它那里，测试里不碰外网。
func fakeGitHub(t *testing.T, client *http.Client, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tr := client.Transport.(*proxyFirst).tr
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" {
			addr = srv.Listener.Addr().String()
		}
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	t.Cleanup(tr.CloseIdleConnections)
}

func noProxy(*url.URL) *url.URL { return nil }

// noEnvProxy 去掉环境变量里的代理，跑测试的电脑上可能设着。
func noEnvProxy(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		t.Setenv(k, "")
	}
}

func get(t *testing.T, c *http.Client, url string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	data, err := Get(ctx, c, url, 1<<10)
	return string(data), err
}

// 从 GitHub 下载：系统里设了代理就走代理；代理没开着、收下连接却没有回应时，直接再连一次，而且不会每次都重新等它。
func TestGitHubProxy(t *testing.T) {
	noEnvProxy(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "代理 "+r.URL.String()) // 发给代理的请求里是完整的网址
	}))
	defer proxy.Close()
	to := proxy.Listener.Addr().String()
	asked := 0
	c := GitHubClient(func(u *url.URL) *url.URL {
		asked++
		return &url.URL{Scheme: "http", Host: to}
	})
	fakeGitHub(t, c, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "直连") })
	if got, err := get(t, c, "http://github.test/a"); got != "代理 http://github.test/a" {
		t.Fatalf("应该走系统里设的代理：%q %v", got, err)
	}
	if got, err := get(t, c, "http://127.0.0.1:1/a"); err == nil {
		t.Fatalf("本机的地址不应该走代理：%q", got)
	}

	// 代理软件退出了，系统里的设置还留着
	proxy.Close()
	asked = 0
	for range 2 {
		if got, err := get(t, c, "http://github.test/a"); got != "直连" {
			t.Fatalf("代理连不上时应该直接连：%q %v", got, err)
		}
	}
	if asked != 1 {
		t.Fatalf("刚发现代理走不通，接下来不应该又去试它，实际问了 %d 次", asked)
	}
	c.Transport.(*proxyFirst).until = time.Time{} // 过了一阵
	if get(t, c, "http://github.test/a"); asked != 2 {
		t.Fatal("过一阵应该再试代理，它可能又开了")
	}

	// 收下连接，但一直没有回应
	hang, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hang.Close()
	to = hang.Addr().String()
	pf := c.Transport.(*proxyFirst)
	pf.until, pf.wait = time.Time{}, 200*time.Millisecond
	start := time.Now()
	if got, err := get(t, c, "http://github.test/a"); got != "直连" || time.Since(start) > 5*time.Second {
		t.Fatalf("代理没有回应时不应该一直等，要直接连：%q %v，用了 %v", got, err, time.Since(start))
	}
}

// 下载时间比等代理回应的时间长也没关系，不会下到一半被掐断。
func TestGitHubProxySlowBody(t *testing.T) {
	noEnvProxy(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		time.Sleep(400 * time.Millisecond)
		io.WriteString(w, "下完了")
	}))
	defer proxy.Close()
	c := GitHubClient(func(*url.URL) *url.URL { return &url.URL{Scheme: "http", Host: proxy.Listener.Addr().String()} })
	c.Transport.(*proxyFirst).wait = 150 * time.Millisecond
	if got, err := get(t, c, "http://github.test/a"); got != "下完了" {
		t.Fatalf("开始下载以后不应该再计时：%q %v", got, err)
	}
}

// 真的 GitHub 是 https：经过代理时先用 CONNECT 打通，代理打不通就直接连。
func TestGitHubProxyHTTPS(t *testing.T) {
	noEnvProxy(t)
	github := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "新版本") }))
	defer github.Close()
	var connects atomic.Int32
	refuse := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connects.Add(1)
		if r.Method != http.MethodConnect || r.Host != "example.com:443" || refuse {
			http.Error(w, "", http.StatusBadGateway) // 代理软件开着，但它选的线路断了
			return
		}
		out, err := net.Dial("tcp", github.Listener.Addr().String())
		if err != nil {
			return
		}
		defer out.Close()
		w.WriteHeader(http.StatusOK)
		in, buf, _ := w.(http.Hijacker).Hijack()
		defer in.Close()
		go io.Copy(out, buf)
		io.Copy(in, out)
	}))
	defer proxy.Close()
	c := GitHubClient(func(*url.URL) *url.URL { return &url.URL{Scheme: "http", Host: proxy.Listener.Addr().String()} })
	fakeGitHub(t, c, nil)
	tr := c.Transport.(*proxyFirst).tr
	dial := tr.DialContext
	var direct atomic.Int32
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "example.com:443" {
			direct.Add(1)
			addr = github.Listener.Addr().String()
		}
		return dial(ctx, network, addr)
	}
	tr.TLSClientConfig = github.Client().Transport.(*http.Transport).TLSClientConfig.Clone() // 测试证书是发给 example.com 的
	if got, err := get(t, c, "https://example.com/x"); got != "新版本" || connects.Load() != 1 || direct.Load() != 0 {
		t.Fatalf("应该经过代理连上：%q %v，代理 %d 次，直连 %d 次", got, err, connects.Load(), direct.Load())
	}
	tr.CloseIdleConnections()
	refuse = true
	if got, err := get(t, c, "https://example.com/x"); got != "新版本" || direct.Load() != 1 {
		t.Fatalf("代理打不通时应该直接连：%q %v，直连 %d 次", got, err, direct.Load())
	}
}

// 环境变量里设了代理就听它的，包括 NO_PROXY 里写的不走代理；没设才看系统设置。
func TestGitHubProxyFromEnv(t *testing.T) {
	noEnvProxy(t)
	old := envProxy
	t.Cleanup(func() { envProxy = old })
	env := &url.URL{Scheme: "http", Host: "env:1"}
	envProxy = func(*http.Request) (*url.URL, error) { return env, nil }
	system := &url.URL{Scheme: "http", Host: "system:1"}
	pf := &proxyFirst{system: func(*url.URL) *url.URL { return system }}
	target := &url.URL{Scheme: "https", Host: "github.com"}

	if p := pf.proxy(target); p != system {
		t.Fatalf("环境变量没设，应该用系统设置：%v", p)
	}
	os.Setenv("HTTP_PROXY", "http://env:1")
	if p := pf.proxy(target); p != system {
		t.Fatalf("只设了访问 http 网站的代理，https 还是用系统设置：%v", p)
	}
	os.Setenv("https_proxy", "http://env:1")
	if p := pf.proxy(target); p != env {
		t.Fatalf("应该用环境变量里的：%v", p)
	}
	env = nil
	if p := pf.proxy(target); p != nil {
		t.Fatalf("NO_PROXY 里写了不走代理，不应该又用系统设置里的：%v", p)
	}
	envProxy = func(*http.Request) (*url.URL, error) { return nil, errors.New("写错了") }
	if p := pf.proxy(target); p != system {
		t.Fatalf("环境变量写错了，应该用系统设置：%v", p)
	}
}

// GitHub 会转到它存文件的地方，跟着走；转到本机、局域网里的地址不跟。
func TestGitHubRedirect(t *testing.T) {
	noEnvProxy(t)
	var hits atomic.Int32
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer inside.Close()
	c := GitHubClient(noProxy)
	to := "http://files.test/b"
	fakeGitHub(t, c, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "files.test" {
			io.WriteString(w, "文件")
			return
		}
		http.Redirect(w, r, to, http.StatusFound)
	})
	if got, err := get(t, c, "http://github.test/a"); got != "文件" {
		t.Fatalf("应该跟着转到存文件的地方：%q %v", got, err)
	}
	for _, to = range []string{inside.URL, "http://localhost:1/", "http://192.168.1.1/reboot", "http://nas/", "http://github.test/again"} {
		if got, err := get(t, c, "http://github.test/a"); err == nil || !Offline(err) {
			t.Errorf("转到 %s 应该失败：%q %v", to, got, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("不应该向本机发请求")
	}

	safe, plain := httptest.NewRequest("GET", "https://github.com/a", nil), httptest.NewRequest("GET", "http://files.test/b", nil)
	if checkRedirect(plain, []*http.Request{safe}) == nil {
		t.Error("不应该从加密的转到不加密的地址")
	}
}

func TestLocalHost(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true, "10.1.2.3": true, "172.16.0.1": true, "192.168.1.5": true, "169.254.169.254": true, "0.0.0.0": true,
		"::1": true, "fe80::1%en0": true, "fd00::1": true, "::ffff:192.168.1.5": true, "224.0.0.1": true,
		"localhost": true, "LOCALHOST.": true, "a.localhost": true, "mac.local": true, "nas": true, "2130706433": true, "127.1": true, "": true,
		"github.com": false, "release-assets.githubusercontent.com": false, "140.82.112.3": false, "2606:4700::1": false,
		"198.18.0.7": false, // 代理软件给外网域名安排的地址
	} {
		if got := localHost(host); got != want {
			t.Errorf("%q：得到 %v，应该是 %v", host, got, want)
		}
	}
}

// 找同事要新版本：不走代理，对方让转到哪里都不跟。
func TestPeerClient(t *testing.T) {
	var hits atomic.Int32
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer inside.Close()
	peer := httptest.NewServer(http.RedirectHandler(inside.URL+"/api/update/apply", http.StatusFound))
	defer peer.Close()
	c := PeerClient()
	_, err := get(t, c, peer.URL+"/peer/update")
	var status StatusError
	if !errors.As(err, &status) || status != http.StatusFound || hits.Load() != 0 {
		t.Fatalf("不应该跟着同事的地址跳转：%v，被转到的地方收到 %d 个请求", err, hits.Load())
	}
	if c.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("代理连不到局域网里的同事，不应该走代理")
	}
}

// SOCKS 代理也能用：很多代理软件只在系统里设这一项。
func TestGitHubSOCKS(t *testing.T) {
	noEnvProxy(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSOCKS(conn)
		}
	}()
	c := GitHubClient(func(*url.URL) *url.URL { return &url.URL{Scheme: "socks5", Host: ln.Addr().String()} })
	fakeGitHub(t, c, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "直连") })
	if got, err := get(t, c, "http://github.test/a"); got != "SOCKS github.test" {
		t.Fatalf("应该走 SOCKS 代理：%q %v", got, err)
	}
}

// serveSOCKS 是最简单的 SOCKS5：不用登录，不管要连哪里都自己回应一句话。
func serveSOCKS(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	head := make([]byte, 2)
	io.ReadFull(r, head)
	io.CopyN(io.Discard, r, int64(head[1]))
	conn.Write([]byte{5, 0})
	req := make([]byte, 5) // 版本、命令、保留、地址类型（3 是域名）、域名长度
	io.ReadFull(r, req)
	host := make([]byte, int(req[4])+2)
	io.ReadFull(r, host)
	conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	if _, err := http.ReadRequest(r); err != nil {
		return
	}
	body := "SOCKS " + string(host[:len(host)-2])
	io.WriteString(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n"+body)
}
