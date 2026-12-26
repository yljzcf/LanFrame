package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// tree 是一个文件夹里所有文件的内容：相对路径 -> 内容。
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if rel, _ := filepath.Rel(root, p); d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			out[filepath.ToSlash(rel)] = string(data)
		}
		return nil
	})
	return out
}

// 换共享文件夹：批注、截图、名称和版本分组、备份归属都带过去，旧的一点不动。复制和硬链接的结果一样。
func TestCarryOver(t *testing.T) {
	a := newAlbum(t)
	shot, draft := a.upload("截图"), a.upload("还没发布的")
	ann := a.note(shot)
	a.remove(a.note())
	a.SetInfo(newInfo(t, a.me, "春节短片", 1, 1))
	a.age(a.ImagePath(draft), 3*day)
	for name, content := range map[string]string{
		"versions.json": `{"groups":[]}`, "backups.json": `{"x":{}}`, "sources.json": `{"id":"小王"}`,
		"versions.json.bak": `{}`, "versions.json.坏了-1": "x", "a.json.0612761a.tmp": "x", "笔记.txt": "用户放的",
	} {
		touch(t, filepath.Join(a.Dir(), name), content)
	}
	before := tree(t, a.share)

	for _, copying := range []bool{false, true} {
		share := t.TempDir()
		c := &carrier{copying: copying}
		if err := errors.Join(c.notes(a.Dir(), syncDirOf(share)), c.keepers(a.Dir(), syncDirOf(share))); err != nil {
			t.Fatal(err)
		}
		st, err := Open(share, testProject)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Has(ann) || st.Version() != a.Version()-1 || st.Info() == nil || st.Info().Name != "春节短片" || len(st.MissingImages()) != 0 {
			t.Errorf("批注、截图、项目信息都应该带过去：%v %d/%d %+v", st.Has(ann), st.Version(), a.Version(), st.Info())
		}
		got := tree(t, st.Dir())
		for _, name := range []string{"versions.json", "backups.json", "sources.json", "images/" + shot, "images/" + draft} {
			if got[name] != before[SyncDirName+"/"+name] || got[name] == "" {
				t.Errorf("%s 没有带过去：%q", name, got[name])
			}
		}
		for name := range got {
			if strings.HasSuffix(name, ".bak") || strings.Contains(name, "坏了") || strings.HasSuffix(name, ".tmp") || name == "笔记.txt" {
				t.Errorf("不该带 %s", name)
			}
		}
		if info, err := os.Stat(st.ImagePath(draft)); err != nil || time.Since(info.ModTime()) < 2*day {
			t.Errorf("没发布的图片还能留几天，要接着原来的算：%v", err)
		}
		// 在新的里面改、删，旧的不受影响
		if ok, err := st.Add(signed(t, a.me, &Record{ID: RandomHex(16), Type: "delete", Ann: ann, Clock: 100})); !ok || err != nil {
			t.Fatal(err)
		}
		SaveJSON(filepath.Join(st.Dir(), "versions.json"), "新的")
		if after := tree(t, a.share); len(after) != len(before) || after[SyncDirName+"/versions.json"] != before[SyncDirName+"/versions.json"] ||
			after[SyncDirName+"/images/"+shot] == "" || after[SyncDirName+"/records/"+ann+".json"] == "" {
			t.Errorf("旧文件夹应该一点不动：%d 个文件变成 %d 个", len(before), len(after))
		}
	}
}

// 新文件夹里已经有的不动：批注合在一起，名称和版本分组以那边的为准。
func TestCarryOverMerges(t *testing.T) {
	a, b := newAlbum(t), newAlbum(t)
	b.me = a.me
	old, both := a.note(a.upload("旧文件夹的")), a.note()
	b.Add(a.Get(both))
	there := b.note(b.upload("新文件夹的"))
	touch(t, filepath.Join(a.Dir(), "versions.json"), `"旧"`)
	touch(t, filepath.Join(b.Dir(), "versions.json"), `"新"`)
	touch(t, filepath.Join(a.Dir(), "backups.json"), `"旧"`)
	if _, err := CarryOver(a.share, b.share, func() {}); err != nil {
		t.Fatal(err)
	}
	b.reopen()
	if !b.Has(old) || !b.Has(both) || !b.Has(there) || len(b.MissingImages()) != 0 {
		t.Errorf("两边的批注都应该在：%v %v %v", b.Has(old), b.Has(both), b.Has(there))
	}
	if got := tree(t, b.Dir()); got["versions.json"] != `"新"` || got["backups.json"] != `"旧"` {
		t.Errorf("那边有的不动，没有的才带：%s %s", got["versions.json"], got["backups.json"])
	}
	// 没有东西可带、带到自己身上，都什么也不做
	n := len(tree(t, b.share))
	if _, err := CarryOver(b.share, b.share, func() {}); err != nil || len(tree(t, b.share)) != n {
		t.Errorf("带到自己身上：%v", err)
	}
	link := filepath.Join(t.TempDir(), "链接")
	if os.Symlink(b.share, link) == nil {
		if _, err := CarryOver(b.share, link, func() {}); err != nil || len(tree(t, b.share)) != n {
			t.Errorf("换个写法指到同一处：%v", err)
		}
	}
	for _, from := range []string{t.TempDir(), filepath.Join(t.TempDir(), "硬盘没接上")} {
		to := t.TempDir()
		if _, err := CarryOver(from, to, func() {}); err != nil || exists(syncDirOf(to)) {
			t.Errorf("旧的里面没有批注，应该什么也不做：%v", err)
		}
	}
}

