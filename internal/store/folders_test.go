package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 桌面、文稿、个人文件夹、OneDrive 都认得出来：中文的、公司账号的、挪过地方的。里面新建的项目文件夹能用。
func TestSystemFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("个人文件夹要靠 HOME 换掉")
	}
	home := t.TempDir()
	elsewhere, err := filepath.EvalSymlinks(t.TempDir()) // Mac 的临时文件夹本身就在一个链接下面
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	moved := filepath.Join(elsewhere, "OneDrive - 某某公司")
	t.Setenv("OneDriveCommercial", moved)
	// 桌面挪到了别的盘，再链接回来
	disk := filepath.Join(elsewhere, "外置盘", "我的桌面")
	if err := os.MkdirAll(disk, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(disk, filepath.Join(home, "Desktop")); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		home:                         "个人文件夹",
		home + "/Desktop":            "“桌面”",
		home + "/desktop/":           "“桌面”",
		disk:                         "“桌面”",
		home + "/Documents":          "“文稿”",
		home + "/Downloads":          "“下载”",
		home + "/Movies":             "“影片”",
		home + "/OneDrive":           "“OneDrive”",
		home + "/OneDrive - 某某公司":    "“OneDrive”",
		home + "/OneDrive/Desktop":   "“桌面”",
		home + "/OneDrive/桌面":        "“桌面”",
		home + "/OneDrive - 某某公司/桌面": "“桌面”",
		home + "/OneDrive - 某某公司/文档": "“文稿”",
		moved:                        "“OneDrive”",
		moved + "/桌面":                "“桌面”",
		"/":                          "整个磁盘",
		home + "/Desktop/春节短片":       "",
		home + "/OneDrive/桌面/春节短片":   "",
		home + "/OneDrive/春节短片":      "",
		home + "/审片":                 "",
		home + "/审片/桌面":              "",
		elsewhere:                    "",
		filepath.Join(elsewhere, "OneDrive 以外的", "桌面"): "",
	} {
		if got := SystemFolder(dir); got != want {
			t.Errorf("%s：%q，应该是 %q", dir, got, want)
		}
	}
	if runtime.GOOS == "darwin" && SystemFolder("/Volumes/移动硬盘") != "整个磁盘" {
		t.Error("整块移动硬盘也算")
	}
	if got := DesktopDir(); got != filepath.Join(home, "Desktop") {
		t.Errorf("桌面的位置：%s", got)
	}
}
