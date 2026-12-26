package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 坏了用上一份，两份都坏了才从空的开始，读不出来时不当成空的。
func TestSafeFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	var got map[string]int
	load := func() error { got = nil; return LoadJSON(p, &got) }

	if err := load(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("从来没有过，应该是不存在：%v", err)
	}
	for n := 1; n <= 2; n++ {
		if err := SaveJSON(p, map[string]int{"n": n}); err != nil {
			t.Fatal(err)
		}
	}
	if err := load(); err != nil || got["n"] != 2 {
		t.Fatalf("应该读到最新的：%v %v", got, err)
	}

	os.WriteFile(p, make([]byte, 20), 0o644) // 断电后常见的样子：全是 0
	if err := load(); err != nil || got["n"] != 1 {
		t.Fatalf("坏了应该用上一份：%v %v", got, err)
	}
	if err := load(); err != nil || got["n"] != 1 {
		t.Fatalf("恢复以后再读应该正常：%v %v", got, err)
	}
	if kept, _ := filepath.Glob(p + ".坏了-*"); len(kept) != 1 {
		t.Fatalf("坏掉的应该留着：%v", kept)
	}

	os.WriteFile(p, []byte("{"), 0o644)
	os.WriteFile(p+bakExt, []byte("{"), 0o644)
	if err := load(); !errors.Is(err, ErrDamaged) {
		t.Fatalf("两份都坏了：%v", err)
	}

	// 改名改到一半断电：正式的那份没有了，上一份还在
	os.WriteFile(p+bakExt, []byte(`{"n":7}`), 0o644)
	os.Remove(p)
	if err := load(); err != nil || got["n"] != 7 {
		t.Fatalf("应该用上一份补上：%v %v", got, err)
	}

	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(p, 0)
		defer os.Chmod(p, 0o644)
		if err := load(); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("读不出来应该原样返回错误：%v", err)
		}
	}
	if tmp, _ := filepath.Glob(p + "*.tmp"); len(tmp) != 0 {
		t.Fatalf("不该留下临时文件：%v", tmp)
	}
}

// 用的是上一份时要说出来，好告诉用户；断电前写好、只差换上的那份比上一份新，用它就什么都没丢。
func TestLoadKept(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	var got string
	load := func() (bool, error) {
		return LoadKept(p, func(data []byte) error {
			got = ""
			return json.Unmarshal(data, &got)
		})
	}
	for _, v := range []string{"旧", "新"} {
		if err := SaveJSON(p, v); err != nil {
			t.Fatal(err)
		}
	}
	if restored, err := load(); restored || err != nil || got != "新" {
		t.Fatalf("好好的：%v %v %q", restored, err, got)
	}
	os.WriteFile(p, []byte{0, 0, 0}, 0o644)
	if restored, err := load(); !restored || err != nil || got != "旧" {
		t.Fatalf("坏了用上一份，要说出来：%v %v %q", restored, err, got)
	}

	// 换到一半断电：正式的已经挪成 .bak，写好的还叫 .new
	os.Rename(p, p+bakExt)
	os.WriteFile(p+newExt, []byte(`"更新"`), 0o644)
	if restored, err := load(); restored || err != nil || got != "更新" {
		t.Fatalf("应该用写好的那份：%v %v %q", restored, err, got)
	}
	if data, _ := os.ReadFile(p); string(data) != `"更新"` {
		t.Fatalf("应该放回正式的位置：%q", data)
	}
}

// 没写成时原来的那份还在原处，也不留下写了一半的。
func TestSaveSafeKeepsOldOnFailure(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	if err := SaveJSON(p, 1); err != nil {
		t.Fatal(err)
	}
	// 同名的文件夹占着 .bak，挪不过去
	if err := os.MkdirAll(filepath.Join(p+bakExt, "占着"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveJSON(p, 2); err == nil {
		t.Fatal("应该报错")
	}
	if data, _ := os.ReadFile(p); string(data) != "1" {
		t.Fatalf("原来的应该还在：%q", data)
	}
	if _, err := os.Stat(p + newExt); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("没换上的不该留着，不然下次打开会当成新的")
	}
}
