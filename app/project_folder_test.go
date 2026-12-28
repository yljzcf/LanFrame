package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"lanreview/internal/store"
)

// copyMedia 像在访达里拷贝一样，把一个文件夹里的文件拷到另一个文件夹，修改时间不变。
func copyMedia(t *testing.T, from, to string) {
	t.Helper()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(from)
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			os.Chtimes(filepath.Join(to, e.Name()), info.ModTime(), info.ModTime())
		}
	}
}

// 更换共享文件夹：没同步出去的批注、名称、备份归属都跟过去，同事照样收得到。旧文件夹不动，换回去也是好的。
func TestChangeFolderCarriesNotes(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	pj := a.pj()
	old := pj.config().ShareDir
	addMedia(t, pj, "EP03.mp4", "片子")
	entry := pj.listing()[0]
	if _, err := pj.renameVideo(entry.Group, "LAX43_EP03", false); err != nil {
		t.Fatal(err)
	}
	shot, err := pj.getStore().PutImage(testPNG, "png")
	if err != nil {
		t.Fatal(err)
	}
	noteOn(t, a, entry.FP, entry.Name, a.me().ID, "还没同步出去")
	withShot := annotate(t, a, "带截图", shot)
	backups := `{"0000000000000000000000000000000b":{"origin":"` + b.me().ID + `","originName":"B","entry":{"name":"同事的.mp4"}}}`
	if err := os.WriteFile(filepath.Join(old, store.SyncDirName, "backups.json"), []byte(backups), 0o644); err != nil {
		t.Fatal(err)
	}

	dir, was := t.TempDir(), pj.getStore()
	copyMedia(t, filepath.Join(old, store.OutDirName), filepath.Join(dir, store.OutDirName))
	note, err := pj.changeFolder(dir)
	if err != nil || note != "" {
		t.Fatalf("换不了：%q %v", note, err)
	}
	check := func(when string) {
		t.Helper()
		a.dl.bg.Wait() // 换好以后在后台扫描
		list := pj.listing()
		if len(list) != 1 || list[0].Title != "LAX43_EP03" || list[0].Missing || pj.getStore().AnnCounts()[entry.FP] != 1 {
			t.Fatalf("%s：名称和批注应该都在：%+v", when, list)
		}
		if !pj.getStore().Has(withShot) || len(pj.getStore().MissingImages()) != 0 || !pj.getBackups().Has("0000000000000000000000000000000b") {
			t.Fatalf("%s：截图、备份归属应该都在", when)
		}
	}
	check("换过去以后")
	if _, err := was.PutImage(testPNG, "png"); !errors.Is(err, store.ErrFrozen) {
		t.Errorf("旧的批注库应该停下来，免得刚好在这时写的落在旧文件夹里：%v", err)
	}
	if info := pj.getStore().Info(); info == nil || info.Name != "测试项目" || info.Clock != 1 {
		t.Errorf("项目信息应该是原来的：%+v", info)
	}
	syncFrom(b, a)
	if st := b.pj().getStore(); st.AnnCounts()[entry.FP] != 1 || !st.Has(withShot) || len(st.MissingImages()) != 0 {
		t.Error("同事应该收到没同步出去的批注和截图")
	}
	if !fileExists(filepath.Join(old, store.SyncDirName, "records", withShot+".json")) {
		t.Error("旧文件夹应该不动")
	}
	if _, err := pj.changeFolder(old); err != nil {
		t.Fatal(err)
	}
	check("换回来以后")
}

// 原来的文件夹已经打不开（硬盘坏了、没接上）时也能换，说明批注没有带过来。
func TestChangeFolderWithoutOld(t *testing.T) {
	a := newTestApp(t, "A")
	writeNote(t, a.pj(), "在旧硬盘上")
	if err := os.Rename(a.pj().config().ShareDir, a.pj().config().ShareDir+"-拔掉了"); err != nil {
		t.Fatal(err)
	}
	a = restart(t, a)
	if a.pj().getStore() != nil {
		t.Fatal("前提不成立，应该打不开")
	}
	note, err := a.pj().changeFolder(t.TempDir())
	if err != nil || !strings.Contains(note, "没有带过来") {
		t.Fatalf("应该能换，并且说明：%q %v", note, err)
	}

	// 自己把整个文件夹挪了地方再来选：批注就在里面，不用说没带过来
	id := writeNote(t, a.pj(), "跟着文件夹走")
	moved := filepath.Join(t.TempDir(), "新的位置")
	if err := os.Rename(a.pj().config().ShareDir, moved); err != nil {
		t.Fatal(err)
	}
	a = restart(t, a)
	if note, err = a.pj().changeFolder(moved); err != nil || note != "" || !a.pj().getStore().Has(id) {
		t.Fatalf("挪了地方再选：%q %v", note, err)
	}
}

