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
	exe := filepath.Join(dir, name, "Contents", "MacOS", "lan-video-review")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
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

	undo, err := install(exe, pkg)
	if err != nil {
		t.Fatal(err)
	}
	if got := content(t, exe); got != "新版本" {
		t.Fatalf("程序内容是 %q，应该已经换成新版本", got)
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
	if _, err := install(exe, pkg); err != nil {
		t.Fatal(err)
	}
	cleanup(exe)
	if n := names(t, apps); len(n) != 1 || content(t, exe) != "新版本" {
		t.Fatalf("清理以后应该只剩新版本：%v", n)
	}

	// 坏的更新包：原来的程序保持不动
	bad := filepath.Join(t.TempDir(), "bad.zip")
	os.WriteFile(bad, []byte("不是 zip"), 0o644)
	if _, err := install(exe, bad); err == nil || strings.Contains(err.Error(), "ditto") {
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
