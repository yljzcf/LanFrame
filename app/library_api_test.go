package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lanreview/internal/library"
	"lanreview/internal/store"
)

// say 调一个接口，失败时返回原因。
func say(a *App, path string, body any) (string, []byte) {
	b, _ := json.Marshal(body)
	w := localDo(a, http.MethodPost, "/api/library/"+path, string(b))
	if w.Code != http.StatusOK {
		return strings.TrimSpace(w.Body.String()), nil
	}
	return "", w.Body.Bytes()
}

func ok(t *testing.T, a *App, path string, body any) map[string]string {
	t.Helper()
	why, data := say(a, path, body)
	if why != "" {
		t.Fatalf("%s：%s", path, why)
	}
	out := map[string]string{}
	json.Unmarshal(data, &out)
	return out
}

func deny(t *testing.T, a *App, want, path string, body any) {
	t.Helper()
	if why, _ := say(a, path, body); why == "" || !strings.Contains(why, want) {
		t.Errorf("%s 应该说「%s」：%q", path, want, why)
	}
}

func view(t *testing.T, a *App) *libraryView {
	t.Helper()
	w := localDo(a, http.MethodGet, "/api/library", "")
	var v libraryView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %v", w.Code, err)
	}
	return &v
}

func (v *libraryView) asset(id string) *assetView {
	for i := range v.Assets {
		if v.Assets[i].ID == id {
			return &v.Assets[i]
		}
	}
	return nil
}

func (v *libraryView) look(id string) *lookView {
	for i := range v.Looks {
		if v.Looks[i].ID == id {
			return &v.Looks[i]
		}
	}
	return nil
}

func stagePic(t *testing.T, a *App, pic []byte, name string) library.File {
	t.Helper()
	w := localDo(a, http.MethodPost, "/api/library/stage?kind=image&name="+name, string(pic))
	var f library.File
	if err := json.Unmarshal(w.Body.Bytes(), &f); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return f
}

type obj = map[string]any

func person(name string, files obj) obj {
	return obj{"name": name, "gender": "女", "style": "写实", "tags": []string{"主角", "主角", " "}, "look": obj{"files": files}}
}

