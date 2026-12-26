package store

import (
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// 换了一个新的共享文件夹并确认过（move）时，原有的东西也挪进"分享"，同名的另起名字；没确认时不挪。
func TestPrepareShareNewFolder(t *testing.T) {
	share := t.TempDir()
	touch(t, filepath.Join(share, "a.mp4"), "新的")
	touch(t, filepath.Join(share, OutDirName, "a.mp4"), "已有的")
	if n := MovableCount(share); n != 1 {
		t.Fatalf("应该有 1 项要挪：%d", n)
	}
	if res, _ := PrepareShare(share, false); res.Moved != 0 || !exists(filepath.Join(share, "a.mp4")) {
		t.Fatalf("没确认时不挪：%+v", res)
	}
	res, err := PrepareShare(share, true)
	if err != nil || res.Moved != 1 {
		t.Fatalf("确认后应该挪 1 项：%+v %v", res, err)
	}
	if data, _ := os.ReadFile(filepath.Join(share, OutDirName, "a (1).mp4")); string(data) != "新的" {
		t.Errorf("同名的应该存成 a (1).mp4：%q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(share, OutDirName, "a.mp4")); string(data) != "已有的" {
		t.Errorf("已有的不应该被覆盖：%q", data)
	}
}
