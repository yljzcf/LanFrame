package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// onSync 在每次落盘时调用 f，测试完换回去。
func onSync(t *testing.T, f func(name string)) {
	old := fsync
	t.Cleanup(func() { fsync = old })
	fsync = func(file *os.File) error {
		f(file.Name())
		return old(file)
	}
}

// testCache 打开一个缓存，放进 0.3.1 的清单，两个系统的安装包内容是 pkgs。
func testCache(t *testing.T, dir string, pkgs map[string]string) *Cache {
	t.Helper()
	files := map[string]File{}
	for goos, data := range pkgs {
		files[goos] = fileOf(goos+".zip", []byte(data))
	}
	raw := signed1(t, testKey(t), "0.3.1", files)
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	c := OpenCache(dir, "0.3.0")
	if err := c.Put(raw, m); err != nil {
		t.Fatal(err)
	}
	return c
}

// 清单和安装包都要先落盘再改成正式的名字，不然刚下好就断电，会留下大小对、内容却是空的文件。
func TestFlushBeforeRename(t *testing.T) {
	dir := t.TempDir()
	var flushed []string
	onSync(t, func(name string) {
		final := name[:len(name)-len(filepath.Ext(name))]
		if _, err := os.Stat(final); err == nil {
			t.Errorf("%s 还没落盘就已经改成正式的名字了", filepath.Base(final))
		}
		flushed = append(flushed, filepath.Base(final))
	})
	c := testCache(t, dir, map[string]string{"windows": "安装包"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("安装包")) }))
	defer srv.Close()
	if err := c.Download(context.Background(), srv.Client(), srv.URL, "windows"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(flushed, []string{"update.json", "windows.zip"}) {
		t.Fatalf("清单和安装包都应该落盘，实际是 %v", flushed)
	}
	if n, _ := filepath.Glob(filepath.Join(dir, "*", "*")); len(n) != 2 {
		t.Fatalf("不应该留下临时文件：%v", n)
	}
}

// 内容下载对了，文件却在存下来的时候没了：要和下载失败分开，这多半是杀毒软件干的，不是来源的问题。
func TestDownloadVanished(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("安装包")) }))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "x.exe")
	onSync(t, func(name string) { os.Remove(name) })
	if err := Download(context.Background(), srv.Client(), srv.URL, fileOf("x.exe", []byte("安装包")), dst); !errors.Is(err, ErrVanished) {
		t.Fatalf("应该说明文件不见了：%v", err)
	}
	if err := Download(context.Background(), srv.Client(), srv.URL, fileOf("x.exe", []byte("别的内容")), dst); errors.Is(err, ErrVanished) {
		t.Fatalf("内容本来就不对，不算不见了：%v", err)
	}
	srv.Config.Handler = http.NotFoundHandler()
	var status StatusError
	if err := Download(context.Background(), srv.Client(), srv.URL, fileOf("x.exe", []byte("安装包")), dst); !errors.As(err, &status) || status != 404 || Offline(err) {
		t.Fatalf("对方没有这个文件，应该说明返回 404：%v", err)
	}
	srv.Close()
	if err := Download(context.Background(), srv.Client(), srv.URL, fileOf("x.exe", []byte("安装包")), dst); !Offline(err) {
		t.Fatalf("应该算连不上：%v", err)
	}
}

// 平时只比较大小，断电后大小对、内容是空的安装包要靠 Check 查出来，删掉以后才会重新下载。
func TestCacheCheck(t *testing.T) {
	c := testCache(t, t.TempDir(), map[string]string{"windows": "好的", "darwin": "坏的"})
	good, _, _ := c.Path("windows")
	bad, f, _ := c.Path("darwin")
	os.WriteFile(good, []byte("好的"), 0o644)
	os.WriteFile(bad, make([]byte, f.Size), 0o644)
	if c.Complete() != "0.3.1" {
		t.Fatal("只比较大小时看不出坏了")
	}
	if got := c.Check(); !slices.Equal(got, []string{"darwin.zip"}) {
		t.Fatalf("应该查出坏的那个：%v", got)
	}
	if _, _, ok := c.Path("darwin"); ok {
		t.Fatal("坏的应该删掉，好重新下载")
	}
	if _, _, ok := c.Path("windows"); !ok || len(c.Check()) != 0 {
		t.Fatal("好的应该留着")
	}
	// 缓存文件夹整个被清掉了，也能重新下载
	os.RemoveAll(filepath.Dir(good))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("好的")) }))
	defer srv.Close()
	if err := c.Download(context.Background(), srv.Client(), srv.URL, "windows"); err != nil {
		t.Fatal(err)
	}
}
