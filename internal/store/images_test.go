package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// album 是一个能写批注、传图片的测试批注库。
type album struct {
	*Store
	t     *testing.T
	me    *Identity
	share string
	clock int64
}

func newAlbum(t *testing.T) *album {
	a := &album{t: t, me: newTestIdentity(t), share: t.TempDir()}
	a.reopen()
	return a
}

func (a *album) reopen() {
	a.t.Helper()
	st, err := Open(a.share, testProject)
	if err != nil {
		a.t.Fatal(err)
	}
	a.Store = st
}

func (a *album) upload(content string) string {
	a.t.Helper()
	name, err := a.PutImage([]byte(content), "png")
	if err != nil {
		a.t.Fatal(err)
	}
	return name
}

// note 写一条批注，返回批注 ID。
func (a *album) note(images ...string) string {
	a.t.Helper()
	ann := AuthorTag(a.me.ID) + RandomHex(8)
	return a.add(&Record{ID: ann, Type: "create", Ann: ann, Video: &VideoRef{FP: "f", Owner: a.me.ID}, Content: &Content{Text: "x", Attachments: images}})
}

func (a *album) add(r *Record) string {
	a.t.Helper()
	a.clock++
	r.Clock = a.clock
	if ok, err := a.Add(signed(a.t, a.me, r)); !ok || err != nil {
		a.t.Fatalf("没加上：%v %v", ok, err)
	}
	return r.ID
}

func (a *album) remove(ann string) {
	a.add(&Record{ID: RandomHex(16), Type: "delete", Ann: ann})
}

func (a *album) age(path string, d time.Duration) {
	a.t.Helper()
	past := time.Now().Add(-d)
	if err := os.Chtimes(path, past, past); err != nil {
		a.t.Fatal(err)
	}
}

func (a *album) has(image string) bool { return exists(a.ImagePath(image)) }

const day = 24 * time.Hour

// 传上来还没发布的图片留 7 天，再传一次重新算；批注在用的一直留着。没删过批注的项目也清理。
func TestDraftImagesKeptAWeek(t *testing.T) {
	a := newAlbum(t)
	draft, old, again, used := a.upload("写到一半"), a.upload("早就不要了"), a.upload("又贴了一次"), a.upload("发布了")
	a.note(used)
	a.age(a.ImagePath(draft), 6*day)
	for _, n := range []string{old, again, used} {
		a.age(a.ImagePath(n), 8*day)
	}
	a.upload("又贴了一次")
	mine := filepath.Join(a.Dir(), "images", "用户自己放的.png")
	touch(t, mine, "x")
	a.age(mine, 30*day)
	a.GC()
	if !a.has(draft) || !a.has(again) || !a.has(used) {
		t.Errorf("都应该还在：没发布的 %v，重新贴的 %v，批注在用的 %v", a.has(draft), a.has(again), a.has(used))
	}
	if a.has(old) {
		t.Error("超过 7 天没发布的应该清掉")
	}
	if !exists(mine) {
		t.Error("不是程序存的不能动")
	}
}

// 删掉批注时，它用过的图片马上清掉，不用等 7 天；别的批注在用的、另一条草稿正要用的留着。
func TestDeletedAnnotationImages(t *testing.T) {
	a := newAlbum(t)
	only, shared, redraft, edited := a.upload("只有它用"), a.upload("两条都用"), a.upload("又贴进草稿"), a.upload("改之前用的")
	ann := a.note(only, shared, redraft, edited)
	a.add(&Record{ID: RandomHex(16), Type: "edit", Ann: ann, Content: &Content{Text: "改了", Attachments: []string{only, shared, redraft}}})
	a.note(shared)
	a.upload("又贴进草稿")
	a.remove(ann)
	if a.has(only) || a.has(edited) {
		t.Errorf("没人用的应该马上清掉：%v %v", a.has(only), a.has(edited))
	}
	if !a.has(shared) || !a.has(redraft) {
		t.Errorf("还要用的应该留着：%v %v", a.has(shared), a.has(redraft))
	}
}

// 有批注记录读不出来时，不知道它用了哪些图片，不能清理；补回来以后照常。
func TestUnreadableRecordKeepsImages(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件权限模拟读不出来")
	}
	a := newAlbum(t)
	shot, junk := a.upload("批注的截图"), a.upload("没人要的")
	ann := a.note(shot)
	other := a.note(shot)
	a.age(a.ImagePath(shot), 30*day)
	a.age(a.ImagePath(junk), 30*day)
	os.Chmod(a.RecordPath(ann), 0)
	a.reopen()
	a.GC()
	a.remove(other)
	if a.Has(ann) || !a.has(shot) || !a.has(junk) {
		t.Fatalf("读不出来的时候什么图片都不能清：%v %v", a.has(shot), a.has(junk))
	}
	os.Chmod(a.RecordPath(ann), 0o644)
	before := a.Version()
	a.GC()
	if !a.Has(ann) || a.Version() == before {
		t.Fatal("能读了以后不用重启就应该补回来")
	}
	if !a.has(shot) || a.has(junk) {
		t.Errorf("补回来以后照常清理：在用的 %v，没人要的 %v", a.has(shot), a.has(junk))
	}
	if n := len(a.MissingImages()); n != 0 {
		t.Errorf("不该缺图片：%d", n)
	}
}

