package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Windows 上换程序文件的步骤，在哪个系统上测都一样。
func TestSwapExe(t *testing.T) {
	dir := t.TempDir()
	exe, pkg := filepath.Join(dir, "审片.exe"), filepath.Join(t.TempDir(), "新.exe")
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// state 是文件夹里现在有什么：文件名=内容
	state := func() string {
		entries, _ := os.ReadDir(dir)
		var out []string
		for _, e := range entries {
			data, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			out = append(out, e.Name()+"="+string(data))
		}
		return strings.Join(out, " ")
	}
	check := func(what, want string) {
		t.Helper()
		if got := state(); got != want {
			t.Fatalf("%s：文件夹里是 %q，应该是 %q", what, got, want)
		}
	}
	write(exe, "旧")
	write(exe+oldExt, "更旧")
	write(pkg, "新")

	undo, err := swapExe(exe, pkg)
	if err != nil {
		t.Fatal(err)
	}
	check("换上以后旧的要留着", "审片.exe=新 审片.exe.old=旧")
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	check("换回旧的", "审片.exe=旧")

	// 新版本刚换上就被杀毒软件删了，也要能换回来
	if undo, err = swapExe(exe, pkg); err != nil {
		t.Fatal(err)
	}
	os.Remove(exe)
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	check("新的被删了，换回旧的", "审片.exe=旧")

	// 旧的没了，换不回去：至少别把新的也弄没
	if undo, err = swapExe(exe, pkg); err != nil {
		t.Fatal(err)
	}
	os.Remove(exe + oldExt)
	if err := undo(); err == nil {
		t.Fatal("旧的不见了，应该报错")
	}
	check("旧的没了", "审片.exe=新")

	// 新版本跑起来以后清掉旧的
	if _, err = swapExe(exe, pkg); err != nil {
		t.Fatal(err)
	}
	cleanExe(exe)
	check("清理以后", "审片.exe=新")

	// 安装包不见了：什么都不动
	if _, err := swapExe(exe, pkg+"x"); err == nil {
		t.Fatal("没有安装包应该失败")
	}
	check("没换成", "审片.exe=新")
}
