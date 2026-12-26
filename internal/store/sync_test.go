package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func note(t *testing.T, st *Store, id *Identity, clock int64, c Content) *Record {
	t.Helper()
	ann := AuthorTag(id.ID) + RandomHex(8)
	r := signed(t, id, &Record{ID: ann, Type: "create", Ann: ann, Clock: clock, Video: &VideoRef{FP: "f", Owner: id.ID}, Content: &c})
	if ok, err := st.Add(r); !ok || err != nil {
		t.Fatalf("没存进去：%v", err)
	}
	return r
}

// 同事拿着上次的版本号来问，只给之后新增的；被删掉的批注不再给，删除记录要给。
func TestSince(t *testing.T) {
	me := newTestIdentity(t)
	share := t.TempDir()
	st, err := Open(share, testProject)
	if err != nil {
		t.Fatal(err)
	}
	a, b := note(t, st, me, 1, Content{Text: "a"}), note(t, st, me, 2, Content{Text: "b"})
	list, ver := st.Since(0)
	if ver != 2 || len(list) != 2 || list[0].ID != a.ID || list[1].ID != b.ID {
		t.Fatalf("应该按先后给全部：%v %+v", ver, list)
	}
	if list, now := st.Since(ver); len(list) != 0 || now != ver || st.Version() != ver {
		t.Fatalf("没有新的应该是空的：%v %+v", now, list)
	}
	del := signed(t, me, &Record{ID: RandomHex(16), Type: "delete", Ann: a.Ann, Clock: 3, Video: a.Video})
	st.Add(del)
	if list, now := st.Since(ver); now != 3 || len(list) != 1 || list[0].Type != "delete" {
		t.Fatalf("应该只有删除记录：%v %+v", now, list)
	}
	if list, _ := st.Since(0); len(list) != 2 || list[0].ID != b.ID {
		t.Fatalf("删掉的批注不应该再给：%+v", list)
	}
	for _, v := range []int64{-5, 99} {
		if _, now := st.Since(v); now != 3 {
			t.Fatalf("乱给的版本号不能出错：%d", v)
		}
	}
	again, err := Open(share, testProject)
	if err != nil {
		t.Fatal(err)
	}
	if again.Boot() == st.Boot() || again.Version() != 2 {
		t.Fatalf("重新打开后版本号从头数，标记要不一样：%s %d", again.Boot(), again.Version())
	}
}

// 图片：缺哪些、要不要、好不好；坏的删掉当成缺的，读不出来的不删。
func TestImageChecks(t *testing.T) {
	me := newTestIdentity(t)
	share := t.TempDir()
	st, err := Open(share, testProject)
	if err != nil {
		t.Fatal(err)
	}
	name := func(hex string) string { return strings.Repeat(hex, 64) + ".png" }
	shot, err := st.PutImage([]byte("截图"), "png")
	if err != nil {
		t.Fatal(err)
	}
	note(t, st, me, 1, Content{Shot: name("a"), Attachments: []string{shot}})
	note(t, st, me, 5, Content{Shot: name("b")})
	note(t, st, me, 3, Content{Shot: name("c"), Attachments: []string{name("a")}})
	if got := st.MissingImages(); len(got) != 3 || got[0] != name("b") || got[1] != name("a") || got[2] != name("c") {
		t.Fatalf("应该缺三张，新批注用到的在前：%v", got)
	}
	if !st.NeedsImage(name("a")) || st.NeedsImage(shot) || st.NeedsImage(name("d")) || st.NeedsImage("../x") {
		t.Error("只要批注里用到、本机还没有的")
	}
	if err := st.CheckImage(shot); err != nil {
		t.Errorf("好的图片：%v", err)
	}
	if err := st.CheckImage(name("a")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("没有的图片：%v", err)
	}
	path := st.ImagePath(shot)
	os.WriteFile(path, []byte("坏图"), 0o644) // 大小一样，内容变了
	os.Chtimes(path, time.Now(), time.Now().Add(time.Second))
	if err := st.CheckImage(shot); !errors.Is(err, ErrBadImage) {
		t.Errorf("内容对不上应该算坏的：%v", err)
	}
	if !st.NeedsImage(shot) || len(st.MissingImages()) != 4 {
		t.Error("坏的应该删掉，当成缺的")
	}
	if err := st.AddImage(shot, []byte("别的内容")); !errors.Is(err, ErrBadImage) {
		t.Errorf("内容不对的不收：%v", err)
	}
	os.WriteFile(path, []byte("坏图"), 0o644)
	if _, err := st.PutImage([]byte("截图"), "png"); err != nil || st.CheckImage(shot) != nil {
		t.Errorf("本机那份坏了，重新上传应该换成好的：%v", err)
	}

	// 图片文件夹被删了可以建回来；整个共享文件夹不见了不能建
	os.RemoveAll(filepath.Dir(path))
	if len(st.MissingImages()) != 4 || st.AddImage(shot, []byte("截图")) != nil {
		t.Error("只是图片文件夹没了，应该能补回来")
	}
	os.Rename(share, share+"-挪走了")
	if got := st.MissingImages(); got != nil {
		t.Errorf("共享文件夹不见了，不能当成一张都没有：%v", got)
	}
	if _, err := os.Stat(share); err == nil {
		t.Error("不能把消失的共享文件夹重新建出来")
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"小王": "小王", " 小\t王\r\n": "小王", "\u202e倒过来": "倒过来", "a\u2028b": "ab", "👨‍👩‍👧": "👨‍👩‍👧",
		"一二三四五六": "一二三四五", "一二三四 六": "一二三四", "\x00\n": "", "<b>": "<b>",
	} {
		if got := CleanName(in, 5); got != want {
			t.Errorf("CleanName(%q) = %q，应该是 %q", in, got, want)
		}
	}
}

func TestValidDeviceID(t *testing.T) {
	id := newTestIdentity(t).ID
	if !ValidDeviceID(id) {
		t.Error("自己的 ID 应该合法")
	}
	for _, bad := range []string{"", "peer-b", id + "\n", id[:20] + "\r\n" + id[20:], id[:42], id + "A", RandomHex(16)} {
		if ValidDeviceID(bad) {
			t.Errorf("%q 不应该合法", bad)
		}
	}
}
