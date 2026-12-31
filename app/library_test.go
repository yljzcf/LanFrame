package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"lanreview/internal/library"
)

// libTeam 是几台装了资产库的电脑，第一台是管理员，都不在审片项目里。
func libTeam(t *testing.T, names ...string) []*App {
	t.Helper()
	oldAdmin, oldFree, oldTrash, oldPush := libraryAdmin, freeSpace, trashPath, pushWait
	freeSpace = func(string) (uint64, error) { return 100 << 30, nil }
	trashPath = os.RemoveAll
	t.Cleanup(func() { libraryAdmin, freeSpace, trashPath, pushWait = oldAdmin, oldFree, oldTrash, oldPush })
	var out []*App
	for i, n := range names {
		a, err := newApp(t.TempDir(), 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.setNickname(n); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			libraryAdmin = a.me().ID
		}
		out = append(out, a)
	}
	for _, a := range out {
		root := filepath.Join(t.TempDir(), "资产库")
		if err := a.openLibrary(root, true); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// linkAll 让每两台都互相连得上。
func linkAll(t *testing.T, all ...*App) {
	t.Helper()
	for _, a := range all {
		srv := httptest.NewServer(a.routes())
		t.Cleanup(srv.Close)
		for _, b := range all {
			if a != b {
				introduce(a, b, srv.URL)
			}
		}
	}
}

// settleLibs 反复同步、取图，直到都没有事做。
func settleLibs(all ...*App) {
	for range 4 {
		for _, a := range all {
			for _, b := range all {
				if a != b {
					syncFrom(a, b)
				}
			}
			for range 3 {
				a.lib.wake()
				a.libraryWork()
			}
		}
	}
}

func picture(c color.Color) []byte {
	m := image.NewRGBA(image.Rect(0, 0, 40, 50))
	for i := range 2000 {
		m.Set(i%40, i/40, c)
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.Bytes()
}

var (
	red  = picture(color.RGBA{200, 0, 0, 255})
	blue = picture(color.RGBA{0, 0, 200, 255})
)

func (a *App) state() *library.State { lib, _ := a.lib.now(); return lib.State() }

func addAsset(t *testing.T, a *App, name string, pics ...[]byte) string {
	t.Helper()
	_, files := a.lib.now()
	var mood []library.File
	for _, p := range pics {
		f, err := files.Stage(bytes.NewReader(p), "图.png", "image/", 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		mood = append(mood, f)
	}
	me := a.me().ID
	id := library.NewAssetID(me)
	err := a.libCommit(func(*library.State) ([]library.Change, error) {
		return []library.Change{
			{Kind: library.KindAsset, Key: id, Data: library.AssetData{Name: name, Owner: me, OwnerName: a.config().Nickname}},
			{Kind: library.KindLook, Key: library.NewLookID(me), Data: library.LookData{Asset: id, Name: "造型 1", Files: map[string][]library.File{"mood": mood}, Owner: me}},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.libraryWork()
	return id
}

func holders(a *App, id string) (out []string) {
	for _, h := range a.state().Assets[id].Holders {
		out = append(out, h.Name)
	}
	slices.Sort(out)
	return out
}

func (a *App) commitMark(t *testing.T, kind, id string) {
	t.Helper()
	err := a.libCommit(func(*library.State) ([]library.Change, error) {
		out := []library.Change{{Kind: kind, Key: id, Data: library.PurgeData{On: true}}}
		if kind == library.KindHold {
			out = []library.Change{{Kind: kind, Key: library.HoldKey(id, a.me().ID), Data: library.HoldData{}}}
		}
		return out, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLibraryReachesEveryone(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	lin, zhe := all[1], all[2]
	id := addAsset(t, lin, "林晚", red, blue)
	if got := holders(lin, id); !slices.Equal(got, []string{"小林"}) {
		t.Fatalf("上传人自己存一份：%v", got)
	}
	linkAll(t, all...)
	settleLibs(all...)
	// 资料和小图每人都有，原图只有上传人和管理员有
	for _, a := range all {
		lib, files := a.lib.now()
		x := lib.State().Assets[id]
		if x == nil || x.Name != "林晚" {
			t.Fatalf("%s 没有收到", a.config().Nickname)
		}
		for h := range lib.State().Thumbs() {
			if !files.HasThumb(h) {
				t.Errorf("%s 缺小图", a.config().Nickname)
			}
		}
		if want := a != zhe; (len(files.Missing(lib.State(), id, nil)) == 0) != want {
			t.Errorf("%s 存着原图：%v，应该是 %v", a.config().Nickname, !want, want)
		}
	}
	if got := holders(zhe, id); !slices.Equal(got, []string{"小林", "莫"}) || !zhe.state().Safe(id) {
		t.Errorf("应该有两份：%v", got)
	}
	// 上传人退出了，也能从管理员那里下载
	offline(zhe, lin)
	if err := zhe.lib.askDownload(id, true); err != nil {
		t.Fatal(err)
	}
	zhe.lib.wake()
	for range 3 {
		zhe.libraryWork()
	}
	_, files := zhe.lib.now()
	if b, err := os.ReadFile(filepath.Join(files.Root(), "资产保存", "林晚", "造型 1", "林晚_造型 1_PIC1.png")); err != nil || !bytes.Equal(b, red) {
		t.Errorf("没有存到「资产保存」：%v", err)
	}
	if len(holders(zhe, id)) != 3 || zhe.lib.isAsked(id) || len(zhe.lib.jobs) != 0 {
		t.Errorf("存完以后：%v，还在下载 %v", holders(zhe, id), zhe.lib.jobs)
	}
}

func TestCleaningKeepsOriginalUntilAdminHasIt(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	_, files := lin.lib.now()
	saved := filepath.Join(files.Root(), "资产保存", "林晚", "造型 1", "林晚_造型 1_PIC1.png")
	// 管理员没开机时就清理本机的：原图先留着
	ok(t, lin, "keep/"+id, obj{"on": false})
	lin.libraryWork()
	if _, err := os.Stat(saved); err != nil || view(t, lin).asset(id).Local != "leaving" {
		t.Fatalf("管理员还没有收到，不能删：%v", err)
	}
	linkAll(t, all...)
	settleLibs(all...)
	if _, err := os.Stat(saved); err == nil {
		t.Error("管理员收全以后，上传人清理掉的要删掉")
	}
	if got := holders(lin, id); !slices.Equal(got, []string{"莫"}) || view(t, lin).asset(id).Local != "" {
		t.Errorf("应该只剩管理员那份：%v", got)
	}
	deny(t, mo, "最后的备份", "keep/"+id, obj{"on": false})
	ok(t, lin, "keep/"+id, obj{"on": true}) // 又要了
	settleLibs(all...)
	if _, err := os.Stat(saved); err != nil || view(t, lin).asset(id).Local != "saved" {
		t.Errorf("重新下载：%v", err)
	}
}

// 清理过自己那份，又往里面传了新造型：新的原图要留住，直到管理员收到。
func TestUploadAfterCleaningIsKept(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, lin, "keep/"+id, obj{"on": false})
	settleLibs(all...)
	if got := holders(mo, id); !slices.Equal(got, []string{"莫"}) {
		t.Fatalf("%v", got)
	}
	ok(t, lin, "looks", obj{"asset": id, "name": "红裙", "files": obj{"mood": []any{stagePic(t, lin, blue, "b.png")}}})
	lin.lib.wake()
	lin.libraryWork()
	_, files := lin.lib.now()
	if files.Folder(id) == "" {
		t.Error("新的原图没有放好")
	}
	settleLibs(all...)
	if got := holders(mo, id); !slices.Equal(got, []string{"小林", "莫"}) || !mo.state().Safe(id) {
		t.Errorf("%v", got)
	}
}

// 后台刚把原图放好、还没写记录时，用户点了清理：不能又写成存着。
func TestCleaningWinsOverSaving(t *testing.T) {
	a := libTeam(t, "莫", "小林")[1]
	id := addAsset(t, a, "林晚", red)
	lib, files := a.lib.now()
	ok(t, a, "looks", obj{"asset": id, "name": "红裙", "files": obj{"mood": []any{stagePic(t, a, blue, "b.png")}}})
	before := lib.State()
	ok(t, a, "keep/"+id, obj{"on": false})
	if err := a.settle(before, files, id, nil); err != nil {
		t.Fatal(err)
	}
	if got := holders(a, id); len(got) != 0 {
		t.Errorf("清理以后又变成存着：%v", got)
	}
}

// 从资产库里删除以后，动手删的人自己那份移走；别人下载过的先留着，问他清理还是保留。管理员的电脑也一样要问，创建人误删了还有底。
func TestDeletedAssetAsksOthers(t *testing.T) {
	for _, by := range []int{0, 1} { // 管理员删的、创建人删的
		all := libTeam(t, "莫", "小林", "阿哲", "路人")
		lin, zhe, other := all[1], all[2], all[3]
		id := addAsset(t, lin, "林晚", red)
		look := ok(t, lin, "looks", obj{"asset": id, "name": "红裙", "files": obj{"mood": []any{stagePic(t, lin, blue, "b.png")}}})["id"]
		linkAll(t, all...)
		settleLibs(all...)
		ok(t, zhe, "keep/"+id, obj{"on": true})
		settleLibs(all...)
		asked := func(a *App) string {
			var out []string
			for _, n := range view(t, a).Notes {
				if n.Kind == "gone" && n.New {
					out = append(out, n.Name+n.By)
				}
			}
			return strings.Join(out, "；")
		}
		who := all[by].config().Nickname
		ok(t, all[by], "purge/"+look, obj{})
		settleLibs(all...)
		for i, a := range all {
			want, tree := "造型「林晚 / 红裙」"+who, true
			if i == by || a == other {
				want, tree = "", false
			}
			if got := asked(a); got != want || strings.Contains(rvTree(a), "红裙") != tree {
				t.Errorf("%s 删除造型后，%s：%q，本机 %q", who, a.config().Nickname, got, rvTree(a))
			}
		}
		if x := view(t, zhe).asset(id); x.Local != "saved" || !slices.ContainsFunc(x.Holders, func(h holderView) bool { return h.Name == "阿哲" && h.Current && !h.Part }) {
			t.Errorf("只是删了一套造型，不用他再点更新：%+v", x)
		}
		ok(t, zhe, "gone/"+look, obj{"on": true})
		if asked(zhe) != "" || strings.Contains(rvTree(zhe), "红裙") || !strings.Contains(rvTree(zhe), "造型 1") {
			t.Errorf("清理这套，别的不动：%q", rvTree(zhe))
		}
		ok(t, all[by], "purge/"+id, obj{})
		settleLibs(all...)
		for i, a := range all {
			if a.state().Assets[id].Purged != true || view(t, a).asset(id) != nil {
				t.Errorf("%s 还看得到", a.config().Nickname)
			}
			if got := asked(a); (got == "资产「林晚」"+who) != (i != by && a != other) {
				t.Errorf("%s 删除资产后，%s：%q", who, a.config().Nickname, got)
			}
		}
		if rvTree(all[by]) != "" {
			t.Errorf("自己删除的，自己那份也移走：%q", rvTree(all[by]))
		}
		ok(t, zhe, "gone/"+id, obj{"on": false})
		settleLibs(all...)
		if asked(zhe) != "" || !strings.Contains(rvTree(zhe), "造型 1") {
			t.Errorf("保留：文件不动，也不再问：%q %q", asked(zhe), rvTree(zhe))
		}
		deny(t, zhe, "已经不在了", "gone/a-xx", obj{"on": true})
	}
}

// 只下载、只清理一套造型：别的几套不受影响，「存着的人」里写明只存了一部分。
func TestLooksAreKeptOneByOne(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	id := addAsset(t, lin, "林晚", red)
	red2 := ok(t, lin, "looks", obj{"asset": id, "name": "红裙", "files": obj{"mood": []any{stagePic(t, lin, blue, "b.png")}}})["id"]
	linkAll(t, all...)
	settleLibs(all...)
	one := lin.state().LooksOf(id)[0].ID
	see := func(a *App) string {
		t.Helper()
		v := view(t, a)
		out := v.asset(id).Local + "/" + v.look(one).Local + "/" + v.look(red2).Local
		for _, h := range v.asset(id).Holders {
			out += fmt.Sprintf(" %s%v%v", h.Name, h.Current, h.Part)
		}
		return out
	}
	is := func(when string, a *App, want string) {
		t.Helper()
		settleLibs(all...)
		if got := see(a); got != want {
			t.Errorf("%s：%s，应该是 %s", when, got, want)
		}
	}
	ok(t, zhe, "keep/"+red2, obj{"on": true})
	is("只下载红裙", zhe, "part//saved 小林truefalse 莫truefalse 阿哲truetrue")
	if tree := rvTree(zhe); !strings.Contains(tree, "林晚_红裙_PIC1") || strings.Contains(tree, "造型 1") {
		t.Errorf("%q", tree)
	}
	ok(t, zhe, "keep/"+id, obj{"on": true})
	is("补全", zhe, "saved/saved/saved 小林truefalse 莫truefalse 阿哲truefalse")
	ok(t, zhe, "keep/"+one, obj{"on": false})
	is("清理一套", zhe, "part//saved 小林truefalse 莫truefalse 阿哲truetrue")
	ok(t, zhe, "keep/"+red2, obj{"on": false})
	is("最后一套也清理，就是整项都不要了", zhe, "// 小林truefalse 莫truefalse")
	if rvTree(zhe) != "" {
		t.Errorf("%q", rvTree(zhe))
	}
	deny(t, mo, "最后的备份", "keep/"+one, obj{"on": false})
	// 创建人自动存全部，也能只清理一套；又往里面传了图，就重新存着
	ok(t, lin, "keep/"+red2, obj{"on": false})
	is("创建人清理一套", lin, "part/saved/ 小林truetrue 莫truefalse")
	ok(t, lin, "looks/"+red2, obj{"name": "红裙", "files": obj{"mood": []any{stagePic(t, lin, picture2(5), "c.png")}}})
	is("又传了图", lin, "saved/saved/saved 小林truefalse 莫truefalse")
	// 下载到一半取消：没存全的不留，当没下载过
	offline(zhe, lin)
	offline(zhe, mo)
	ok(t, zhe, "keep/"+one, obj{"on": true})
	zhe.libraryWork()
	if j := view(t, zhe).asset(id).Job; j == nil {
		t.Error("要看得到正在下载")
	}
	ok(t, zhe, "keep/"+id, obj{"stop": true})
	zhe.libraryWork()
	if got := see(zhe); got != "// 小林truefalse 莫truefalse" || zhe.lib.isAsked(id) {
		t.Errorf("取消下载：%s", got)
	}
}

// 项目正在用的资产，创建人不能删，管理员能删；移出项目以后就能删了。
func TestCreatorCannotDeleteAssetInUse(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	addTestProject(t, zhe, testCode, "星河")
	settleAfter(t, zhe)
	a, b := addAsset(t, lin, "林晚", red), addAsset(t, lin, "顾沉", blue)
	linkAll(t, all...)
	settleLibs(all...)
	ref := zhe.pj().id
	ok(t, zhe, "picks", obj{"project": ref, "add": []string{a, b}, "remove": []string{}})
	settleLibs(all...)
	deny(t, lin, "项目「星河」正在用", "purge/"+a, obj{})
	ok(t, zhe, "picks", obj{"project": ref, "add": []string{}, "remove": []string{a}})
	settleLibs(all...)
	ok(t, lin, "purge/"+a, obj{})
	ok(t, mo, "purge/"+b, obj{})
	settleLibs(all...)
	if v := view(t, zhe); v.asset(a) != nil || v.asset(b) != nil {
		t.Error("删除以后还在")
	}
}

func TestNewOwnerGetsACopy(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, mo, "林晚", red)
	linkAll(t, all...)
	settleLibs(all...)
	if len(holders(mo, id)) != 1 {
		t.Fatal("分配以前只有管理员一份")
	}
	err := mo.libCommit(func(s *library.State) ([]library.Change, error) {
		d := s.Assets[id].AssetData
		d.Owner, d.OwnerName = lin.me().ID, "小林"
		return []library.Change{{Kind: library.KindAsset, Key: id, Data: d}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	settleLibs(all...)
	if got := holders(mo, id); !slices.Equal(got, []string{"小林", "莫"}) {
		t.Errorf("新创建人要自动存一份：%v", got)
	}
}

// 管理员连不到上传人，上传人连得到管理员：记录、小图、原图都由上传人送过去。
func TestLibraryIsPushedOneWay(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	pushWait = 0
	id := addAsset(t, lin, "林晚", red, blue)
	srv := httptest.NewServer(mo.routes())
	t.Cleanup(srv.Close)
	introduce(mo, lin, srv.URL)
	for range 4 {
		syncFrom(lin, mo)
		mo.lib.wake()
		mo.libraryWork()
	}
	if got := holders(mo, id); !slices.Equal(got, []string{"小林", "莫"}) {
		t.Errorf("管理员没有收全：%v", got)
	}
	_, files := mo.lib.now()
	for h := range mo.state().Thumbs() {
		if !files.HasThumb(h) {
			t.Error("管理员缺小图")
		}
	}
	// 不缺的不收
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/peer/library/file/"+strings.Repeat("a", 64), strings.NewReader("x"))
	req.Host = "127.0.0.1"
	mo.routes().ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Errorf("不需要的文件也收下了：%d", w.Code)
	}
}

// 传到一半断了，接着传；有人给的内容不对，换一个人。
func TestOriginalResumesAndRejectsWrongContent(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, mo, lin)
	settleLibs(mo, lin)
	var cut, asked atomic.Int32
	hash := mo.state().FilesOf(id)[0].Hash
	front := func(a *App, bad bool) string {
		inner := a.routes()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/peer/library/file/") {
				if bad {
					w.Write(bytes.Repeat([]byte("x"), len(red)))
					return
				}
				if cut.Add(1) == 1 { // 第一次只给一半
					w.Header().Set("Content-Length", "1000")
					w.Write(red[:20])
					panic(http.ErrAbortHandler)
				}
				if r.Header.Get("Range") == "bytes=20-" {
					asked.Add(1)
				}
			}
			inner.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	introduce(mo, zhe, front(mo, false))
	introduce(lin, zhe, front(lin, true)) // 小林那里的内容是假的
	syncFrom(zhe, mo)
	zhe.lib.askDownload(id, true)
	for range 6 {
		zhe.lib.wake()
		zhe.libraryWork()
	}
	_, files := zhe.lib.now()
	if p, ok := files.Path(hash); !ok {
		t.Fatalf("没有取到，%v", zhe.lib.jobs[id])
	} else if b, _ := os.ReadFile(p); !bytes.Equal(b, red) {
		t.Error("内容不对")
	}
	if cut.Load() < 2 {
		t.Error("没有重试")
	}
}

func TestLibraryStopsWhenDiskIsLow(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	id := addAsset(t, lin, "林晚", red)
	freeSpace = func(string) (uint64, error) { return 10 << 30, nil }
	linkAll(t, all...)
	settleLibs(all...)
	if len(holders(mo, id)) != 1 || !mo.lib.low || !strings.Contains(mo.lib.jobs[id].err, "磁盘快满了") {
		t.Errorf("快满了还在自动存：%v", holders(mo, id))
	}
	freeSpace = func(string) (uint64, error) { return 100 << 30, nil }
	settleLibs(all...)
	if len(holders(mo, id)) != 2 || mo.lib.low {
		t.Error("腾出空间后要接着存")
	}
}

func TestMovedLibraryIsNotRecreated(t *testing.T) {
	a := libTeam(t, "莫")[0]
	addAsset(t, a, "林晚", red)
	_, files := a.lib.now()
	root := files.Root()
	if err := os.Rename(root, root+"挪走"); err != nil {
		t.Fatal(err)
	}
	b, err := newApp(a.dataDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	b.editConfig(func(c *Config) { c.LibraryDir = root })
	b.tryLibrary()
	if lib, _ := b.lib.now(); lib != nil || !strings.Contains(b.lib.err, "找不到「资产库」文件夹") {
		t.Fatalf("%q", b.lib.err)
	}
	if _, err := os.Stat(root); err == nil {
		t.Error("不能悄悄建一个空的")
	}
	os.Rename(root+"挪走", root)
	b.tryLibrary()
	if lib, _ := b.lib.now(); lib == nil || len(lib.State().Assets) != 1 {
		t.Error("放回原处要能恢复")
	}
}

// 旧版本没有资产库，照常同步审片。
func TestOldVersionsIgnoreLibrary(t *testing.T) {
	a, b := newTestApp(t, "新"), newTestApp(t, "旧")
	if err := a.openLibrary(filepath.Join(t.TempDir(), "资产库"), true); err != nil {
		t.Fatal(err)
	}
	serve(t, a, b)
	serve(t, b, a)
	syncFrom(a, b)
	syncFrom(b, a)
	if b.lib.info() != nil || len(a.pj().peers()) != 1 || len(b.pj().peers()) != 1 {
		t.Error("没有资产库的电脑也要能一起审片")
	}
}

// 随便编的设备 ID 不能把内存占满。
func TestMadeUpDevicesAreForgotten(t *testing.T) {
	a := libTeam(t, "莫")[0]
	h := a.routes()
	for range 2*maxDevices + 50 {
		r := httptest.NewRequest("GET", "http://127.0.0.1:28380/peer/library/need", nil)
		r.Header.Set(fromHeader, fakeID())
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if n := len(a.lib.peers); n > 2*maxDevices {
		t.Errorf("记了 %d 台", n)
	}
}

// 托盘图标上的数字是审片和资产库加起来的，菜单里各一行；看过、处理过以后马上减掉。
func TestTrayCountsBoth(t *testing.T) {
	for _, c := range []struct {
		review, library int
		both            bool
		want            trayNews
	}{
		{0, 0, true, trayNews{}},
		{3, 0, false, trayNews{"3", "3 条新提醒", ""}}, // 还没开放的同事和以前一样
		{3, 1, true, trayNews{"4", "审片 3 条新提醒", "资产库 1 条新通知"}},
		{0, 2, true, trayNews{"2", "", "资产库 2 条新通知"}},
	} {
		if got := newsFor(c.review, c.library, c.both); got != c.want {
			t.Errorf("%+v：%+v", c, got)
		}
	}
	all := libTeam(t, "莫", "小林", "阿哲")
	lin, zhe := all[1], all[2]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, zhe, "keep/"+id, obj{"on": true})
	settleLibs(all...)
	shown := func() int { // 图标上现在用的数字
		zhe.mu.Lock()
		defer zhe.mu.Unlock()
		return zhe.libUnread
	}
	ok(t, lin, "purge/"+id, obj{})
	settleLibs(all...)
	if zhe.checkInbox(); shown() != 0 {
		t.Error("还没开放的同事不知道有资产库，不能显示")
	}
	if err := all[0].launchLibrary(); err != nil {
		t.Fatal(err)
	}
	zhe.heardOpen(all[0].config().LibraryOpen)
	if zhe.checkInbox(); shown() != 1 {
		t.Errorf("下载过的资产被删除：%d 条", shown())
	}
	ok(t, zhe, "gone/"+id, obj{"on": true})
	if shown() != 0 {
		t.Errorf("处理完要马上减掉：%d 条", shown())
	}
}
