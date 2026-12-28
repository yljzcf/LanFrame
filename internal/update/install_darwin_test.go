package update

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeApp 在 dir 里做一个 .app，里面的"程序"是一个内容为 content 的可执行文件。
func fakeApp(t *testing.T, dir, name, content string) string {
	t.Helper()
	return fakeAppVer(t, dir, name, content, "local.test", "0.1.0")
}

func fakeAppVer(t *testing.T, dir, name, content, id, ver string) string {
	t.Helper()
	exe := filepath.Join(dir, name, "Contents", "MacOS", "lan-video-review")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id +
		`</string><key>CFBundleShortVersionString</key><string>` + ver + `</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(dir, name, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return exe
}

// 测试不能碰真正的“应用程序”：里面可能装着正在用的程序。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lanframe-apps-")
	if err != nil {
		panic(err)
	}
	appDirs = func() []string { return []string{filepath.Join(dir, "none", "x")} }
	os.WriteFile(filepath.Join(dir, "none"), nil, 0o644) // 是个文件，下面建不了文件夹
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// useApps 换掉“应用程序”的位置。
func useApps(t *testing.T, dirs ...string) {
	t.Helper()
	old := appDirs
	t.Cleanup(func() { appDirs = old })
	appDirs = func() []string { return dirs }
}

// fakePkg 打一个 Mac 版的安装包，里面的"程序"内容是 content。
func fakePkg(t *testing.T, content string) string {
	t.Helper()
	src, zip := t.TempDir(), filepath.Join(t.TempDir(), "new.zip")
	fakeApp(t, src, "局域网审片.app", content)
	if out, err := exec.Command("ditto", "-c", "-k", "--keepParent", filepath.Join(src, "局域网审片.app"), zip).CombinedOutput(); err != nil {
		t.Fatalf("打包失败：%v %s", err, out)
	}
	return zip
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestInstallDarwin(t *testing.T) {
	apps := filepath.Join(t.TempDir(), "Applications [新]") // 文件夹名里有方括号也要清得掉
	// 用户把程序改过名，更新后应该保留这个名字
	exe := fakeApp(t, apps, "我的审片.app", "旧版本")
	pkg := fakePkg(t, "新版本")

	now, undo, err := install(exe, pkg)
	if err != nil {
		t.Fatal(err)
	}
	if got := content(t, exe); got != "新版本" || now != exe {
		t.Fatalf("程序内容是 %q，在 %s，应该在原来的位置换成新版本", got, now)
	}
	if st, _ := os.Stat(exe); st.Mode()&0o111 == 0 {
		t.Fatal("新程序应该能执行")
	}
	// 新版本跑起来之前，旧的还留着，能换回去
	if old, _ := filepath.Glob(strings.ReplaceAll(apps, "[", `\[`) + "/.lan-video-review-update-*/old.app/Contents/MacOS/lan-video-review"); len(old) != 1 || content(t, old[0]) != "旧版本" {
		t.Fatalf("旧版本应该还留着：%v", old)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if got := content(t, exe); got != "旧版本" {
		t.Fatalf("程序内容是 %q，应该换回旧版本了", got)
	}
	if n := names(t, apps); len(n) != 1 {
		t.Fatalf("换回旧版本以后不应该留下别的：%v", n)
	}

	// 新版本跑起来以后清掉旧的
	if _, _, err := install(exe, pkg); err != nil {
		t.Fatal(err)
	}
	cleanup(exe)
	if n := names(t, apps); len(n) != 1 || content(t, exe) != "新版本" {
		t.Fatalf("清理以后应该只剩新版本：%v", n)
	}

	// 坏的更新包：原来的程序保持不动
	bad := filepath.Join(t.TempDir(), "bad.zip")
	os.WriteFile(bad, []byte("不是 zip"), 0o644)
	if _, _, err := install(exe, bad); err == nil || strings.Contains(err.Error(), "ditto") {
		t.Fatalf("坏的更新包应该安装失败，原因不要带英文：%v", err)
	}
	if n := names(t, apps); len(n) != 1 || content(t, exe) != "新版本" {
		t.Fatalf("安装失败时应该什么都没变：%v", n)
	}
}

// 换上的新版本打不开、一启动就退出，都要换回旧版本；好好跑着的不管它。
func TestReplaceDarwin(t *testing.T) {
	for name, script := range map[string]string{
		"一启动就退出": "#!/bin/sh\nexit 3\n", "正常退出也算": "#!/bin/sh\nexit 0\n", "被系统杀掉": "#!/bin/sh\nkill -9 $$\n", "系统打不开": "不是程序",
	} {
		apps := t.TempDir()
		exe := fakeApp(t, apps, "局域网审片.app", "旧版本")
		if err := replace(exe, fakePkg(t, script), nil, 10*time.Second); !errors.Is(err, ErrBroken) {
			t.Errorf("%s：应该说明新版本打不开：%v", name, err)
		}
		if n := names(t, apps); len(n) != 1 || content(t, exe) != "旧版本" {
			t.Errorf("%s：应该换回旧版本：%v", name, n)
		}
	}

	apps := t.TempDir()
	exe := fakeApp(t, apps, "局域网审片.app", "旧版本")
	out := filepath.Join(t.TempDir(), "args")
	script := "#!/bin/sh\necho \"$@\" > '" + out + "'\nexec sleep 1\n"
	if err := replace(exe, fakePkg(t, script), []string{"-restart", "-port", "1"}, 500*time.Millisecond); err != nil {
		t.Fatalf("新版本好好跑着，不应该算失败：%v", err)
	}
	if got := content(t, exe); got != script {
		t.Fatalf("应该留着新版本：%q", got)
	}
	if got := strings.TrimSpace(content(t, out)); got != "-restart -port 1" {
		t.Fatalf("新版本收到的参数是 %q", got)
	}

	// 旧版本也没了，换不回去：要说清楚
	exe = fakeApp(t, t.TempDir(), "局域网审片.app", "旧版本")
	lose := "#!/bin/sh\nrm -rf \"$(dirname \"$0\")\"/../../../.lan-video-review-update-*\nexit 1\n"
	if err := replace(exe, fakePkg(t, lose), nil, 10*time.Second); !errors.Is(err, ErrStuck) {
		t.Fatalf("旧版本没能换回来，应该另外说明：%v", err)
	}
}

// 旧程序刚启动就点了更新：它自己启动后的那次清理，不能把刚换下来、还可能要换回去的旧版本清掉。
func TestCleanupWaitsForNewVersion(t *testing.T) {
	apps := t.TempDir()
	exe := fakeApp(t, apps, "局域网审片.app", "旧版本")
	old := current
	t.Cleanup(func() { current = old })
	current = func() (string, error) { return exe, nil }

	if err := Replace(fakePkg(t, "#!/bin/sh\nexec sleep 1\n"), nil, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	Cleanup()
	if n := names(t, apps); len(n) != 2 {
		t.Fatalf("旧版本应该还留着：%v", n)
	}
	replacing.Unlock() // 旧程序退出，新程序启动
	Cleanup()
	if n := names(t, apps); len(n) != 1 {
		t.Fatalf("新版本跑起来以后应该清掉旧的：%v", n)
	}
	if err := Replace(fakePkg(t, "#!/bin/sh\nexit 1\n"), nil, 10*time.Second); !errors.Is(err, ErrBroken) {
		t.Fatal(err)
	}
	if !replacing.TryLock() {
		t.Fatal("没换成，要放开锁，不然再也更新不了")
	}
	replacing.Unlock()
}

func TestCanInstallDarwin(t *testing.T) {
	if err := canInstall("/usr/local/bin/lan-video-review"); err == nil {
		t.Error("不在 .app 里的程序不能自动更新")
	}
	if err := canInstall("/private/var/folders/x/AppTranslocation/ABC/d/局域网审片.app/Contents/MacOS/lan-video-review"); err == nil {
		t.Error("被系统挪到随机位置运行的程序不能自动更新")
	}
	exe := fakeApp(t, t.TempDir(), "局域网审片.app", "")
	if err := canInstall(exe); err != nil {
		t.Errorf("可以写的文件夹里应该能更新：%v", err)
	}
}

// 换不了原来的位置时，新版本装进“应用程序”；写不了系统的，就用个人文件夹下的。原来那份不动，新的打不开时收走。
func TestInstallElsewhere(t *testing.T) {
	root := t.TempDir()
	moved := fakeApp(t, filepath.Join(root, "AppTranslocation", "A", "d"), "局域网审片 2.app", "旧版本")
	locked, apps := filepath.Join(root, "系统的"), filepath.Join(root, "个人的", "Applications")
	os.Mkdir(locked, 0o555)
	useApps(t, locked, apps)
	if err := canInstall(moved); err != nil {
		t.Fatalf("能装进“应用程序”，就能更新：%v", err)
	}
	now, undo, err := install(moved, fakePkg(t, "新版本"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(apps, bundleName, "Contents", "MacOS", "lan-video-review"); now != want || content(t, now) != "新版本" {
		t.Fatalf("应该装在 %s，实际是 %s", want, now)
	}
	if n := names(t, apps); len(n) != 1 || content(t, moved) != "旧版本" {
		t.Fatalf("不应该留下临时文件，原来那份也不该动：%v", n)
	}
	if err := undo(); err != nil || len(names(t, apps)) != 0 || content(t, moved) != "旧版本" {
		t.Fatalf("换回去以后，装进去的应该收走：%v %v", err, names(t, apps))
	}

	// 装在没有权限的“应用程序”里的，也换到个人文件夹下
	fixed := fakeApp(t, filepath.Join(root, "只读"), "局域网审片.app", "旧版本")
	os.Chmod(filepath.Join(root, "只读"), 0o555)
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "只读"), 0o755) })
	if to, err := place(filepath.Join(root, "只读", "局域网审片.app")); err != nil || to != filepath.Join(apps, bundleName) {
		t.Fatalf("%s：%s %v", fixed, to, err)
	}
	// 同名的别的程序不能盖掉；没有地方可以装时，说的是原来的位置为什么不行
	fakeAppVer(t, apps, bundleName, "别的程序", "com.other", "1.0.0")
	if err := canInstall(moved); err == nil || !strings.Contains(err.Error(), "拖进“应用程序”") {
		t.Fatalf("应该说明怎么办：%v", err)
	}
}

// 打开的时候还不在“应用程序”里：装进去，从那里打开。
func TestSettle(t *testing.T) {
	for _, c := range []struct {
		name, have, id string // “应用程序”里已经有的
		fail           bool   // 系统打不开装好的那份
		want           string // 之后“应用程序”里的内容，空的是没有
		opened, err    bool
	}{
		{name: "还没装过", want: "0.8.4", opened: true},
		{name: "换掉旧的", have: "0.8.3", id: "local.test", want: "0.8.4", opened: true},
		{name: "已经有一样的", have: "0.8.4", id: "local.test", want: "原来的", opened: true},
		{name: "已经有更新的", have: "0.9.0", id: "local.test", want: "原来的", opened: true},
		{name: "同名的别的程序", have: "0.1.0", id: "com.other", want: "原来的", err: true},
		{name: "别的程序版本更高", have: "9.0.0", id: "com.other", want: "原来的", err: true},
		{name: "打不开，收走", fail: true, err: true},
		{name: "打不开，换回旧的", have: "0.8.3", id: "local.test", fail: true, want: "原来的", err: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			apps := filepath.Join(root, "Applications")
			os.Mkdir(apps, 0o755)
			useApps(t, apps)
			self := fakeAppVer(t, filepath.Join(root, "Downloads"), "局域网审片 2.app", "0.8.4", "local.test", "0.8.4")
			if out, err := exec.Command("xattr", "-w", "-r", "com.apple.quarantine", "0081;00000000;Safari;", filepath.Join(root, "Downloads", "局域网审片 2.app")).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			if c.have != "" {
				fakeAppVer(t, apps, bundleName, "原来的", c.id, c.have)
			}
			oldCurrent, oldOpen := current, openApp
			t.Cleanup(func() { current, openApp = oldCurrent, oldOpen })
			current = func() (string, error) { return self, nil }
			opened := ""
			openApp = func(app string, args []string) error {
				if c.fail {
					return errors.New("打不开")
				}
				opened = app + " " + strings.Join(args, " ")
				return nil
			}
			if err := Settle("0.8.4", []string{"-port", "1"}); (err != nil) != c.err {
				t.Fatalf("返回 %v", err)
			}
			to := filepath.Join(apps, bundleName)
			if want := map[bool]string{true: to + " -port 1"}[c.opened]; opened != want {
				t.Errorf("打开的是 %q，应该是 %q", opened, want)
			}
			got, _ := os.ReadFile(filepath.Join(to, "Contents", "MacOS", "lan-video-review"))
			if string(got) != c.want {
				t.Errorf("“应用程序”里是 %q，应该是 %q", got, c.want)
			}
			if out, _ := exec.Command("xattr", "-r", to).Output(); strings.Contains(string(out), "quarantine") {
				t.Errorf("不应该带着隔离标记：%s", out)
			}
			if content(t, self) != "0.8.4" {
				t.Error("原来那份不该动")
			}
			cleanup(filepath.Join(to, "Contents", "MacOS", "lan-video-review")) // 新的跑起来以后
			if n := names(t, apps); len(n) > 1 {
				t.Errorf("留下了别的：%v", n)
			}
		})
	}
}