// 坏的、读不出来的不能拦着换文件夹；存不进新文件夹时要报错，并且把带过去一半的撤掉。
func TestCarryOverFailures(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件权限模拟")
	}
	a := newAlbum(t)
	good, bad := a.note(a.upload("好的")), a.note()
	os.Chmod(a.RecordPath(bad), 0)
	defer os.Chmod(a.RecordPath(bad), 0o644)
	versions := filepath.Join(a.Dir(), "versions.json")
	touch(t, versions+bakExt, `"上一份"`)
	touch(t, versions, "{坏了")

	share := t.TempDir()
	c := &carrier{copying: true} // 复制时才要读
	if err := errors.Join(c.notes(a.Dir(), syncDirOf(share)), c.keepers(a.Dir(), syncDirOf(share))); err != nil {
		t.Fatalf("一条读不出来的不该拦着：%v", err)
	}
	if st, err := Open(share, testProject); err != nil || !st.Has(good) || st.Has(bad) {
		t.Errorf("好的应该带过去：%v", err)
	}
	if got := tree(t, syncDirOf(share))["versions.json"]; got != `"上一份"` {
		t.Errorf("坏了的应该带上一份：%q", got)
	}

	share = t.TempDir()
	records := filepath.Join(syncDirOf(share), "records")
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(records, 0o555) // 图片带得过去，记录存不进去
	_, err := CarryOver(a.share, share, func() {})
	os.Chmod(records, 0o755)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("存不进去应该报错：%v", err)
	}
	if left := tree(t, share); len(left) != 0 || !exists(records) || exists(filepath.Join(syncDirOf(share), "images")) {
		t.Errorf("带过去一半的应该撤掉，原来就有的文件夹留着：%v", left)
	}
}

// 带的时候又写了批注、改了名称：都要带上。停下来以后不再收新的，免得落在旧文件夹里。读不出来的分组记录不拦着批注。
func TestCarryOverWhileWriting(t *testing.T) {
	a, share := newAlbum(t), t.TempDir()
	first := a.note()
	versions := filepath.Join(a.Dir(), "versions.json")
	touch(t, versions, `"旧的"`)
	var late, shot string
	lost, err := CarryOver(a.share, share, func() {
		shot = a.upload("刚传的图")
		late = a.note(shot)
		touch(t, versions, `"新的"`)
		a.Freeze(true)
	})
	if err != nil || lost {
		t.Fatal(lost, err)
	}
	st, err := Open(share, testProject)
	if err != nil || !st.Has(first) || !st.Has(late) || !exists(st.ImagePath(shot)) {
		t.Errorf("带的时候写的也要在：%v", err)
	}
	if got := tree(t, st.Dir())["versions.json"]; got != `"新的"` {
		t.Errorf("名称和分组要是最后的样子：%s", got)
	}
	if _, err := a.PutImage([]byte("x"), "png"); !errors.Is(err, ErrFrozen) {
		t.Errorf("停下以后不该再收图片：%v", err)
	}
	rec := st.Get(late)
	if _, err := a.Add(rec); !errors.Is(err, ErrFrozen) {
		t.Errorf("停下以后不该再收批注：%v", err)
	}
	a.Freeze(false)
	if _, err := a.Add(rec); err != nil {
		t.Errorf("没换成的话要能接着写：%v", err)
	}

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	os.Chmod(versions, 0)
	share = t.TempDir()
	if lost, err = CarryOver(a.share, share, func() {}); err != nil || !lost {
		t.Fatalf("分组记录读不出来，批注照样要带：%v %v", lost, err)
	}
	if st, err = Open(share, testProject); err != nil || !st.Has(first) {
		t.Errorf("批注没带过去：%v", err)
	}
}
