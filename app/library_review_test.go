package main

// 独立审查时复现出来的问题，每条都真的发生过。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/store"
)

func rvTree(a *App) string {
	_, files := a.lib.now()
	root := filepath.Join(files.Root(), "资产保存")
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			out = append(out, rel)
		}
		return nil
	})
	return strings.Join(out, " | ")
}

func rvHas(a *App, id string) (missing int) {
	lib, files := a.lib.now()
	return len(files.Missing(lib.State(), id))
}

// 2 管理员换电脑（同一身份、空的资产库）：上传人清理时，旧的“收全”记录还算数
func TestReviewAdminRestored(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	settleLibs(all...)
	if !lin.state().Safe(id) {
		t.Fatal("先收全")
	}
	// 旧电脑坏了；新电脑导入恢复文件
	dir := t.TempDir()
	key, _ := os.ReadFile(filepath.Join(mo.dataDir, "identity.key"))
	os.WriteFile(filepath.Join(dir, "identity.key"), key, 0o600)
	neu, err := newApp(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	neu.setNickname("莫")
	if err := neu.openLibrary(filepath.Join(t.TempDir(), "资产库"), true); err != nil {
		t.Fatal(err)
	}
	t.Logf("新电脑身份一致 %v，上传人看 Safe=%v", neu.me().ID == mo.me().ID, lin.state().Safe(id))
	offline(lin, mo) // 旧电脑坏了
	ok(t, lin, "keep/"+id, obj{"on": false})
	lin.lib.wake()
	lin.libraryWork()
	t.Logf("上传人清理后本机：%q", rvTree(lin))
	linkAll(t, neu, lin)
	settleLibs(neu, lin)
	t.Logf("新管理员缺 %d 张，上传人缺 %d 张，资产还在=%v，界面 Safe=%v", rvHas(neu, id), rvHas(lin, id), !neu.state().Assets[id].Gone(), neu.state().Safe(id))
	if rvHas(neu, id) > 0 && rvHas(lin, id) > 0 {
		t.Error("原图没有了")
	}
}

// 2b 管理员在访达里误删了原图，上传人不在线；上传人先清理再同步
func TestReviewAdminLostFile(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	settleLibs(all...)
	_, files := mo.lib.now()
	os.RemoveAll(filepath.Join(files.Root(), "资产保存", "林晚"))
	offline(mo, lin)
	mo.lib.wake()
	mo.libraryWork() // 管理员已经知道自己缺了
	syncFrom(lin, mo)
	t.Logf("管理员缺 %d，上传人看到 Safe=%v", rvHas(mo, id), lin.state().Safe(id))
	ok(t, lin, "keep/"+id, obj{"on": false})
	settleLibs(all...)
	if rvHas(mo, id) > 0 && rvHas(lin, id) > 0 {
		t.Error("原图没有了")
	}
}

// 3 管理员：新资产沿用旧资产的图，还没放好就彻底清理旧的
func TestReviewPurgeShared(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	a := addAsset(t, lin, "旧的", red)
	linkAll(t, all...)
	settleLibs(all...)
	f := stagePic(t, mo, red, "同一张.png")
	b := ok(t, mo, "assets", person("新的", obj{"headFront": []any{f}}))["id"] // 同一种图位不能重复用
	ok(t, mo, "purge/"+a, obj{})
	mo.lib.wake()
	mo.libraryWork()
	settleLibs(all...)
	t.Logf("管理员 %q；小林 %q；管理员缺 %d", rvTree(mo), rvTree(lin), rvHas(mo, b))
	if rvHas(mo, b) > 0 {
		t.Error("新资产的原图永远找不到了")
	}
}

// 4a 两个图位对换：摘要不变，放好的文件不跟着换
func TestReviewSwapSlots(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	lin := all[1]
	x, y := stagePic(t, lin, red, "a.png"), stagePic(t, lin, blue, "b.png")
	r := ok(t, lin, "assets", person("林晚", obj{"headFront": []any{x}, "bodyFront": []any{y}}))
	lin.libraryWork()
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, lin, "looks/"+r["look"], obj{"name": "日常", "files": obj{"headFront": []any{y}, "bodyFront": []any{x}}})
	settleLibs(all...)
	for _, a := range all {
		_, files := a.lib.now()
		b, _ := os.ReadFile(filepath.Join(files.Root(), "资产保存", "林晚", "日常", "头部正视图.png"))
		if !bytes.Equal(b, blue) {
			t.Errorf("%s 的「头部正视图.png」还是对换以前的那张", a.config().Nickname)
		}
	}
}

