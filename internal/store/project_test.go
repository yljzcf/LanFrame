package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func newInfo(t *testing.T, id *Identity, name string, clock, at int64) *ProjectInfo {
	t.Helper()
	p := &ProjectInfo{Project: testProject, Name: name, Lead: id.ID, Clock: clock, Time: at, By: id.ID}
	if err := id.SignInfo(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// 项目信息：不管按什么顺序收到，最后都一样；签名不对、别的项目的不收。
func TestProjectInfoMerge(t *testing.T) {
	a, b := newTestIdentity(t), newTestIdentity(t)
	first := newInfo(t, a, "先建的", 1, 100)
	second := newInfo(t, b, "后建的", 1, 200)
	edit1 := newInfo(t, a, "先改的", 2, 300)
	edit2 := newInfo(t, b, "后改的", 2, 400)
	final := func(infos ...*ProjectInfo) string {
		st, err := Open(t.TempDir(), testProject)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range infos {
			if _, err := st.SetInfo(p); err != nil {
				t.Fatal(err)
			}
		}
		return st.Info().Name
	}
	if x, y := final(first, second), final(second, first); x != "先建的" || y != "先建的" {
		t.Errorf("各自新建后碰上，应该留最早建的：%s、%s", x, y)
	}
	if x, y := final(first, edit1, edit2), final(edit2, edit1, second); x != "后改的" || y != "后改的" {
		t.Errorf("都改过，应该留最晚改的：%s、%s", x, y)
	}

	share := t.TempDir()
	st, _ := Open(share, testProject)
	forged := *first
	forged.Name = "被篡改"
	if _, err := st.SetInfo(&forged); err == nil {
		t.Error("签名对不上的不应该收")
	}
	other := &ProjectInfo{Project: "别的项目", Name: "x", Clock: 1, Time: 1, By: a.ID}
	a.SignInfo(other)
	if _, err := st.SetInfo(other); err == nil {
		t.Error("别的项目的信息不应该收")
	}
	st.SetInfo(first)
	if st, err := Open(share, testProject); err != nil || st.Info() == nil || st.Info().Name != "先建的" {
		t.Errorf("重新打开后项目信息应该还在：%v", err)
	}
}

// 一个文件夹只能给一个项目用；别的项目的批注，手动拷进来也不收。
func TestFolderBelongsToOneProject(t *testing.T) {
	a := newTestIdentity(t)
	share := t.TempDir()
	st, err := Open(share, testProject)
	if err != nil {
		t.Fatal(err)
	}
	st.SetInfo(newInfo(t, a, "甲", 1, 1))
	var other *OtherProjectError
	if _, err := Open(share, "ffffffffffffffff"); !errors.As(err, &other) || other.Name != "甲" {
		t.Fatalf("别的项目不应该能打开这个文件夹：%v", err)
	}

	ann := AuthorTag(a.ID) + RandomHex(8)
	r := &Record{ID: ann, Type: "create", Ann: ann, Clock: 1, Author: a.ID, Project: "ffffffffffffffff",
		Video: &VideoRef{FP: "f", Owner: a.ID}, Content: &Content{Text: "别的项目的"}}
	a.Sign(r)
	if _, err := st.Add(r); err == nil {
		t.Fatal("别的项目的批注不应该收")
	}
	writeJSONFile(t, st.RecordPath(ann), r)
	st, _ = Open(share, testProject)
	if st.Has(ann) {
		t.Fatal("手动拷进来的别的项目的批注不应该加载")
	}
	// 只是 project.json 被删了：不算旧批注，别的项目还是不能用
	os.Remove(filepath.Join(share, SyncDirName, projectFileName))
	if _, err := Open(share, testProject); !errors.As(err, &other) {
		t.Fatalf("记录是别的项目的，不应该能打开：%v", err)
	}
}

// 有项目以前写的旧批注收进"旧批注"，截图也在；版本和备份的记录不动。
func TestShelveOldRecords(t *testing.T) {
	share := t.TempDir()
	dir := filepath.Join(share, SyncDirName)
	touch(t, filepath.Join(dir, "records", "aa.json"), `{"id":"aa","type":"create"}`)
	touch(t, filepath.Join(dir, "images", "x.png"), "图")
	touch(t, filepath.Join(dir, "versions.json"), "{}")
	if _, err := Open(share, testProject); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"旧批注/records/aa.json", "旧批注/images/x.png", "versions.json"} {
		if !exists(filepath.Join(dir, filepath.FromSlash(p))) {
			t.Errorf("应该有 %s", p)
		}
	}
	if exists(filepath.Join(dir, "records", "aa.json")) || !exists(filepath.Join(dir, "images")) {
		t.Error("旧批注应该挪走，新的文件夹应该建好")
	}
}