func TestLibraryPages(t *testing.T) {
	a := libTeam(t, "莫")[0]
	head, mood := stagePic(t, a, red, "a.png"), stagePic(t, a, blue, "b.png")
	deny(t, a, "请填写资产名", "assets", person(" ", obj{"mood": []any{mood}}))
	deny(t, a, "请选择性别", "assets", obj{"name": "x", "style": "写实"})
	deny(t, a, "至少保留一张", "assets", person("林晚", obj{"bodyFront": []any{mood}}))
	deny(t, a, "只能放一张", "assets", person("林晚", obj{"headFront": []any{head, mood}}))
	deny(t, a, "已经失效", "assets", person("林晚", obj{"mood": []any{obj{"hash": strings.Repeat("a", 64)}}}))
	deny(t, a, "管理员可以替别人", "assets", obj{"name": "x", "gender": "女", "style": "写实", "owner": "乱写", "look": obj{"files": obj{"mood": []any{mood}}}})
	got := ok(t, a, "assets", person("林晚", obj{"headFront": []any{head}, "mood": []any{mood}}))
	id, look := got["id"], got["look"]
	deny(t, a, "已经有「林晚」了", "assets", person("林晚", obj{"mood": []any{mood}}))
	a.libraryWork()
	v := view(t, a)
	x, l := v.asset(id), v.look(look)
	if x == nil || l == nil || x.Local != "saved" || !x.CanEdit || !x.Mine || !slices.Equal(x.Tags, []string{"主角"}) || l.Name != "日常" || l.Files["mood"][0].Hash != mood.Hash || len(l.Files["bodyTurn"]) != 0 {
		t.Fatalf("%+v %+v", x, l)
	}
	// 没变时回 304
	r := httptest.NewRequest("GET", "http://localhost:28380/api/library", nil)
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("If-None-Match", localDo(a, http.MethodGet, "/api/library", "").Header().Get("ETag"))
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("没有变化：%d", w.Code)
	}

	for range 20 { // 顺序也不能变，不然每次都要重画
		if again := localDo(a, http.MethodGet, "/api/library", "").Header().Get("ETag"); again != r.Header.Get("If-None-Match") {
			t.Fatal("没有变化时标签也变了")
		}
	}

	// 沿用头部的新造型；换图
	second := ok(t, a, "looks", obj{"asset": id, "name": "红裙", "files": obj{"headFront": []any{head}}})["id"]
	next := stagePic(t, a, picture2(3), "c.png")
	deny(t, a, "刚刚有人改过", "looks/"+look, obj{"name": "日常", "files": obj{"mood": []any{next}}, "updated": 1})
	deny(t, a, "至少保留一张", "looks/"+look, obj{"name": "日常", "files": obj{}})
	before := l.Updated
	ok(t, a, "looks/"+look, obj{"name": "日常", "files": obj{"headFront": []any{head}, "mood": []any{next}}, "updated": before})
	a.libraryWork()
	_, files := a.lib.now()
	if b, err := os.ReadFile(filepath.Join(files.Root(), "资产保存", "林晚", "日常", "氛围图.png")); err != nil || !bytes.Equal(b, picture2(3)) {
		t.Errorf("文件也要换成新的：%v", err)
	}
	if _, ok := files.Path(mood.Hash); ok {
		t.Error("更新就是替换，旧图不留")
	}
	if v = view(t, a); v.look(look).Files["mood"][0].Hash != next.Hash || v.look(second).Files["headFront"][0].Hash != head.Hash {
		t.Error("换得不对")
	}

	ok(t, a, "rate/"+second, obj{"score": 4})
	if l := view(t, a).look(second); l.Score != 4 || l.MyScore != 4 || l.Ratings != 1 {
		t.Errorf("%+v", l)
	}
	deny(t, a, "1 到 5", "rate/"+second, obj{"score": 9})
	deny(t, a, "最后的备份", "keep/"+id, obj{"on": false})
	if w := localDo(a, http.MethodGet, "/api/library/file/"+head.Hash, ""); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), red) {
		t.Error("看不了原图")
	}
	if w := localDo(a, http.MethodGet, "/api/library/thumb/"+head.Thumb, ""); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Error("看不了小图")
	}
	for _, bad := range []string{"file/" + strings.Repeat("a", 64), "file/..%2fidentity.key", "thumb/..%2f..%2frecords"} {
		if w := localDo(a, http.MethodGet, "/api/library/"+bad, ""); w.Code == 200 {
			t.Errorf("%s 不该能读", bad)
		}
	}
}

func picture2(n uint8) []byte { return picture(color.RGBA{n, 90, 90, 255}) }

// 没存在本机的，看大图时从同事那里取来，不算下载；拖动声线要能从中间开始。
func TestLibraryStreamsFromOthers(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	lin, zhe := all[1], all[2]
	id, other := addAsset(t, lin, "林晚", red), addAsset(t, lin, "没看过的", blue)
	linkAll(t, all...)
	settleLibs(all...)
	hash := zhe.state().FilesOf(id)[0].Hash
	w := localDo(zhe, http.MethodGet, "/api/library/file/"+hash, "")
	_, files := zhe.lib.now()
	if saved := files.Kept(hash); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), red) || saved || view(t, zhe).asset(id).Local != "" {
		t.Errorf("%d，%d 字节，只是看看不能算下载了 %v", w.Code, w.Body.Len(), saved)
	}
	r := httptest.NewRequest("GET", "http://localhost:28380/api/library/file/"+hash, nil)
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Range", "bytes=10-19")
	w = httptest.NewRecorder()
	zhe.routes().ServeHTTP(w, r)
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), red[10:20]) {
		t.Errorf("从中间开始：%d %d", w.Code, w.Body.Len())
	}
	offline(zhe, lin)
	offline(zhe, all[0])
	hash = zhe.state().FilesOf(other)[0].Hash
	if w := localDo(zhe, http.MethodGet, "/api/library/file/"+hash, ""); w.Code != http.StatusServiceUnavailable || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("都不在线：%d", w.Code)
	}
}