// 4b 新造型只沿用已有的图：摘要不变，新造型的文件夹永远没有
func TestReviewReuseHead(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	x := stagePic(t, lin, red, "a.png")
	r := ok(t, lin, "assets", person("林晚", obj{"headFront": []any{x}}))
	lin.libraryWork()
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, lin, "looks", obj{"asset": r["id"], "name": "红裙", "files": obj{"headFront": []any{x}}})
	settleLibs(all...)
	_, files := mo.lib.now()
	list, complete := files.Saved(mo.state(), r["id"])
	t.Logf("管理员 %q；上传人 %q；下载包 complete=%v 有 %d 张", rvTree(mo), rvTree(lin), complete, len(list))
	if !strings.Contains(rvTree(mo), "红裙") {
		t.Error("新造型没有放进「资产保存」")
	}
}

// 5 管理员彻底清理一套造型：别人电脑上的那套被移走
func TestReviewPurgeLook(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	l2 := ok(t, lin, "looks", obj{"asset": id, "name": "红裙", "files": obj{"mood": []any{stagePic(t, lin, blue, "b.png")}}})["id"]
	lin.libraryWork()
	linkAll(t, all...)
	settleLibs(all...)
	before := rvTree(lin)
	ok(t, mo, "purge/"+l2, obj{})
	settleLibs(all...)
	t.Logf("小林之前 %q，之后 %q", before, rvTree(lin))
	if !strings.Contains(rvTree(lin), "红裙") {
		t.Error("管理员清理造型，删掉了别人电脑上的文件")
	}
}

func rvAge(t *testing.T, a *App) (n int) {
	_, files := a.lib.now()
	dir := filepath.Join(files.Root(), ".资料", "暂存")
	list, _ := os.ReadDir(dir)
	old := time.Now().Add(-25 * time.Hour)
	for _, e := range list {
		os.Chtimes(filepath.Join(dir, e.Name()), old, old)
	}
	return len(list)
}

// 6a 提交以后马上清理（后台还没放好），管理员超过一天没开机
func TestReviewCleanBeforePlace(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := ok(t, lin, "assets", person("林晚", obj{"mood": []any{stagePic(t, lin, red, "a.png")}}))["id"]
	ok(t, lin, "clean/"+id, obj{"on": true})
	lin.libraryWork()
	t.Logf("暂存里有 %d 个，已放好 %q", rvAge(t, lin), rvTree(lin))
	lin.lib.wake()
	lin.libraryWork()
	linkAll(t, all...)
	settleLibs(all...)
	if rvHas(mo, id) > 0 && rvHas(lin, id) > 0 && !lin.state().Assets[id].Gone() {
		t.Error("管理员没收到，上传人的原图已经被程序删了")
	}
}

// 6b 上传以后隔一天才点保存
func TestReviewLateCommit(t *testing.T) {
	a := libTeam(t, "莫", "小林")[1]
	f := stagePic(t, a, red, "a.png")
	rvAge(t, a)
	a.lib.wake()
	a.libraryWork()
	why, data := say(a, "assets", person("林晚", obj{"mood": []any{f}}))
	var r map[string]string
	json.Unmarshal(data, &r)
	a.libraryWork()
	t.Logf("保存的回应 %q；缺 %d 张", why, rvHas(a, r["id"]))
	if why == "" && rvHas(a, r["id"]) > 0 {
		t.Error("说保存成功，原图其实已经没了")
	}
}

