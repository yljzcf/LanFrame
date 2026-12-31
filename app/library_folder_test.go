package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lanreview/internal/library"
	"lanreview/internal/store"
)

// upgraded 是从旧版升级上来的电脑：项目在 base 里，没有「资产库」。返回重新打开的程序，还没开始挪。
func upgraded(t *testing.T, base string, names ...string) *App {
	t.Helper()
	a, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	a.setNickname("小林")
	for _, n := range names {
		dir := filepath.Join(base, n)
		os.MkdirAll(dir, 0o755)
		pj := addNamed(t, a, "码 "+n+" 123456", n, dir)
		os.WriteFile(filepath.Join(dir, store.OutDirName, n+".txt"), []byte(n), 0o644)
		pj.rescan()
	}
	nowOpen(t, a)
	return openAgain(t, a)
}

func addNamed(t *testing.T, a *App, code, name, dir string) *Project {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	pj, _, err := a.addProject(t.Context(), newProject{Code: code, Name: name, Dir: dir, Join: true})
	if err != nil {
		t.Fatal(err)
	}
	a.dl.bg.Wait()
	return pj
}

func openAgain(t *testing.T, a *App) *App {
	t.Helper()
	b, err := newApp(a.dataDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	settleAfter(t, b)
	return b
}

func TestProjectsMoveIntoLibrary(t *testing.T) {
	base := t.TempDir()
	a := upgraded(t, base, "星河", "红裙子")
	a.settleHome()
	home := filepath.Join(base, "资产库")
	if a.config().LibraryDir != home {
		t.Fatalf("「资产库」建在了 %s", a.config().LibraryDir)
	}
	for _, pj := range a.active() {
		c := pj.config()
		if want := filepath.Join(home, "内部审片", c.Name); c.ShareDir != want || c.ToMove {
			t.Errorf("%+v，应该在 %s", c, want)
		}
		if _, err := os.Stat(filepath.Join(base, c.Name)); err == nil {
			t.Error("原来的位置不该还有")
		}
		pj.work(0)
		if pj.getStore() == nil || len(pj.videos.List()) == 0 && pj.shareError() != "" {
			t.Errorf("挪完打不开：%s", pj.shareError())
		}
	}
	if n := a.notice.text(); !strings.Contains(n, "「星河」「红裙子」") || !strings.Contains(n, "重新链接") {
		t.Errorf("没有告诉用户：%s", n)
	}
	b := openAgain(t, a)
	b.settleHome()
	if b.notice.text() != "" {
		t.Errorf("挪过了，不用再说：%s", b.notice.text())
	}
	b.tryLibrary()
	if lib, _ := b.lib.now(); lib == nil {
		t.Error("重启后资产库打不开")
	}
}

// 挪到一半断电：改了名、还没存配置；或者记下了、还没改名。
func TestMoveSurvivesPowerLoss(t *testing.T) {
	for _, renamed := range []bool{true, false} {
		base := t.TempDir()
		a := upgraded(t, base, "星河")
		if err := a.makeHome(filepath.Join(base, "资产库")); err != nil {
			t.Fatal(err)
		}
		c := a.config().Projects[0]
		to := filepath.Join(base, "资产库", "内部审片", "星河")
		store.SaveJSON(a.movingPath(), moving{c.ID, c.ShareDir, to})
		if renamed {
			if err := os.Rename(c.ShareDir, to); err != nil {
				t.Fatal(err)
			}
		}
		b := openAgain(t, a)
		b.settleHome()
		if got := b.config().Projects[0]; got.ShareDir != to || got.ToMove {
			t.Errorf("改过名 %v：%+v", renamed, got)
		}
		b.pj().work(0)
		if b.pj().getStore() == nil {
			t.Error(b.pj().shareError())
		}
		if _, err := os.Stat(b.movingPath()); err == nil {
			t.Error("做完了要清掉记号")
		}
	}
}

func TestMoveRetriesLater(t *testing.T) {
	base := t.TempDir()
	a := upgraded(t, base, "星河", "红裙子")
	away := filepath.Join(base, "星河")
	os.Rename(away, away+"x") // 移动硬盘没接上
	a.settleHome()
	if !strings.Contains(a.notice.text(), "「星河」的文件夹现在找不到") {
		t.Error(a.notice.text())
	}
	os.Rename(away+"x", away)
	b := openAgain(t, a)
	b.settleHome()
	for _, c := range b.config().Projects {
		if !strings.Contains(c.ShareDir, "内部审片") {
			t.Errorf("回来以后要挪：%s", c.ShareDir)
		}
	}
	// 已经定在别处的项目（比如另一块硬盘上）不挪
	other := t.TempDir()
	pj := addNamed(t, b, "别处的 123456", "别处", filepath.Join(b.config().LibraryDir, library.ReviewDir, "别处"))
	if err := b.editConfig(func(c *Config) { c.project(pj.id).ShareDir = other }); err != nil {
		t.Fatal(err)
	}
	c := openAgain(t, b)
	c.settleHome()
	if got, _ := c.projectConfig(c.active()[2].id); got.ShareDir != other {
		t.Errorf("用户自己选的位置被挪了：%s", got.ShareDir)
	}
}

// 用户删掉的备份，挪过以后不能又自动下载回来；挪之前没传完的接着传。
func TestMoveKeepsBackupMemory(t *testing.T) {
	a, b := autoPair(t)
	nowOpen(t, b)
	addMedia(t, a.pj(), "海报.png", "图")
	addMedia(t, a.pj(), "片子.mp4", "视频")
	if got := runAuto(t, a, b); got != "海报.png 片子.mp4" {
		t.Fatalf("先备份好：%s", got)
	}
	old := b.pj().config().ShareDir
	os.Remove(filepath.Join(old, store.BackupDirName, "A", "海报.png"))
	b.pj().rescan()
	clearAll(t, b)
	b.pj().flushBackups()
	half := &dlJob{ID: "半路", Project: b.pj().id, Files: []*dlFile{{Path: "x.mp4", Local: filepath.Join(old, store.BackupDirName, "A", "x.mp4"), Size: 9}}}
	b.dl.mu.Lock()
	b.dl.jobs, b.dl.dirty = append(b.dl.jobs, half), true
	b.dl.mu.Unlock()
	if err := b.dl.save(); err != nil {
		t.Fatal(err)
	}

	b = openAgain(t, b)
	b.settleHome()
	dir := b.pj().config().ShareDir
	if dir == old || len(b.dl.jobs) != 1 || b.dl.jobs[0].Err != "" || !b.dl.jobs[0].inRoot(dir) {
		t.Fatalf("没传完的要改成新的位置：%s %+v", dir, b.dl.jobs)
	}
	if again := openAgain(t, b); again.dl.jobs[0].Err != "" || !again.dl.jobs[0].inRoot(dir) {
		t.Error("新的位置没有存下来")
	}
	b.dl.drop(func(j *dlJob) bool { return j.ID == half.ID })
	b.pj().work(0)
	serve(t, a, b)
	if got := runAuto(t, a, b); got != "片子.mp4" {
		t.Errorf("删掉的又下载回来了：%s", got)
	}
}

func TestHomeCanBePointedAgain(t *testing.T) {
	base := t.TempDir()
	a := upgraded(t, base, "星河")
	a.settleHome()
	home := a.config().LibraryDir
	next := filepath.Join(t.TempDir(), "换个地方")
	if err := a.useHome(base); err == nil {
		t.Error("还在原处时不能改")
	}
	if err := os.Rename(home, next); err != nil {
		t.Fatal(err)
	}
	if err := a.useHome(base); err == nil || !strings.Contains(err.Error(), "不是原来的") {
		t.Errorf("%v", err)
	}
	if err := a.useHome(next); err != nil {
		t.Fatal(err)
	}
	if got := a.config().Projects[0].ShareDir; got != filepath.Join(next, "内部审片", "星河") {
		t.Error(got)
	}
	// 整个资产库、「资产保存」不能拿来当项目的文件夹
	for _, d := range []string{next, filepath.Join(next, library.SavedDir), filepath.Join(next, library.ReviewDir), filepath.Dir(next)} {
		if err := a.checkFolder(d, "别的", false); err == nil {
			t.Errorf("%s 不该能用", d)
		}
	}
	if err := a.checkFolder(filepath.Join(next, library.ReviewDir, "新的"), "别的", false); err != nil {
		t.Error(err)
	}
}

func TestNewUserChoosesHome(t *testing.T) {
	a, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	a.settleHome()
	if a.config().LibraryDir != "" {
		t.Fatal("没有项目时要等用户自己选")
	}
	base := t.TempDir()
	if w := localDo(a, http.MethodPost, "/api/library/home", `{"dir":"`+filepath.ToSlash(base)+`"}`); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if a.config().LibraryDir != filepath.Join(base, "资产库") {
		t.Error(a.config().LibraryDir)
	}
	// 新建项目时，默认停在「内部审片」里
	if b := localDo(a, http.MethodGet, "/api/fs", "").Body.String(); !strings.Contains(b, `"path":"`+filepath.ToSlash(filepath.Join(base, "资产库", "内部审片"))+`"`) || !strings.Contains(b, `"label":"内部审片"`) {
		t.Error(b)
	}
}

// 有资产库以后，审片项目的文件夹只能放在「资产库」里面：更换、新建、加入都一样，网页上也选不出去。
func TestProjectsStayInLibrary(t *testing.T) {
	base, out := t.TempDir(), t.TempDir()
	a := upgraded(t, base, "星河")
	a.settleHome()
	home := a.config().LibraryDir
	review := filepath.Join(home, library.ReviewDir)
	a = openAgain(t, a)
	for _, d := range []string{filepath.Join(out, "外面"), filepath.Join(review, "新位置"), filepath.Join(home, "另放")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(review, "快捷方式") // 看着在里面，其实在外面
	if err := os.Symlink(filepath.Join(out, "外面"), link); err != nil {
		link = ""
	}
	for _, d := range []string{filepath.Join(out, "外面"), base, home + "旁边", link} {
		if d == "" {
			continue
		}
		os.MkdirAll(d, 0o755)
		if _, err := a.pj().changeFolder(d); err == nil || !strings.Contains(err.Error(), "资产库") {
			t.Errorf("不该能换到 %s：%v", d, err)
		}
		if _, _, err := a.addProject(t.Context(), newProject{Code: "另一个 123456", Name: "别的", Dir: d}); err == nil || !strings.Contains(err.Error(), "资产库") {
			t.Errorf("不该能用 %s：%v", d, err)
		}
	}
	for _, d := range []string{home, review, filepath.Join(home, library.SavedDir), library.MetaDir(home)} {
		os.MkdirAll(d, 0o755)
		if _, err := a.pj().changeFolder(d); err == nil {
			t.Errorf("%s 不能给项目用", d)
		}
	}
	for _, d := range []string{filepath.Join(review, "新位置"), filepath.Join(home, "另放")} {
		if _, err := a.pj().changeFolder(d); err != nil || a.pj().config().ShareDir != d {
			t.Errorf("在里面应该能换到 %s：%v", d, err)
		}
	}
	if _, _, err := a.addProject(t.Context(), newProject{Code: "另一个 123456", Name: "别的", Dir: out, NewFolder: true}); err != nil || a.active()[1].config().ShareDir != filepath.Join(review, "别的") {
		t.Errorf("新建的不管给了什么位置，都在「内部审片」里：%v", err)
	}

	type listing struct {
		Path, Parent, Within, System string
		Dirs                         []struct{ Name string }
		Roots                        []struct{ Label, Path string }
	}
	list := func(q string) (l listing) {
		t.Helper()
		w := localDo(a, http.MethodGet, "/api/fs?"+q, "")
		if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body.String())
		}
		return l
	}
	at := func(dir string) listing { return list("for=project&path=" + url.QueryEscape(dir)) }
	for _, d := range []string{"", out, base} { // 指到外面的，从「内部审片」开始
		if l := at(d); l.Path != review || l.System == "" || l.Parent != home || len(l.Roots) != 2 {
			t.Errorf("%q：%+v", d, l)
		}
	}
	l := at(home)
	if l.Parent != "" || l.Within != home || l.System == "" {
		t.Errorf("到「资产库」就是最上面了：%+v", l)
	}
	for _, d := range l.Dirs {
		if d.Name == library.SavedDir {
			t.Error("不该列出「资产保存」")
		}
	}
	if l := at(filepath.Join(review, "新位置")); l.System != "" || l.Parent != review {
		t.Errorf("%+v", l)
	}
	if l := list("path=" + url.QueryEscape(out)); l.Path != out || l.Within != "" { // 别处用的不受限制，比如导出恢复文件
		t.Errorf("%+v", l)
	}

	// 以前就放在别处的照常能用
	outside := filepath.Join(out, "外面")
	if err := a.editConfig(func(c *Config) { c.Projects[0].ShareDir = outside }); err != nil {
		t.Fatal(err)
	}
	a = openAgain(t, a)
	if err := a.project(a.config().Projects[0].ID).tryOpen(); err != nil {
		t.Error("放在别处的项目要照常打开：", err)
	}

	setVar(t, &libraryAdmin, "别人") // 还没开放的同事不受限制
	if err := a.editConfig(func(c *Config) { c.LibraryOpen = nil }); err != nil {
		t.Fatal(err)
	}
	if a.withinRoot(out) != nil || at(out).Path != out {
		t.Error("还没开放时和以前一样")
	}
}