func TestLibraryPermissions(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	f := stagePic(t, lin, red, "a.png")
	got := ok(t, lin, "assets", person("林晚", obj{"mood": []any{f}}))
	id, look := got["id"], got["look"]
	linkAll(t, all...)
	settleLibs(all...)
	edit := person("改名", obj{})
	deny(t, zhe, "只有创建人和管理员", "assets/"+id, edit)
	deny(t, zhe, "只有创建人和管理员", "clean/"+id, obj{"on": true})
	deny(t, zhe, "只有资产创建人", "looks/"+look, obj{"name": "x", "files": obj{"mood": []any{f}}})
	for _, a := range []*App{lin, zhe} {
		deny(t, a, "只有管理员", "purge/"+id, obj{})
		deny(t, a, "只有管理员", "owner", obj{"ids": []string{id}, "owner": a.me().ID})
		deny(t, a, "只有管理员", "notify", obj{"url": ""})
		deny(t, a, "只有管理员", "key/export", obj{"dir": t.TempDir()})
		if w := localDo(a, http.MethodGet, "/api/library/log", ""); w.Code != http.StatusForbidden {
			t.Error("操作记录只给管理员看")
		}
	}
	// 别人也能加造型，自己加的自己能改；分配创建人后换人改
	g := stagePic(t, zhe, blue, "b.png")
	mine := ok(t, zhe, "looks", obj{"asset": id, "name": "阿哲加的", "files": obj{"mood": []any{g}}})["id"]
	settleLibs(all...)
	if v := view(t, zhe); !v.look(mine).CanEdit || v.look(look).CanEdit || !v.asset(id).Mine || v.asset(id).CanEdit {
		t.Error("阿哲只能改自己加的那套")
	}
	deny(t, zhe, "管理员可以替别人", "looks", obj{"asset": id, "name": "x", "owner": lin.me().ID, "files": obj{"mood": []any{g}}})
	gift := ok(t, mo, "looks", obj{"asset": id, "name": "替小林加的", "owner": lin.me().ID, "files": obj{"mood": []any{stagePic(t, mo, picture2(7), "c.png")}}})["id"]
	if l := view(t, mo).look(gift); l.Owner != lin.me().ID || l.OwnerName != "小林" {
		t.Errorf("%+v", l)
	}
	ok(t, mo, "purge/"+gift, obj{})
	ok(t, mo, "owner", obj{"ids": []string{id}, "owner": zhe.me().ID})
	settleLibs(all...)
	v := view(t, zhe)
	if x := v.asset(id); !x.CanEdit || x.OwnerName != "阿哲" || !x.Safe || x.Local != "saved" || !v.look(look).Mine {
		t.Errorf("%+v", x)
	}
	if view(t, lin).asset(id).CanEdit {
		t.Error("以前的创建人不能再改")
	}
	deny(t, mo, "最后一套", "purge/"+func() string {
		ok(t, mo, "purge/"+look, obj{})
		return mine
	}(), obj{})
	ok(t, mo, "purge/"+id, obj{})
	if view(t, mo).asset(id) != nil {
		t.Error("彻底清理后还在")
	}
	deny(t, mo, "已经不在了", "keep/"+id, obj{"on": true})
}

func TestCleanFlowOnPages(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	id := ok(t, lin, "assets", person("林晚", obj{"mood": []any{stagePic(t, lin, red, "a.png")}}))["id"]
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, zhe, "keep/"+id, obj{"on": true})
	if j := view(t, zhe).asset(id).Job; j == nil {
		t.Error("点了下载要马上看到在下载")
	}
	settleLibs(all...)
	ok(t, lin, "clean/"+id, obj{"on": true, "reason": "换了一版"})
	settleLibs(all...)
	x := view(t, zhe).asset(id)
	if x == nil || x.Cleaned == nil || x.Cleaned.Admin || x.Cleaned.Reason != "换了一版" || x.Local != "saved" || len(x.Holders) != 2 {
		t.Fatalf("%+v", x)
	}
	// 清理以后名字空出来
	again := ok(t, lin, "assets", person("林晚", obj{"mood": []any{stagePic(t, lin, blue, "b.png")}}))["id"]
	ok(t, mo, "clean/"+id, obj{"on": true}) // 管理员清理自己那份
	settleLibs(all...)
	if x := view(t, lin).asset(id); x == nil || len(x.Holders) != 1 {
		t.Fatal("阿哲还存着，不能消失")
	}
	ok(t, lin, "clean/"+id, obj{"on": false}) // 又要用了：管理员重新从阿哲那里存一份
	settleLibs(all...)
	if x := view(t, mo).asset(id); x.Cleaned != nil || x.Local != "saved" || !x.Safe {
		t.Fatalf("取消清理：%+v", x)
	}
	ok(t, lin, "clean/"+id, obj{"on": true})
	ok(t, mo, "clean/"+id, obj{"on": true})
	ok(t, mo, "clean/"+again, obj{"on": true})
	if x := view(t, mo).asset(again); x == nil || x.Cleaned == nil || !x.Cleaned.Admin {
		t.Error("管理员替别人清理的，要写明是管理员")
	}
	ok(t, mo, "clean/"+again, obj{"on": false})
	settleLibs(all...)
	ok(t, zhe, "keep/"+id, obj{"on": false})
	settleLibs(all...)
	for _, a := range all {
		if view(t, a).asset(id) != nil || view(t, a).asset(again) == nil {
			t.Error("都清理了就消失，另一项不受影响")
		}
	}
}