// 带不过去时不换，新文件夹里不留下半截，原来的照常用。
func TestChangeFolderCarryFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件夹权限模拟写不进去")
	}
	a := newTestApp(t, "A")
	pj := a.pj()
	id := writeNote(t, pj, "留着")
	old, dir := pj.config().ShareDir, t.TempDir()
	notes := filepath.Join(dir, store.SyncDirName)
	if err := os.MkdirAll(filepath.Join(notes, "records"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(notes, 0o555)
	_, err := pj.changeFolder(dir)
	os.Chmod(notes, 0o755)
	if err == nil || strings.Contains(err.Error(), "denied") {
		t.Fatalf("应该用中文说明没换成：%v", err)
	}
	if pj.config().ShareDir != old || !pj.getStore().Has(id) || fileExists(filepath.Join(notes, "records", id+".json")) {
		t.Error("原来的应该照常用，新文件夹里不留下半截")
	}
	writeNote(t, pj, "没换成，接着写")

	// 在原来的文件夹里面新建一个，换过去：更新以后才认出原来用的是桌面时，提示就是这么说的
	sub := filepath.Join(old, "LAX43")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := pj.changeFolder(sub); err != nil || !pj.getStore().Has(id) {
		t.Errorf("换到原来的文件夹里面：%v", err)
	}
	a.dl.bg.Wait()
}

// 桌面是个指到别处的快捷链接时也认得出来，不能把整个桌面挪走。
func TestLinkedDesktopRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("个人文件夹要靠 HOME 换掉")
	}
	a := newTestApp(t, "A")
	home, disk := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	private := filepath.Join(disk, "私人文件.txt")
	if err := os.WriteFile(private, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	desktop := filepath.Join(home, "Desktop")
	if err := os.Symlink(disk, desktop); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{desktop, disk} {
		if _, err := a.pj().changeFolder(dir); err == nil || !strings.Contains(err.Error(), "桌面") {
			t.Errorf("%s 是桌面，不应该能用：%v", dir, err)
		}
		if _, _, err := a.addProject(context.Background(), newProject{Code: "另一个项目 2", Name: "二", Dir: dir}); err == nil {
			t.Errorf("%s 是桌面，添加项目时也不能用", dir)
		}
		var fs struct {
			System  string
			Movable int
			Roots   []struct{ Label, Path string }
		}
		w := localDo(a, "GET", "/api/fs?path="+dir, "")
		if json.Unmarshal(w.Body.Bytes(), &fs); fs.System == "" || fs.Movable != 0 || len(fs.Roots) < 2 || fs.Roots[1].Path != desktop {
			t.Errorf("选文件夹时就应该说明：%s", w.Body.String())
		}
	}
	if !fileExists(private) {
		t.Error("桌面上的东西被挪走了")
	}
	if _, _, err := a.addProject(context.Background(), newProject{Code: "另一个项目 2", Name: "二", Dir: desktop, NewFolder: true}); err != nil {
		t.Errorf("在桌面上新建一个项目文件夹应该可以：%v", err)
	}
}

// project.json 坏了：重新打开就能用，名称还是原来的，别的项目不能趁机占用。
func TestProjectInfoDamaged(t *testing.T) {
	a := newTestApp(t, "A")
	id := writeNote(t, a.pj(), "留着")
	dir := a.pj().config().ShareDir
	path := filepath.Join(dir, store.SyncDirName, "project.json")
	os.Remove(path + ".bak")
	if err := os.WriteFile(path, make([]byte, 200), 0o644); err != nil {
		t.Fatal(err)
	}
	other := newTestApp(t, "B")
	if err := other.removeProject(other.pj().id); err != nil {
		t.Fatal(err)
	}
	loose := filepath.Join(dir, "根目录的文件.txt")
	if err := os.WriteFile(loose, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := other.addProject(context.Background(), newProject{Code: "别的项目 33", Name: "x", Dir: dir}); err == nil || !fileExists(loose) {
		t.Errorf("里面是另一个项目的批注，不能用，也不能动里面的东西：%v", err)
	}
	if _, _, err := other.addProject(context.Background(), newProject{Code: "别的项目 33", Name: "x", Dir: filepath.Join(dir, store.OutDirName)}); err == nil {
		t.Error("别的项目的文件夹里面也不能用")
	}

	a = restart(t, a)
	st := a.pj().getStore()
	if st == nil {
		t.Fatalf("应该能打开：%s", a.pj().shareError())
	}
	if info := st.Info(); info == nil || info.Name != "测试项目" || !st.Has(id) || st.Notice() == "" {
		t.Errorf("名称照配置里的重新写，批注还在，并且告诉用户：%+v %q", info, st.Notice())
	}
	if a = restart(t, a); a.pj().getStore().Notice() != "" {
		t.Error("已经修好了，不该再提示")
	}
}

// Mac 上的 OneDrive 是个指到“资源库”里的链接，从哪头选都不行；里面新建的项目文件夹可以。
func TestLinkedOneDriveRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("个人文件夹要靠 HOME 换掉")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	cloud := filepath.Join(home, "Library", "CloudStorage", "OneDrive-个人")
	if err := os.MkdirAll(filepath.Join(cloud, "桌面", "春节短片"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "OneDrive")
	if err := os.Symlink(cloud, link); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		link: "“OneDrive”", filepath.Join(link, "桌面"): "“桌面”", filepath.Join(link, "桌面", "春节短片"): "",
	} {
		if got := systemFolder(dir); got != want {
			t.Errorf("%s：%q，应该是 %q", dir, got, want)
		}
	}
}
