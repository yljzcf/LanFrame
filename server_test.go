package main

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lanreview/internal/store"
)

// 检查接口的几道防线：本机接口拒绝其他网站发来的修改请求，/peer/ 拒绝浏览器，局域网访问不了本机接口。
func TestRequestGuards(t *testing.T) {
	a := newTestApp(t, "A")
	rescan := "/api/p/" + a.pj().id + "/rescan"
	h := a.routes()
	sameOrigin := map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://localhost:28380"}
	cases := []struct {
		name, method, path, remote string
		header                     map[string]string
		want                       int
	}{
		{"本机网页的修改请求", "POST", rescan, "127.0.0.1:50000", sameOrigin, 200},
		{"其他网站借浏览器发的修改请求", "POST", rescan, "127.0.0.1:50000",
			map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 403},
		{"其他网站，浏览器只带了 Origin", "POST", rescan, "127.0.0.1:50000",
			map[string]string{"Origin": "https://evil.example"}, 403},
		{"局域网访问本机接口", "POST", rescan, "192.168.1.20:50000", nil, 403},
		{"其他电脑上的程序", "GET", "/peer/info", "192.168.1.20:50000", nil, 200},
		{"浏览器访问 /peer/（比如 DNS 重绑定）", "GET", "/peer/info", "127.0.0.1:50000", sameOrigin, 403},
		{"浏览器访问 /peer/ 下的视频", "GET", "/peer/videos", "192.168.1.20:50000",
			map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"不存在的项目", "POST", "/api/p/0000000000000000/rescan", "127.0.0.1:50000", sameOrigin, 404},
		{"favicon", "GET", "/favicon.png", "127.0.0.1:50000", nil, 200},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "http://localhost:28380"+c.path, nil)
		r.RemoteAddr = c.remote
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s：%s %s 返回 %d，应该是 %d（%s）", c.name, c.method, c.path, w.Code, c.want, w.Body.String())
		}
	}
}

func TestFavicon(t *testing.T) {
	w := httptest.NewRecorder()
	favicon(w, httptest.NewRequest(http.MethodGet, "/favicon.png", nil))
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type 是 %q", ct)
	}
	if _, err := png.Decode(bytes.NewReader(w.Body.Bytes())); err != nil {
		t.Fatal(err)
	}
}

// @ 的人：不是设备 ID 的拒绝，重复的和自己去掉。
func TestCheckContentMentions(t *testing.T) {
	me, other := mustIdentity(t), mustIdentity(t)
	c := store.Content{Text: "@B @B @我", Mentions: []string{other.ID, other.ID, me.ID}}
	if err := checkContent(nil, &c, me.ID); err != nil {
		t.Fatal(err)
	}
	if len(c.Mentions) != 1 || c.Mentions[0] != other.ID {
		t.Fatalf("去重以后应该只剩 B：%v", c.Mentions)
	}
	bad := store.Content{Text: "@x", Mentions: []string{"x"}}
	if checkContent(nil, &bad, me.ID) == nil {
		t.Fatal("不是设备 ID 的应该拒绝")
	}
}

func mustIdentity(t *testing.T) *store.Identity {
	t.Helper()
	id, err := store.LoadIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// 同事点分享链接时看到的引导页：来源电脑上开着审片程序的话，页面带上那个程序的端口，网页直接跳过去。
func TestGuideAppPort(t *testing.T) {
	a, err := newApp(t.TempDir(), 28380)
	if err != nil {
		t.Fatal(err)
	}
	a.peers.seen("peer-b", "测试B", "192.168.1.20:28381")
	h := a.routes()
	get := func(remote string) string {
		r := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:28380/", nil)
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s 打开引导页返回 %d", remote, w.Code)
		}
		return w.Body.String()
	}
	if body := get("192.168.1.20:50000"); !strings.Contains(body, `data-app-port="28381"`) {
		t.Errorf("开着程序的同事打开时，页面里应该是他程序的端口：\n%s", body)
	}
	if body := get("192.168.1.30:50000"); !strings.Contains(body, `data-app-port="0"`) {
		t.Errorf("没发现过程序的电脑打开时，端口应该是 0：\n%s", body)
	}
	if addrs := a.lanAddrs(); len(addrs) > 0 {
		if body := get(addrs[0] + ":50000"); !strings.Contains(body, `data-app-port="28380"`) {
			t.Errorf("用局域网地址打开自己时，应该跳回本机程序：\n%s", body)
		}
	}
}

func TestGuidePackages(t *testing.T) {
	files := []downloadFile{
		{Name: "lan-video-review-0.7.10-mac.zip"},
		{Name: "lan-video-review-mac.zip"},
		{Name: "lan-video-review-0.7.9-mac.zip"},
		{Name: "lan-video-review-windows.exe"},
		{Name: "lan-video-review-other-windows.exe"},
	}
	if got := selectPackage(files, "mac.zip"); got.Version != "0.7.10" || got.Name != files[0].Name {
		t.Fatalf("应选用数字版本更高的 Mac 包 %+v", got)
	}
	if got := selectPackage(files, "windows.exe"); got.Name != files[3].Name || got.Version != "" {
		t.Fatalf("应兼容旧版 Windows 包 %+v", got)
	}
	if got := selectPackage(files[:1], "windows.exe"); got.Name != "" {
		t.Fatalf("不应跨系统推荐安装包 %+v", got)
	}
	var page bytes.Buffer
	err := guideTmpl.Execute(&page, map[string]any{"Name": "<b>小甲</b>", "Mac": selectPackage(files, "mac.zip"), "Windows": guidePackage{}, "AppPort": 0, "Port": defaultPort})
	if err != nil {
		t.Fatal(err)
	}
	html := page.String()
	if strings.Contains(html, "<b>小甲</b>") || !strings.Contains(html, `href="/download/lan-video-review-0.7.10-mac.zip"`) || !strings.Contains(html, "打开 GitHub 发布页") || !strings.Contains(html, "windows.exe") || !strings.Contains(html, "https://github.com/yljzcf/LanFrame/releases/latest") {
		t.Fatal("安装包或缺包回退有误")
	}
}

func TestGuideStatus(t *testing.T) {
	a := newTestApp(t, "甲")
	h := a.routes()
	check := func(ip, want string) {
		t.Helper()
		req := httptest.NewRequest("GET", "http://192.168.1.10:28380/guide/status", nil)
		req.RemoteAddr = ip + ":50000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(w.Body.String()) != want {
			t.Fatalf("分享页只应获知来源电脑的应用端口 %d %s", w.Code, w.Body.String())
		}
	}
	check("192.168.1.20", `{"port":0}`)
	a.peers.seen("peer-b", "测试B", "192.168.1.20:28381")
	check("192.168.1.20", `{"port":28381}`)
	check("192.168.1.21", `{"port":0}`)
}