func TestProjectPicks(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲", "路人")
	mo, lin, zhe := all[0], all[1], all[2]
	for _, a := range []*App{lin, zhe} {
		addTestProject(t, a, testCode, "星河")
		settleAfter(t, a)
	}
	id := ok(t, mo, "assets", person("林晚", obj{"mood": []any{stagePic(t, mo, red, "a.png")}}))["id"]
	linkAll(t, all...)
	settleLibs(all...)
	pid := lin.pj().id
	deny(t, mo, "已经退出", "picks", obj{"project": pid, "add": []string{id}})
	ok(t, lin, "picks", obj{"project": pid, "add": []string{id}})
	settleLibs(all...)
	for _, a := range all {
		v := view(t, a)
		if len(v.asset(id).Projects) != 1 || len(v.Projects) != 1 || v.Projects[0].Name != "星河" || (v.Projects[0].PID != "") != (a == lin || a == zhe) {
			t.Errorf("%s 看到的：%+v", a.config().Nickname, v.Projects)
		}
	}
	// 审片里改了名，没参加的人也看到新名字；没人在做了，就不算进行中
	if v := view(t, mo); !v.Projects[0].Active {
		t.Error("小林他们还在做")
	}
	if err := lin.pj().editInfo("星河 第二季"); err != nil {
		t.Fatal(err)
	}
	settleLibs(all...)
	if v := view(t, mo); v.Projects[0].Name != "星河 第二季" {
		t.Errorf("没参加的人看到的还是旧名字：%s", v.Projects[0].Name)
	}
	mo.peers = newPeers()
	if v := view(t, mo); len(v.Projects) != 1 || v.Projects[0].Active || len(v.asset(id).Projects) != 1 {
		t.Errorf("没人在做的项目：资产的关联要留着，但不算进行中 %+v", v.Projects)
	}
	linkAll(t, all...)
	settleLibs(all...)
	// 别的成员移出；不在项目里的人写的不算
	ok(t, zhe, "picks", obj{"project": pid, "remove": []string{id}})
	settleLibs(all...)
	if len(view(t, lin).asset(id).Projects) != 0 {
		t.Error("移出以后还在")
	}
	// 管理员没参加这个项目，也能分配；别人不行
	ref := lin.pj().linkRef()
	ok(t, mo, "picks", obj{"project": ref, "add": []string{id}})
	settleLibs(all...)
	for _, a := range all {
		if v := view(t, a); len(v.asset(id).Projects) != 1 || v.Projects[0].Name != "星河 第二季" {
			t.Errorf("%s 没看到管理员分配的", a.config().Nickname)
		}
	}
	ok(t, mo, "picks", obj{"project": ref, "remove": []string{id}})
	settleLibs(all...)
	outsider := all[3]
	deny(t, outsider, "已经退出", "picks", obj{"project": ref, "add": []string{id}})
	outsider.libCommit(func(*library.State) ([]library.Change, error) {
		return []library.Change{{Kind: library.KindPick, Key: library.PickKey(ref, id, outsider.me().ID), Data: library.PickData{Project: "星河", On: true, Proof: "假的"}}}, nil
	})
	settleLibs(all...)
	if len(view(t, lin).asset(id).Projects) != 0 {
		t.Error("不知道加入码的人不能替项目选用")
	}
}