// 新项目的文件夹由程序建：同名的加编号；有这个项目以前的文件夹时先问，不沿用就另外建一个；「资产库」不见了不能重新建一个空的。
func TestProjectFolderIsMadeForYou(t *testing.T) {
	base := t.TempDir()
	a := upgraded(t, base, "星河")
	a.settleHome()
	home := a.config().LibraryDir
	at := func(n string) string { return filepath.Join(home, library.ReviewDir, n) }
	os.MkdirAll(at("雾里"), 0o755) // 用户自己放的，和项目没有关系
	add := func(q newProject) (string, error) {
		t.Helper()
		q.NewFolder, q.Join = true, true
		pj, _, err := a.addProject(t.Context(), q)
		if err != nil {
			return "", err
		}
		a.dl.bg.Wait()
		return pj.config().ShareDir, nil
	}
	if dir, err := add(newProject{Code: "同名的 123456", Name: "星河"}); err != nil || dir != at("星河 (2)") {
		t.Errorf("和别的项目同名：%s %v", dir, err)
	}
	if dir, err := add(newProject{Code: "雾里的 123456", Name: "雾里"}); err != nil || dir != at("雾里 (2)") {
		t.Errorf("已经有同名的文件夹：%s %v", dir, err)
	}
	if entries, _ := os.ReadDir(at("雾里")); len(entries) != 0 {
		t.Error("动了用户自己的文件夹")
	}

	again := newProject{Code: "雾里的 123456", Name: "雾里"}
	if err := a.removeProject(a.active()[2].id); err != nil {
		t.Fatal(err)
	}
	var previous *previousFolder
	if _, err := add(again); !errors.As(err, &previous) || previous.dir != realPath(at("雾里 (2)")) {
		t.Fatalf("以前的文件夹要先问：%v", err)
	}
	again.Fresh = true
	if dir, err := add(again); err != nil || dir != at("雾里 (3)") {
		t.Errorf("不沿用就另外建：%s %v", dir, err)
	}
	if err := a.removeProject(a.active()[2].id); err != nil {
		t.Fatal(err)
	}
	reuse, _, err := a.addProject(t.Context(), newProject{Code: "雾里的 123456", Name: "雾里", Dir: previous.dir, Join: true})
	if err != nil || realPath(reuse.config().ShareDir) != previous.dir {
		t.Errorf("沿用：%v", err)
	}
	a.dl.bg.Wait()

	for _, pj := range a.active() {
		a.detach(pj.id)
	}
	if err := os.Rename(home, home+"x"); err != nil {
		t.Fatal(err)
	}
	if _, err := add(newProject{Code: "再来一个 123456", Name: "新的"}); err == nil || !strings.Contains(err.Error(), "找不到「资产库」") {
		t.Error(err)
	}
	if isDir(home) {
		t.Error("不能重新建一个空的「资产库」")
	}
}
