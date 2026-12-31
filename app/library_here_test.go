package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lanreview/internal/store"
)

func home(a *App) string { return localDo(a, http.MethodGet, "/", "").Body.String() }

// 同事从没有资产库的版本（0.8.8 和更早）升级上来：第一次打开就有资产库，不用等谁开放，管理员没开机也一样；
// 项目当场挪好，先分配给他的资产自动存一份。
func TestUpgradeBringsLibrary(t *testing.T) {
	mo := libTeam(t, "莫")[0]
	base := t.TempDir()
	lin, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	lin.setNickname("小林")
	os.MkdirAll(filepath.Join(base, "星河"), 0o755)
	addNamed(t, lin, "码 星河 123456", "星河", filepath.Join(base, "星河"))
	lin = openAgain(t, lin)
	lin.settleHome()
	if got := lin.config().Projects[0].ShareDir; got != filepath.Join(base, "资产库", "内部审片", "星河") {
		t.Errorf("项目没有挪好：%s", got)
	}
	if n := lin.notice.text(); !strings.Contains(n, "已经挪进「资产库」") || !strings.Contains(n, "重新链接一次素材") {
		t.Errorf("要告诉他：%s", n)
	}
	if !strings.Contains(home(lin), "lib-main.js") {
		t.Error("首页是资产库")
	}
	id := addAsset(t, mo, "提前录好的", red)
	linkAll(t, mo, lin)
	settleLibs(mo, lin)
	ok(t, mo, "owner", obj{"ids": []string{id}, "owner": lin.me().ID})
	settleLibs(mo, lin)
	settleLibs(mo, lin)
	if v := view(t, lin).asset(id); v == nil || v.Local != "saved" || !v.CanEdit || v.OwnerName != "小林" {
		t.Errorf("分给小林的要自动存一份：%+v", v)
	}
}

// 两边的“设置”都用 /api/here：不影响正在看的项目，别的电脑读不到。
func TestHere(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	type here struct {
		Home, Version, OS string
		Me                struct{ ID, Code, Name string }
		Update            *updateState
	}
	get := func(a *App) (h here) {
		t.Helper()
		if err := json.Unmarshal(localDo(a, http.MethodGet, "/api/here", "").Body.Bytes(), &h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	for _, a := range all {
		if err := a.editConfig(func(c *Config) { c.LibraryDir = "/库" }); err != nil {
			t.Fatal(err)
		}
	}
	if h := get(mo); h.Home != "/库" || h.Version != version || h.Me.Name != "莫" || h.Me.Code != store.DeviceCode(mo.me().ID) || h.Update == nil {
		t.Errorf("管理员：%+v", h)
	}
	if h := get(lin); h.Home != "/库" || h.Me.Name != "小林" {
		t.Errorf("同事：%+v", h)
	}
	lin.viewing = "正在看的"
	if get(lin); lin.viewing != "正在看的" {
		t.Error("不该改正在看哪个项目")
	}
	r := httptest.NewRequest(http.MethodGet, "http://192.168.1.2:28380/api/here", nil)
	r.RemoteAddr = "192.168.1.9:5000"
	w := httptest.NewRecorder()
	if mo.routes().ServeHTTP(w, r); w.Code == http.StatusOK {
		t.Error("别的电脑不该读得到")
	}
}