// 旧项目：只有管理员能建、改名、删除；能改资产的人可以选用。
func TestOldProjects(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	linkAll(t, all...)
	deny(t, lin, "只有管理员", "old", obj{"name": "旧剧"})
	deny(t, mo, "请填写项目名", "old", obj{"name": " "})
	ref := ok(t, mo, "old", obj{"name": "旧剧"})["ref"]
	deny(t, mo, "已经有叫「旧剧」", "old", obj{"name": "旧剧"})
	settleLibs(all...)
	id := ok(t, lin, "assets", obj{"name": "林晚", "gender": "女", "style": "写实", "projects": []string{ref}, "look": obj{"files": obj{"mood": []any{stagePic(t, lin, red, "a.png")}}}})["id"]
	settleLibs(all...)
	has := func(a *App, want bool) {
		t.Helper()
		v := view(t, a)
		if got := slices.Contains(v.asset(id).Projects, ref); got != want {
			t.Errorf("%s 看到的：%v", a.config().Nickname, got)
		}
	}
	for _, a := range all {
		has(a, true)
		v := view(t, a)
		if len(v.Projects) != 1 || !v.Projects[0].Old || v.Projects[0].Active || v.Projects[0].Name != "旧剧" {
			t.Errorf("%+v", v.Projects)
		}
	}
	deny(t, zhe, "创建人和管理员", "picks", obj{"project": ref, "remove": []string{id}})
	zhe.libCommit(func(*library.State) ([]library.Change, error) { // 改过的程序硬写
		return []library.Change{{Kind: library.KindPick, Key: library.PickKey(ref, id, zhe.me().ID), Data: library.PickData{Project: "旧剧"}},
			{Kind: library.KindOld, Key: ref, Data: library.OldData{Name: "改掉"}}, {Kind: library.KindOld, Key: library.NewOldRef(), Data: library.OldData{Name: "偷偷建的"}}}, nil
	})
	settleLibs(all...)
	has(mo, true)
	if v := view(t, mo); len(v.Projects) != 1 || v.Projects[0].Name != "旧剧" {
		t.Errorf("只有管理员能动旧项目：%+v", v.Projects)
	}
	// 换了创建人，原来的归属还在；改名大家都看到
	ok(t, mo, "owner", obj{"ids": []string{id}, "owner": zhe.me().ID})
	ok(t, mo, "old/"+ref, obj{"name": "旧剧（2024）"})
	settleLibs(all...)
	has(lin, true)
	if v := view(t, lin); v.Projects[0].Name != "旧剧（2024）" {
		t.Error("改名没有同步")
	}
	ok(t, zhe, "picks", obj{"project": ref, "remove": []string{id}})
	settleLibs(all...)
	has(mo, false)
	ok(t, mo, "picks", obj{"project": ref, "add": []string{id}})
	ok(t, mo, "old/"+ref, obj{"gone": true})
	settleLibs(all...)
	if v := view(t, lin); len(v.Projects) != 0 || v.asset(id) == nil || len(v.asset(id).Projects) != 0 {
		t.Errorf("删掉旧项目，资产还在：%+v", v.Projects)
	}
	deny(t, mo, "已经不在了", "old/"+ref, obj{"name": "x"})
}

func TestGroupIsToldAboutCleaning(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	var sent []string
	fail := false
	old := postGroup
	postGroup = func(hook, title string, lines []string) error {
		if fail {
			return errors.New("断网")
		}
		sent = append(sent, title+"："+strings.Join(lines, "；"))
		return nil
	}
	t.Cleanup(func() { postGroup = old })
	one, two, three := addAsset(t, lin, "甲", red), addAsset(t, lin, "乙", blue), addAsset(t, mo, "丙", picture2(9))
	linkAll(t, all...)
	ok(t, lin, "clean/"+one, obj{"on": true})
	settleLibs(all...)
	deny(t, mo, "地址不对", "notify", obj{"url": "https://example.com/x"})
	ok(t, mo, "notify", obj{"url": "https://open.larksuite.com/open-apis/bot/v2/hook/test"})
	settleLibs(all...)
	if len(sent) != 0 {
		t.Errorf("设好以前的不补发：%v", sent)
	}
	ok(t, mo, "clean/"+three, obj{"on": true}) // 自己清理的不用说
	ok(t, lin, "clean/"+two, obj{"on": true, "reason": "换人"})
	fail = true
	settleLibs(all...)
	fail = false
	settleLibs(all...)
	settleLibs(all...)
	if len(sent) != 1 || !strings.Contains(sent[0], "小林 清理了资产「乙」；原因：换人") {
		t.Errorf("断网恢复后发一次，只发一次：%v", sent)
	}
	if w := localDo(mo, http.MethodGet, "/api/library/notify", ""); strings.Contains(w.Body.String(), "hook") || !strings.Contains(w.Body.String(), "true") {
		t.Errorf("不能把地址给网页：%s", w.Body.String())
	}
}