// 坏掉的记录从同事那里补回来以后，也恢复清理。
func TestDamagedRecordReplaced(t *testing.T) {
	a := newAlbum(t)
	junk := a.upload("没人要的")
	ann := a.note()
	good := a.Get(ann)
	a.age(a.ImagePath(junk), 30*day)
	os.WriteFile(a.RecordPath(ann), make([]byte, 50), 0o644)
	a.reopen()
	a.GC()
	if a.Has(ann) || !a.has(junk) {
		t.Fatal("记录坏了，先不清理图片")
	}
	if ok, err := a.Add(good); !ok || err != nil {
		t.Fatalf("同事那里的应该能补上：%v", err)
	}
	a.GC()
	if a.has(junk) {
		t.Error("补上以后应该照常清理")
	}
	a.reopen()
	if !a.Has(ann) {
		t.Error("坏的文件应该换成了好的")
	}
}

// 晚读出来的删除记录、已经删掉的批注，和打开时一样处理。
func TestRereadDeleted(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件权限模拟读不出来")
	}
	a := newAlbum(t)
	shot := a.upload("截图")
	ann := a.note(shot)
	create, _ := os.ReadFile(a.RecordPath(ann))
	a.clock++
	del := signed(t, a.me, &Record{ID: RandomHex(16), Type: "delete", Ann: ann, Clock: a.clock})
	writeJSONFile(t, a.RecordPath(del.ID), del)
	os.Chmod(a.RecordPath(del.ID), 0)
	a.reopen()
	if !a.Has(ann) {
		t.Fatal("删除记录读不出来，批注暂时还在")
	}
	os.Chmod(a.RecordPath(del.ID), 0o644)
	a.GC()
	if a.Has(ann) || !a.IsDeleted(ann) || a.has(shot) || exists(a.RecordPath(ann)) {
		t.Error("读到删除记录以后，批注和它的截图都应该没了")
	}
	// 反过来：删除记录在，批注的记录读不出来
	os.WriteFile(a.RecordPath(ann), create, 0)
	a.reopen()
	os.Chmod(a.RecordPath(ann), 0o644)
	a.GC()
	if a.Has(ann) || exists(a.RecordPath(ann)) {
		t.Error("已经删掉的批注不该复活")
	}
}

// 写到一半留下的临时文件，超过一天的清掉；刚写的、不是程序的不动。
func TestTempFilesSwept(t *testing.T) {
	a := newAlbum(t)
	var olds []string
	for _, p := range []string{"records/" + RandomHex(16) + ".json.0612761a.tmp", "images/x.png.64509089.tmp", "versions.json.new.abcdef01.tmp"} {
		p = filepath.Join(a.Dir(), filepath.FromSlash(p))
		touch(t, p, "写了一半")
		a.age(p, 25*time.Hour)
		olds = append(olds, p)
	}
	fresh := filepath.Join(a.Dir(), "records", "y.json.0612761a.tmp")
	touch(t, fresh, "正在写")
	mine := filepath.Join(a.Dir(), "笔记.tmp")
	touch(t, mine, "用户自己的")
	a.age(mine, 100*day)
	a.GC()
	for _, p := range olds {
		if exists(p) {
			t.Errorf("应该清掉 %s", filepath.Base(p))
		}
	}
	if !exists(fresh) || !exists(mine) {
		t.Error("刚写的、不是程序的不该动")
	}
}

// 某个人的、有批注的文件：同一个文件记了几次、中间改过名字的，照最后写的那条；删掉的批注不算。
func TestAnnotatedOf(t *testing.T) {
	a, b := newAlbum(t), newTestIdentity(t)
	put := func(fp, name, owner string) string {
		ann := AuthorTag(a.me.ID) + RandomHex(8)
		return a.add(&Record{ID: ann, Type: "create", Ann: ann, Video: &VideoRef{FP: fp, Name: name, Owner: owner, FPS: 25}, Content: &Content{Text: "x"}})
	}
	put("1", "旧名字.mp4", a.me.ID)
	put("1", "新名字.mp4", a.me.ID)
	put("2", "同事的.mp4", b.ID)
	put("3", "两个人都有.mp4", a.me.ID)
	put("3", "两个人都有（同事的）.mp4", b.ID)
	a.remove(put("4", "删掉的.mp4", a.me.ID))
	mine := a.AnnotatedOf(a.me.ID)
	if len(mine) != 2 || mine["1"].Name != "新名字.mp4" || mine["1"].FPS != 25 || mine["3"].Name != "两个人都有.mp4" {
		t.Errorf("AnnotatedOf：%+v", mine)
	}
}

// 清理翻到一张没人要的旧图，还没来得及删，刚好又有人传了同一张：不能把刚传的删掉。
func TestGCWhileUploading(t *testing.T) {
	a := newAlbum(t)
	for i := range 1500 { // 图片多，翻一遍文件夹要花点时间。名字排在后面，翻到那张旧图以后还要接着翻一阵
		touch(t, a.ImagePath(fmt.Sprintf("f%063x.png", i)), "x")
	}
	for i := range 40 {
		content := fmt.Sprint("旧图", i)
		sum := sha256.Sum256([]byte(content))
		p := a.ImagePath(hex.EncodeToString(sum[:]) + ".png")
		touch(t, p, content)
		a.age(p, 30*day)
		var wg sync.WaitGroup
		wg.Go(a.GC)
		time.Sleep(time.Duration(i) * 300 * time.Microsecond) // 翻一遍要 10 毫秒左右，每次错开一点
		name := a.upload(content)
		wg.Wait()
		if !a.has(name) {
			t.Fatalf("第 %d 张刚传上来就被清掉了", i)
		}
	}
}