// 6c 清理了自己那份以后，换回以前用过的图
func TestReviewLeftThenOldImage(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	r := ok(t, lin, "assets", person("林晚", obj{"mood": []any{stagePic(t, lin, red, "a.png")}}))
	id := r["id"]
	lin.libraryWork()
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, lin, "looks/"+r["look"], obj{"name": "日常", "files": obj{"mood": []any{stagePic(t, lin, blue, "b.png")}}})
	settleLibs(all...)
	ok(t, lin, "keep/"+id, obj{"on": false})
	settleLibs(all...)
	offline(lin, mo)
	offline(mo, lin)
	ok(t, lin, "looks/"+r["look"], obj{"name": "日常", "files": obj{"mood": []any{stagePic(t, lin, red, "a.png")}}})
	lin.libraryWork()
	t.Logf("暂存 %d 个，本机 %q", rvAge(t, lin), rvTree(lin))
	lin.lib.wake()
	lin.libraryWork()
	if rvHas(lin, id) > 0 {
		t.Error("管理员还没收到，上传人的原图已经被程序删了")
	}
}

// 7 选的位置在某个项目的共享文件夹里
func TestReviewHomeInsideShare(t *testing.T) {
	a, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	a.setNickname("小林")
	dir := filepath.Join(t.TempDir(), "星河")
	os.MkdirAll(dir, 0o755)
	addNamed(t, a, "码 星河 123456", "星河", dir)
	done := make(chan error, 1)
	go func() { done <- a.useHome(dir) }()
	select {
	case err := <-done:
		t.Logf("%v", err)
	case <-time.After(5 * time.Second):
		t.Error("5 秒没有返回，一直在转，还占着 projMu")
	}
}

// 8 收记录时磁盘满：游标照样往前走
func TestReviewMergeWriteFails(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	_, files := mo.lib.now()
	p := filepath.Join(files.Root(), ".资料", "records.jsonl")
	os.Remove(p)
	os.Mkdir(p, 0o755) // 写不进去，和磁盘满一样
	syncFrom(mo, lin)
	os.Remove(p) // 腾出空间了
	for range 3 {
		syncFrom(mo, lin)
	}
	if mo.state().Assets[id] == nil {
		t.Error("腾出空间以后也收不到")
	}
}

// 11 有人正在送来时 libraryWork 一直说“马上再来”
func TestReviewBusyLoop(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	syncFrom(mo, lin)
	done, _ := mo.lib.flights.begin("file/" + mo.state().FilesOf(id)[0].Hash)
	defer done()
	n := 0
	for begin := time.Now(); time.Since(begin) < time.Second; n++ {
		if !mo.libraryWork() {
			t.Log("会歇一会儿")
			return
		}
	}
	t.Errorf("一秒里空转了 %d 轮", n)
}

// 用户先在访达里删了文件夹：真的废纸篓这时报的不是 ErrNotExist，清理不能因此一直失败
func TestReviewTrashMissing(t *testing.T) {
	a := libTeam(t, "莫", "小林")[1]
	id := addAsset(t, a, "林晚", red)
	_, files := a.lib.now()
	os.RemoveAll(filepath.Join(files.Root(), "资产保存", "林晚"))
	if err := files.Drop(a.state(), id, func(string) error { return errors.New("找不到") }); err != nil || files.Folder(id) != "" {
		t.Errorf("清理没有成功：%v", err)
	}
}