func TestWebhookErrorsHideAddress(t *testing.T) {
	for body, want := range map[string]string{`{"code":0}`: "", `{"StatusCode":0}`: "", `{"code":19024}`: "关键词", `{"code":19001}`: "地址无效"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "资产库：标题") || !strings.Contains(string(b), "plain_text") {
				t.Errorf("%s", b)
			}
			io.WriteString(w, body)
		}))
		err := postGroup(srv.URL, "标题", []string{"内容"})
		srv.Close()
		if (want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s：%v", body, err)
		}
		if err := postGroup(srv.URL+"/secret-token", "标题", nil); err == nil || strings.Contains(err.Error(), "secret-token") {
			t.Errorf("错误里不能带地址：%v", err)
		}
	}
}

func TestAdminKeyMovesToNewComputer(t *testing.T) {
	all := libTeam(t, "莫", "新电脑", "别人")
	mo, fresh, other := all[0], all[1], all[2]
	dir := t.TempDir()
	path, err := mo.exportKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(path)
	deny(t, fresh, "不是管理员恢复文件", "key/import", obj{"secret": "随便"})
	deny(t, fresh, "内容不对", "key/import", obj{"secret": keyPrefix + "密钥：zz"})
	deny(t, fresh, "不是现在这位管理员", "key/import", obj{"secret": keyPrefix + "\n密钥：" + other.me().Secret()})
	deny(t, mo, "已经是管理员", "key/import", obj{"secret": string(text)})
	was := fresh.me().ID
	ok(t, fresh, "key/import", obj{"secret": string(text)})
	id, notice, err := store.LoadIdentity(fresh.dataDir)
	if err != nil || notice != "" || id.ID != mo.me().ID || fresh.me().ID != was {
		t.Errorf("重新打开后才是管理员：%v %s", err, notice)
	}
	if _, err := os.Stat(filepath.Join(fresh.dataDir, "identity.key.old")); err != nil {
		t.Error("原来的身份要留着")
	}
}

func TestLibraryLogAndStorage(t *testing.T) {
	a := libTeam(t, "莫")[0]
	id := addAsset(t, a, "林晚", red)
	ok(t, a, "clean/"+id, obj{"on": true})
	log := a.libraryLog()
	if len(log) != 4 || log[0].What != "清理了自己存的" || log[3].What != "新建" || log[3].Target != "林晚" || log[3].Code == "" {
		t.Errorf("%+v", log)
	}
	v, err := a.libraryStorage()
	if err != nil || v.Total <= 0 || v.Parts[0].Count != 1 || v.Parts[0].Bytes != int64(len(red)) || v.Free == 0 {
		t.Errorf("%+v %v", v, err)
	}
}

func TestOnlyOwnPageCanUseLibrary(t *testing.T) {
	a := libTeam(t, "莫")[0]
	for _, c := range []struct{ host, from, site, mark string }{
		{"192.168.1.10:28380", "192.168.1.20:5000", "", "1"}, {"localhost:28380", "127.0.0.1:5000", "cross-site", "1"}, {"localhost:28380", "127.0.0.1:5000", "same-origin", ""},
	} {
		r := httptest.NewRequest("POST", "http://"+c.host+"/api/library/key/export", strings.NewReader("{}"))
		r.RemoteAddr = c.from
		r.Header.Set("Sec-Fetch-Site", c.site)
		if c.mark != "" {
			r.Header.Set("X-LanFrame", c.mark)
		}
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%+v：%d", c, w.Code)
		}
	}
}
