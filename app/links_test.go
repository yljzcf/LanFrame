package main

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestShortLinks(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	mo.port = 28380
	want := fileLink{FP: "fp1", Owner: lin.me().ID, Project: "演示 & 项目", Ref: "r1", Kind: "image"}
	if _, err := lin.askLink(context.Background(), want); err == nil {
		t.Fatal("共用的地址打不开时不给短的")
	}
	mo.sitePort.Store(80)
	code, err := lin.askLink(context.Background(), want)
	if err != nil || !reFileCode.MatchString(code) {
		t.Fatalf("%q %v", code, err)
	}
	if again, _ := lin.askLink(context.Background(), want); again != code {
		t.Error("同一个文件再分享一次，还是同一个链接")
	}
	if c, err := lin.askLink(context.Background(), fileLink{}); c != "" || err != nil {
		t.Errorf("邀请和资产只问打不打得开：%q %v", c, err)
	}
	if _, err := lin.askLink(context.Background(), fileLink{FP: "x", Kind: "exe"}); err == nil {
		t.Error("内容不对的不收")
	}

	const user = "192.168.7.21"
	id := fakeID()
	mo.peers.seen(id, "同事", user+":28381")
	mo.lib.with(id, func(p *libPeer) { p.seen = true })
	open := func(path, from string) string { return visit(mo, "GET", path, from).Header().Get("Location") }
	check := func(to, base string) {
		t.Helper()
		rest, ok := strings.CutPrefix(to, base+"#")
		q, _ := url.ParseQuery(rest)
		if !ok || q.Get("v") != "fp1" || q.Get("o") != want.Owner || q.Get("n") != want.Project || q.Get("p") != "r1" || q.Get("k") != "image" || q.Get("u") != "小林" {
			t.Errorf("转到 %q", to)
		}
	}
	check(open("/"+strings.ToUpper(code), user), "http://localhost:28381/")
	check(open("/"+code, phone), "http://MOREnMO.local:28380/")
	mo.links = linkBook{} // 重开程序
	check(open("/"+code, user), "http://localhost:28381/")
	if to := open("/ab12", user); to != "http://localhost:28381/#/c/AB12" {
		t.Error(to)
	}
	if to := open("/ab12", phone); to != "/#/c/AB12" {
		t.Error(to)
	}
	for _, bad := range []string{"/zzzzzz", "/wp-login.php", "/a"} {
		if to := open(bad, user); to != "/" {
			t.Errorf("%s 转到 %q", bad, to)
		}
	}
	for from, to := range map[string]string{user: "http://localhost:28381/", phone: "http://MOREnMO.local:28380/"} {
		w := visit(mo, "GET", "/j", from)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `data-to="`+to+`"`) || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("邀请：%d %s", w.Code, w.Body.String())
		}
	}
	for path, has := range map[string]string{"/rate": "<", "/favicon.png": "PNG", "/static/join.js": "joinTarget"} { // 原来的地址不受影响
		if w := visit(mo, "GET", path, phone); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), has) {
			t.Errorf("%s：%d", path, w.Code)
		}
	}
	if data, err := os.ReadFile(mo.linksPath()); err != nil || strings.Count(string(data), `"v"`) != 1 {
		t.Errorf("%v %s", err, data)
	}
}