// 10 改过的客户端在自己的资产里引用别人的图，写上假的大小和小图
func TestReviewPoison(t *testing.T) {
	all := libTeam(t, "莫", "小林", "坏人", "阿哲")
	mo, lin, bad, zhe := all[0], all[1], all[2], all[3]
	r := ok(t, lin, "assets", person("林晚", obj{"mood": []any{stagePic(t, lin, red, "a.png")}}))
	id := r["id"]
	lin.libraryWork()
	good := lin.state().FilesOf(id)[0]
	linkAll(t, all...)
	settleLibs(all...)
	fake := good
	fake.Size, fake.Mime, fake.W, fake.Thumb = 1, "image/gif", 1, strings.Repeat("e", 64)
	me := bad.me().ID
	var bid string
	for bid = library.NewAssetID(me); bid > id; { // 作者标记比对方小就行，换一把密钥试就有
		id2, _, _ := store.LoadIdentity(t.TempDir())
		bad.mu.Lock()
		bad.id = id2
		bad.mu.Unlock()
		me = id2.ID
		bid = library.NewAssetID(me)
	}
	err := bad.libCommit(func(*library.State) ([]library.Change, error) {
		return []library.Change{
			{Kind: library.KindAsset, Key: bid, Data: library.AssetData{Name: "x", Owner: me}},
			{Kind: library.KindLook, Key: library.NewLookID(me), Data: library.LookData{Asset: bid, Name: "x", Files: map[string][]library.File{"mood": {fake}}, Owner: me}},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	settleLibs(lin, bad, mo, zhe)
	// 小林只改了造型名
	ok(t, lin, "looks/"+r["look"], obj{"name": "改名", "files": obj{"mood": []any{good}}})
	got := lin.state().FilesOf(id)[0]
	t.Logf("原来 %d 字节 %s，小林保存以后 %d 字节 %s 小图 %.6s", good.Size, good.Mime, got.Size, got.Mime, got.Thumb)
	settleLibs(all...)
	zhe.lib.askDownload(id, true)
	settleLibs(all...)
	t.Logf("阿哲缺 %d 张，%+v", rvHas(zhe, id), zhe.lib.jobs[id])
	if got.Size != good.Size {
		t.Error("别人伪造的资料写进了小林签名的记录")
	}
}

// 15 自称存着的电脑给假的内容，网页照样显示
func TestReviewProxyFake(t *testing.T) {
	all := libTeam(t, "莫", "小林", "坏人", "阿哲")
	lin, bad, zhe := all[1], all[2], all[3]
	id := addAsset(t, lin, "林晚", red)
	inner := bad.routes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/peer/library/file/") {
			w.Write(blue)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer srv.Close()
	linkAll(t, lin, zhe)
	linkAll(t, lin, bad)
	introduce(bad, zhe, srv.URL)
	settleLibs(lin, bad)
	bad.libCommit(func(s *library.State) ([]library.Change, error) {
		return []library.Change{{Kind: library.KindHold, Key: library.HoldKey(id, bad.me().ID), Data: library.HoldData{On: true, Have: s.Digest(id)}}}, nil
	})
	syncFrom(zhe, lin)
	syncFrom(zhe, bad)
	hash := zhe.state().FilesOf(id)[0].Hash
	n := 0
	for range 10 {
		w := localDo(zhe, http.MethodGet, "/api/library/file/"+hash, "")
		if bytes.Equal(w.Body.Bytes(), blue) {
			n++
		}
		if n == 1 {
			t.Logf("Cache-Control: %s", w.Header().Get("Cache-Control"))
		}
	}
	if n > 0 {
		t.Errorf("10 次里有 %d 次给了假的图", n)
	}
}

func TestReviewAdminLostFile2(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	settleLibs(all...)
	_, files := mo.lib.now()
	os.RemoveAll(filepath.Join(files.Root(), "资产保存", "林晚"))
	offline(mo, lin) // 上传人这时不在线
	mo.lib.wake()
	mo.libraryWork() // 管理员的电脑已经发现自己缺了
	syncFrom(lin, mo)
	t.Logf("管理员缺 %d，上传人看到 Safe=%v", rvHas(mo, id), lin.state().Safe(id))
	ok(t, lin, "keep/"+id, obj{"on": false})
	lin.lib.wake()
	lin.libraryWork()
	settleLibs(all...)
	if rvHas(mo, id) > 0 && rvHas(lin, id) > 0 {
		t.Error("原图没有了")
	}
}

// 伪造的资料，重启过（没有刚上传的记忆）
func TestReviewPoison2(t *testing.T) {
	all := libTeam(t, "莫", "小林", "坏人", "阿哲")
	mo, lin, bad, zhe := all[0], all[1], all[2], all[3]
	r := ok(t, lin, "assets", person("林晚", obj{"mood": []any{stagePic(t, lin, red, "a.png")}}))
	id := r["id"]
	lin.libraryWork()
	good := lin.state().FilesOf(id)[0]
	linkAll(t, all...)
	settleLibs(all...)
	fake := good
	fake.Size, fake.Mime, fake.W, fake.Thumb = 1, "image/gif", 1, strings.Repeat("e", 64)
	me, bid := bad.me(), library.NewAssetID(bad.me().ID)
	for bid > id {
		me, _, _ = store.LoadIdentity(t.TempDir())
		bid = library.NewAssetID(me.ID)
	}
	lib, _ := bad.lib.now()
	if err := lib.Commit(me, "x", func(*library.State) ([]library.Change, error) {
		return []library.Change{
			{Kind: library.KindAsset, Key: bid, Data: library.AssetData{Name: "x", Owner: me.ID}},
			{Kind: library.KindLook, Key: library.NewLookID(me.ID), Data: library.LookData{Asset: bid, Name: "x", Files: map[string][]library.File{"mood": {fake}}, Owner: me.ID}},
		}, nil
	}); err != nil {
		t.Fatal(err)
	}
	syncFrom(lin, bad)
	syncFrom(mo, bad)
	clear(lin.lib.staged) // 重启过
	w := localDo(lin, "GET", "/api/library/file/"+good.Hash, "")
	t.Logf("原图的 Content-Type 变成 %s", w.Header().Get("Content-Type"))
	ok(t, lin, "looks/"+r["look"], obj{"name": "改名", "files": obj{"mood": []any{good}}})
	got := lin.state().FilesOf(id)[0]
	t.Logf("原来 %d 字节 %s，小林只改了造型名，保存以后 %d 字节 %s 小图 %.6s", good.Size, good.Mime, got.Size, got.Mime, got.Thumb)
	for range 3 {
		syncFrom(mo, lin)
		mo.lib.wake()
		mo.libraryWork()
		syncFrom(zhe, lin)
		syncFrom(zhe, mo)
	}
	zhe.lib.askDownload(id, true)
	for range 5 {
		zhe.lib.wake()
		zhe.libraryWork()
	}
	t.Logf("阿哲缺 %d 张", rvHas(zhe, id))
	if j := zhe.lib.jobs[id]; j != nil {
		t.Logf("%+v", *j)
	}
	if got.Size != good.Size {
		t.Error("别人伪造的资料写进了小林签名的记录")
	}
}

// 取消清理和管理员清理同时发生
func TestReviewUncleanRace(t *testing.T) {
	for _, first := range []string{"上传人", "管理员"} {
		all := libTeam(t, "莫", "小林")
		mo, lin := all[0], all[1]
		id := addAsset(t, lin, "林晚", red)
		linkAll(t, all...)
		settleLibs(all...)
		ok(t, lin, "clean/"+id, obj{"on": true})
		settleLibs(all...)
		if first == "上传人" {
			ok(t, lin, "clean/"+id, obj{"on": false})
			time.Sleep(3 * time.Millisecond)
			ok(t, mo, "clean/"+id, obj{"on": true})
		} else {
			ok(t, mo, "clean/"+id, obj{"on": true})
			time.Sleep(3 * time.Millisecond)
			ok(t, lin, "clean/"+id, obj{"on": false})
		}
		mo.libraryWork()
		settleLibs(all...)
		x := mo.state().Assets[id]
		if !x.Gone() && x.Cleaned == nil && !mo.keeps(mo.state(), x) {
			t.Errorf("%s先点：资产还在用，管理员却不再自动存了", first)
		}
	}
}

// 改名以后配置一直存不进去，有三个项目
func TestReviewMoveConfigFails(t *testing.T) {
	base := t.TempDir()
	a := upgraded(t, base, "甲", "乙", "丙")
	if err := a.makeHome(filepath.Join(base, "资产库")); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(a.dataDir, "config.json.new")
	os.MkdirAll(filepath.Join(block, "x"), 0o755) // 配置写不进去，moving.json 写得进去
	a.moveProjects()
	for _, pj := range a.active() {
		pj.work(0)
	}
	for _, n := range []string{"甲", "乙", "丙"} {
		_, err := os.Stat(filepath.Join(base, n))
		t.Logf("这次运行以后 %s 原处还在=%v", n, err == nil)
	}
	t.Log(a.notice.text())
	os.RemoveAll(block)
	b := a
	for i := range 4 {
		b = openAgain(t, b)
		b.settleHome()
		for _, c := range b.config().Projects {
			_, err := os.Stat(c.ShareDir)
			t.Logf("第 %d 次重启：%s 指向 %s，存在=%v", i+1, c.Name, strings.TrimPrefix(c.ShareDir, base), err == nil)
		}
	}
	for _, c := range b.config().Projects {
		if _, err := os.Stat(c.ShareDir); err != nil {
			t.Errorf("%s 一直指向不存在的位置", c.Name)
		}
	}
}

// 改过的客户端直接往别人那里塞记录
func TestReviewFlood(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	lin, zhe := all[1], all[2]
	evil, _, _ := store.LoadIdentity(t.TempDir())
	h := lin.routes()
	data := `"` + strings.Repeat("<", 40<<10) + `"`
	n := 0
	for range 3 {
		var b strings.Builder
		b.WriteString("[")
		for i := range 300 {
			r := library.Record{Kind: "junk", Key: "k", Clock: 1, Time: int64(n), Author: evil.ID, Name: "x", Data: json.RawMessage(data)}
			p, _ := json.Marshal(&r)
			sig := evil.SignBytes("lanreview-library-1", p)
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"kind":"junk","key":"k","clock":1,"time":%d,"author":"%s","name":"x","data":%s,"sig":"%s"}`, n, evil.ID, data, sig)
			n++
		}
		b.WriteString("]")
		req := httptest.NewRequest("POST", "/peer/library/records", strings.NewReader(b.String()))
		req.Host = "127.0.0.1"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		t.Logf("发 %d MB → %d", b.Len()>>20, w.Code)
	}
	id := addAsset(t, lin, "林晚", red)
	_, files := lin.lib.now()
	st, _ := os.Stat(filepath.Join(files.Root(), ".资料", "records.jsonl"))
	lib, _ := lin.lib.now()
	_, cnt := lib.Version()
	t.Logf("小林收下 %d 条，records.jsonl %d MB", cnt, st.Size()>>20)
	linkAll(t, lin, zhe)
	for range 3 {
		syncFrom(zhe, lin)
	}
	zl, _ := zhe.lib.now()
	_, got := zl.Version()
	t.Logf("阿哲收到 %d 条，看得到新资产=%v", got, zhe.state().Assets[id] != nil)
	if zhe.state().Assets[id] == nil {
		t.Error("阿哲再也同步不到小林的资产库")
	}
}

// 批量新建时，同事们不停地来问基本信息：两把锁不能互相等死。
func TestReviewNoDeadlock(t *testing.T) {
	a := libTeam(t, "莫", "小林")[1]
	lib, _ := a.lib.now()
	f := stagePic(t, a, red, "a.png")
	var cs []library.Change
	for i := range 200 {
		id := library.NewAssetID(a.me().ID)
		cs = append(cs, library.Change{Kind: library.KindAsset, Key: id, Data: library.AssetData{Name: fmt.Sprint("资产", i), Owner: a.me().ID}},
			library.Change{Kind: library.KindLook, Key: library.NewLookID(a.me().ID), Data: library.LookData{Asset: id, Name: "x", Owner: a.me().ID, Files: map[string][]library.File{"mood": {f, f, f}}}})
	}
	if err := lib.Commit(a.me(), "小林", func(*library.State) ([]library.Change, error) { return cs, nil }); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	for range 8 {
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(time.Millisecond):
					a.lib.info()
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 60 {
			say(a, "assets", person("资产"+store.RandomHex(3), obj{"mood": []any{f}}))
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("死锁")
	}
}
