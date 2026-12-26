package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// project.json 坏了：有上一份就用，都坏了也能打开，批注不丢，要告诉用户。读不出来时不能往回写。
func TestDamagedProjectInfo(t *testing.T) {
	a := newTestIdentity(t)
	share := t.TempDir()
	path := filepath.Join(share, SyncDirName, projectFileName)
	open := func() *Store {
		t.Helper()
		st, err := Open(share, testProject)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := open()
	st.SetInfo(newInfo(t, a, "旧名字", 1, 1))
	st.SetInfo(newInfo(t, a, "新名字", 2, 2))
	ann := AuthorTag(a.ID) + RandomHex(8)
	r := signed(t, a, &Record{ID: ann, Type: "create", Ann: ann, Clock: 1, Video: &VideoRef{FP: "f", Owner: a.ID}, Content: &Content{Text: "留着"}})
	if _, err := st.Add(r); err != nil {
		t.Fatal(err)
	}
	if st = open(); st.Info().Name != "新名字" || st.Notice() != "" {
		t.Fatalf("好好的不该有提示：%+v %q", st.Info(), st.Notice())
	}

	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(path, 0)
		if _, err := Open(share, testProject); err == nil || !strings.Contains(err.Error(), "project.json") || errors.Is(err, fs.ErrPermission) {
			t.Errorf("读不出来应该当成打不开，说清楚是哪个文件：%v", err)
		}
		os.Chmod(filepath.Dir(path), 0)
		if _, err := Open(share, testProject); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("整个文件夹都没权限的，原样返回，另有说法：%v", err)
		}
		os.Chmod(filepath.Dir(path), 0o755)
		os.Chmod(path, 0o644)
	}

	os.WriteFile(path, make([]byte, 100), 0o644)
	if info, err := ReadProjectInfo(share); err != nil || info.Name != "旧名字" {
		t.Fatalf("选文件夹时坏了也认得出是哪个项目的：%+v %v", info, err)
	}
	if data, _ := os.ReadFile(path); len(data) != 100 || data[0] != 0 {
		t.Fatal("只是看一眼，不该动文件")
	}
	if st = open(); st.Info().Name != "旧名字" || st.Notice() == "" || !st.Has(ann) {
		t.Fatalf("应该用上一份，并且告诉用户：%+v %q", st.Info(), st.Notice())
	}

	os.WriteFile(path, []byte("{"), 0o644)
	os.Remove(path + bakExt)
	if _, err := ReadProjectInfo(share); !errors.Is(err, ErrDamaged) {
		t.Fatalf("都坏了：%v", err)
	}
	var other *OtherProjectError
	if _, err := Open(share, "ffffffffffffffff"); !errors.As(err, &other) {
		t.Fatalf("里面的批注是别的项目的，不能给另一个项目用：%v", err)
	}
	if st = open(); st.Info() != nil || st.Notice() == "" || !st.Has(ann) {
		t.Fatalf("应该能打开，批注还在，信息由主程序重新写：%+v %q", st.Info(), st.Notice())
	}
	if ok, err := st.SetInfo(newInfo(t, a, "重新写的", 1, 3)); !ok || err != nil {
		t.Fatal(err)
	}
	if kept, _ := filepath.Glob(path + ".坏了-*"); len(kept) == 0 {
		t.Error("坏掉的应该留着")
	}
}

// project.json 没了的时候，手动拷进来的几条别的项目的记录，不能让自己的项目打不开。
func TestCheckRecordsByMajority(t *testing.T) {
	a := newTestIdentity(t)
	share := t.TempDir()
	st, err := Open(share, testProject)
	if err != nil {
		t.Fatal(err)
	}
	put := func(project string) {
		ann := AuthorTag(a.ID) + RandomHex(8)
		r := &Record{ID: ann, Type: "create", Ann: ann, Clock: 1, Author: a.ID, Project: project, Video: &VideoRef{FP: "f", Owner: a.ID}, Content: &Content{}}
		a.Sign(r)
		writeJSONFile(t, st.RecordPath(ann), r)
	}
	for range 3 {
		put(testProject)
	}
	put("ffffffffffffffff")
	put("ffffffffffffffff")
	if err := CheckRecords(share, testProject); err != nil {
		t.Errorf("大多数是这个项目的，应该能用：%v", err)
	}
	if err := CheckRecords(share, "ffffffffffffffff"); err == nil {
		t.Error("只有几条是它的，不能把别人的文件夹当成自己的")
	}
	if err := CheckRecords(t.TempDir(), testProject); err != nil {
		t.Errorf("没有记录的文件夹谁都能用：%v", err)
	}
}
