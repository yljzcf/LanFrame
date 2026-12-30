package main

import (
	"bytes"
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
		out := []library.Change{{Kind: kind, Key: id, Data: library.MarkData{On: true}}}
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
		if want := a != zhe; (len(files.Missing(lib.State(), id)) == 0) != want {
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
	if b, err := os.ReadFile(filepath.Join(files.Root(), "资产保存", "林晚", "造型 1", "氛围图.png")); err != nil || !bytes.Equal(b, red) {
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
	saved := filepath.Join(files.Root(), "资产保存", "林晚", "造型 1", "氛围图.png")
	// 管理员没开机时就清理：资产还在，原图先留着
	lin.commitMark(t, library.KindClean, id)
	lin.commitMark(t, library.KindHold, id)
	lin.libraryWork()
	if _, err := os.Stat(saved); err != nil || lin.state().Assets[id].Gone() {
		t.Fatalf("管理员还没有收到，不能删：%v", err)
	}
	linkAll(t, all...)
	settleLibs(all...)
	if _, err := os.Stat(saved); err == nil {
		t.Error("管理员收全以后，上传人清理掉的要删掉")
	}
	if got := holders(lin, id); !slices.Equal(got, []string{"莫"}) || lin.state().Assets[id].Cleaned == nil {
		t.Errorf("应该只剩管理员那份：%v", got)
	}
	// 管理员也清理：消失，文件进废纸篓
	mo.commitMark(t, library.KindHold, id)
	settleLibs(all...)
	_, files = mo.lib.now()
	if !lin.state().Assets[id].Gone() || files.Folder(id) != "" {
		t.Error("都清理了就要消失")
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
	ok(t, a, "clean/"+id, obj{"on": true})
	if err := a.settle(before, files, id); err != nil {
		t.Fatal(err)
	}
	if got := holders(a, id); len(got) != 0 {
		t.Errorf("清理以后又变成存着：%v", got)
	}
}

func TestPurgeLeavesOthersFiles(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	id := addAsset(t, lin, "林晚", red)
	linkAll(t, all...)
	settleLibs(all...)
	zhe.lib.askDownload(id, true)
	settleLibs(all...)
	mo.commitMark(t, library.KindPurge, id)
	settleLibs(all...)
	for _, a := range all {
		_, files := a.lib.now()
		_, err := os.Stat(filepath.Join(files.Root(), "资产保存", "林晚", "造型 1", "氛围图.png"))
		if !a.state().Assets[id].Gone() || (err == nil) != (a != mo) {
			t.Errorf("%s：消失 %v，文件 %v", a.config().Nickname, a.state().Assets[id].Gone(), err)
		}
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
