package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"lanreview/internal/store"
)

// signOpen 用 id 的身份写一份开放说明。
func signOpen(id *store.Identity, at int64) *libOpen {
	return &libOpen{At: at, Sig: id.SignBytes(openDomain, []byte(strconv.FormatInt(at, 10)))}
}

// nowOpen 让几台电脑都已经收到过开放的说明，管理员是另外一个人。
func nowOpen(t *testing.T, all ...*App) {
	t.Helper()
	admin, _, err := store.LoadIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	setVar(t, &libraryAdmin, admin.ID)
	for _, a := range all {
		if err := a.editConfig(func(c *Config) { c.LibraryOpen = signOpen(admin, 1) }); err != nil {
			t.Fatal(err)
		}
	}
}

func home(a *App) string { return localDo(a, http.MethodGet, "/", "").Body.String() }

// 从 0.8.7 升级上来、还没开放时，和以前一样；管理员开放以后，大家互相转告，下次启动再挪项目。
func TestLibraryStaysHiddenUntilOpened(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo := all[0]
	bases := map[*App]string{}
	users := []*App{}
	for _, n := range []string{"小林", "阿哲"} {
		base := t.TempDir()
		a, err := newApp(t.TempDir(), 0)
		if err != nil {
			t.Fatal(err)
		}
		a.setNickname(n)
		os.MkdirAll(filepath.Join(base, "星河"), 0o755)
		addNamed(t, a, "码 星河 123456", "星河", filepath.Join(base, "星河"))
		a = openAgain(t, a)
		bases[a] = base
		users = append(users, a)
	}
	lin, zhe := users[0], users[1]
	id := addAsset(t, mo, "提前录好的", red)
	linkAll(t, mo, lin)
	linkAll(t, lin, zhe) // 阿哲连不到管理员
	hidden := func(a *App) {
		t.Helper()
		a.settleHome()
		a.tryLibrary()
		if !strings.Contains(home(a), "资产与审片") || strings.Contains(home(a), "lib-main.js") {
			t.Error("还没开放时，首页要和以前一样")
		}
		if list, _ := os.ReadDir(bases[a]); a.config().LibraryDir != "" || len(list) != 1 || a.notice.text() != "" {
			t.Errorf("还没开放时，不能动文件夹：%v %s", list, a.notice.text())
		}
		if b := localDo(a, http.MethodGet, "/api/state", "").Body.String(); !strings.Contains(b, `"library":false`) {
			t.Error("左上角还不能切换")
		}
	}
	for range 2 {
		settleLibs(mo, lin, zhe)
		hidden(lin)
		hidden(zhe)
	}
	if !strings.Contains(home(mo), "lib-main.js") || view(t, mo).asset(id) == nil || view(t, mo).Opened {
		t.Error("管理员自己先能用")
	}
	if w := visit(mo, "GET", "/api/library", phone); w.Code != http.StatusOK {
		t.Error("只读网页的内容本身没有问题") // 端口在开放以前不开，见 siteLoop
	}
	// 别人编的不算
	deny(t, lin, "只有管理员", "launch", obj{})
	lin.heardOpen(signOpen(lin.me(), 5))
	lin.heardOpen(&libOpen{At: 6, Sig: signOpen(mo.me(), 5).Sig})
	lin.heardOpen(nil)
	hidden(lin)

	// 开放以前就能把资产分给同事，开放以后他的电脑自动存一份
	if v := view(t, mo); !slices.ContainsFunc(v.People, func(p personView) bool { return p.ID == lin.me().ID }) {
		t.Errorf("分配创建人时选不到同事：%v", v.People)
	}
	ok(t, mo, "owner", obj{"ids": []string{id}, "owner": lin.me().ID})

	ok(t, mo, "launch", obj{})
	ok(t, mo, "launch", obj{}) // 点两次没关系
	if !view(t, mo).Opened {
		t.Fatal("没有打开")
	}
	syncFrom(lin, mo)
	syncFrom(zhe, lin) // 由小林转告
	settleLibs(mo, lin, zhe)
	settleLibs(mo, lin, zhe)
	if v := view(t, lin).asset(id); v == nil || v.Local != "saved" || !v.CanEdit || v.OwnerName != "小林" {
		t.Errorf("分给小林的要自动存一份：%+v", v)
	}
	if v := view(t, zhe).asset(id); v == nil || v.Local == "saved" {
		t.Error("没分给阿哲，他不该自动存")
	}
	for _, a := range users {
		if !strings.Contains(home(a), "lib-main.js") || !a.opened() || view(t, a).asset(id) == nil {
			t.Errorf("%s 没有打开", a.config().Nickname)
		}
		old := filepath.Join(bases[a], "星河")
		if a.config().Projects[0].ShareDir != old {
			t.Error("正在用的时候不能挪项目")
		}
		if n := a.notice.text(); !strings.Contains(n, "资产库开放了") || !strings.Contains(n, "下次打开程序时") {
			t.Errorf("要告诉他：%s", n)
		}
		b := openAgain(t, a)
		b.settleHome()
		if got := b.config().Projects[0].ShareDir; got != filepath.Join(bases[a], "资产库", "内部审片", "星河") {
			t.Errorf("下次启动要挪好：%s", got)
		}
		if !strings.Contains(home(b), "lib-main.js") {
			t.Error("重启以后还是开放的")
		}
	}
}

// 两边的“设置”都用 /api/here：没开放时不提「资产库」文件夹，不影响正在看的项目，别的电脑读不到。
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
	if err := lin.editConfig(func(c *Config) { c.LibraryOpen = nil }); err != nil {
		t.Fatal(err)
	}
	if h := get(lin); h.Home != "" || h.Me.Name != "小林" {
		t.Errorf("还没开放的同事不该看到「资产库」文件夹：%+v", h)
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
