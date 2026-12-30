package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"lanreview/internal/library"
)

func visit(a *App, method, target, from string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://moreandmo.local"+target, nil)
	r.RemoteAddr = from + ":50000"
	w := httptest.NewRecorder()
	a.siteRoutes().ServeHTTP(w, r)
	return w
}

const phone = "192.168.7.77"

func TestSiteIsReadOnly(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	got := ok(t, lin, "assets", person("林晚", obj{"headFront": []any{stagePic(t, lin, red, "a.png")}, "mood": []any{stagePic(t, lin, blue, "b.png")}}))
	id := got["id"]
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, lin, "clean/"+id, obj{"on": true, "reason": "不用了"})
	settleLibs(all...)
	if w := visit(mo, "GET", "/", phone); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "lib-main.js") || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("手机打开：%d", w.Code)
	}
	w := visit(mo, "GET", "/api/library", phone)
	var v libraryView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || !v.Readonly || len(v.Assets) != 1 || v.Assets[0].OwnerName != "小林" || v.Assets[0].Cleaned.Reason != "不用了" {
		t.Fatalf("%v %s", err, w.Body.String())
	}
	for _, secret := range []string{mo.me().ID, lin.me().ID, mo.config().LibraryDir + "x", "\"canEdit\":true", "\"mine\":true"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Errorf("不该给来访的人看到 %q", secret)
		}
	}
	_, files := mo.lib.now()
	if strings.Contains(w.Body.String(), files.Root()) {
		t.Error("不该给来访的人看到文件夹在哪")
	}
	hash := v.Looks[0].Files["headFront"][0]
	if w := visit(mo, "GET", "/api/library/file/"+hash.Hash, phone); !bytes.Equal(w.Body.Bytes(), red) {
		t.Error("看不了原图")
	}
	if w := visit(mo, "GET", "/api/library/thumb/"+hash.Thumb, phone); w.Code != http.StatusOK {
		t.Error("看不了小图")
	}
	// 这里没有任何能改东西、看设置的接口
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/library/assets"}, {"POST", "/api/library/purge/" + id}, {"POST", "/api/library/key/export"}, {"POST", "/api/library/stage"}, {"POST", "/api/setup"},
		{"GET", "/api/library/log"}, {"GET", "/api/library/storage"}, {"GET", "/api/library/notify"}, {"GET", "/api/state"}, {"GET", "/api/fs"}, {"GET", "/peer/info"}, {"GET", "/peer/library/records"},
	} {
		if w := visit(mo, c.method, c.path, phone); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s：%d", c.method, c.path, w.Code)
		}
	}
}

func TestSiteDownload(t *testing.T) {
	mo := libTeam(t, "莫")[0]
	id := ok(t, mo, "assets", person("林/晚 1", obj{"headFront": []any{stagePic(t, mo, red, "a.png")}, "mood": []any{stagePic(t, mo, blue, "b.png")}}))["id"]
	if w := visit(mo, "GET", "/api/library/download/"+id, phone); w.Code != http.StatusOK && w.Code != http.StatusServiceUnavailable {
		t.Errorf("%d", w.Code)
	}
	mo.libraryWork()
	w := visit(mo, "GET", "/api/library/download/"+id, phone)
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Disposition"), "%E6%9E%97_%E6%99%9A%201.zip") {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Content-Disposition"))
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
		in, _ := f.Open()
		b, _ := io.ReadAll(in)
		if want := map[bool][]byte{true: red, false: blue}[strings.Contains(f.Name, "头部")]; !bytes.Equal(b, want) {
			t.Errorf("%s 的内容不对", f.Name)
		}
	}
	if !slices.Equal(names, []string{"林_晚 1/日常/头部正视图.png", "林_晚 1/日常/氛围图.png"}) {
		t.Errorf("%v", names)
	}
	mo.commitMark(t, library.KindPurge, id)
	if w := visit(mo, "GET", "/api/library/download/"+id, phone); w.Code != http.StatusNotFound {
		t.Errorf("清理掉的：%d", w.Code)
	}
}

// 装了新程序的人转到自己的程序；旧版本没有资产库，不能转过去。
func TestSiteSendsUsersToTheirOwnProgram(t *testing.T) {
	mo := libTeam(t, "莫")[0]
	for ip, seen := range map[string]bool{"192.168.7.21": true, "192.168.7.22": false} {
		id := fakeID()
		mo.peers.seen(id, "同事", ip+":28380")
		if seen {
			mo.lib.with(id, func(p *libPeer) { p.seen = true })
		}
		w := visit(mo, "GET", "/", ip)
		if to := w.Header().Get("Location"); (to == "http://localhost:28380/") != seen || (w.Code == http.StatusFound) != seen {
			t.Errorf("%s：%d %s", ip, w.Code, to)
		}
	}
	if w := visit(mo, "GET", "/?view=1", "192.168.7.21"); w.Code != http.StatusOK {
		t.Error("想看只读的也要能看")
	}
	mo.port = 28380
	if to := visit(mo, "GET", "/install", phone).Header().Get("Location"); to != "http://moreandmo.local:28380/" {
		t.Error(to)
	}
}

func TestParsePorts(t *testing.T) {
	if got, err := parsePorts("80, 8787"); err != nil || !slices.Equal(got, []int{80, 8787}) {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"", "x", "0", "70000", "80,"} {
		if _, err := parsePorts(bad); err == nil {
			t.Errorf("%q 不该能用", bad)
		}
	}
}
