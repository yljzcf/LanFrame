package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// upload 像网页一样上传一个文件，返回状态码和回应。
func upload(t *testing.T, a *App, name, content string, mtime int64) (int, string) {
	t.Helper()
	w := localPost(t, a, fmt.Sprintf("/upload?name=%s&mtime=%d", url.QueryEscape(name), mtime), content)
	a.dl.bg.Wait() // 后台的扫描
	return w.Code, strings.TrimSpace(w.Body.String())
}

func outFiles(a *App) string {
	entries, _ := os.ReadDir(filepath.Join(a.pj().config().ShareDir, "分享"))
	names := []string{}
	for _, e := range entries { // 临时文件也算，不能留下
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// 上传的存进“分享”，马上列出来，修改时间和原来的一样；同名不同内容的另存，内容已经有了的不再存，都不覆盖。
func TestUpload(t *testing.T) {
	a := newTestApp(t, "A")
	made := time.Now().Add(-3 * time.Second).UnixMilli() // 刚导出的，平时要等 10 秒才列出来
	if code, body := upload(t, a, "片子_v01.mp4", "第一版", made); code != 200 || body != `{"had":false,"name":"片子_v01.mp4"}` {
		t.Fatal(code, body)
	}
	list := a.pj().videos.List()
	if len(list) != 1 || list[0].Dir != "分享" || list[0].ModTime != made {
		t.Fatalf("应该马上列出来，修改时间不变：%+v", list)
	}
	if code, body := upload(t, a, "片子_v01.mp4", "内容换了", made); code != 200 || body != `{"had":false,"name":"片子_v01 (1).mp4"}` {
		t.Error("同名但内容不一样的要另存：", code, body)
	}
	if code, body := upload(t, a, "换了名字.mp4", "第一版", made); code != 200 || body != `{"had":true,"name":"片子_v01.mp4"}` {
		t.Error("内容已经有了的不再存一份：", code, body)
	}
	if got := outFiles(a); got != "片子_v01 (1).mp4 片子_v01.mp4" {
		t.Error(got)
	}
	if got := readFile(t, filepath.Join(a.pj().config().ShareDir, "分享", "片子_v01.mp4")); got != "第一版" {
		t.Error("原来的不能被盖掉：", got)
	}
	// 用户把“分享”整个删了也能传
	regressionCheck(t, os.RemoveAll(filepath.Join(a.pj().config().ShareDir, "分享")))
	a.pj().rescan()
	if code, body := upload(t, a, "海报.png", "图", 0); code != 200 {
		t.Error(code, body)
	}
}

// 存不了的说清楚原因，什么都不留下；名字里的路径跳不出“分享”。
func TestUploadRefused(t *testing.T) {
	a := newTestApp(t, "A")
	for _, c := range []struct{ name, content, want string }{
		{"工程.prproj", "x", "这种格式"},
		{"片子.mkv", "x", "这种格式"},
		{".隐藏.mp4", "x", "隐藏文件"},
		{"../../外面.mp4", "x", "隐藏文件"},
		{"空的.mp4", "", "空的"},
	} {
		if code, body := upload(t, a, c.name, c.content, 0); code != http.StatusBadRequest || !strings.Contains(body, c.want) {
			t.Errorf("%s：%d %s", c.name, code, body)
		}
	}
	if code, body := upload(t, a, `子/..\x.mp4`, "x", 0); code != 200 || body != `{"had":false,"name":"子_.._x.mp4"}` {
		t.Error("路径里的分隔符应该换掉：", code, body)
	}
	old := freeSpace
	t.Cleanup(func() { freeSpace = old })
	freeSpace = func(string) (uint64, error) { return 3, nil }
	if code, body := upload(t, a, "大片.mp4", "很大的片子", 0); code != http.StatusBadRequest || !strings.Contains(body, "磁盘空间不够") {
		t.Error(code, body)
	}
	freeSpace = old
	// 传到一半断了（取消、关网页）
	cut := io.MultiReader(strings.NewReader("一半"), iotest.ErrReader(errors.New("断了")))
	if _, _, err := a.pj().saveUpload(cut, 100, "断了.mp4", 0); err == nil {
		t.Error("没传完的不能算成功")
	}
	// 传的时候换了共享文件夹
	moving := io.MultiReader(strings.NewReader("内容"), readerFunc(func([]byte) (int, error) {
		_, err := a.pj().changeFolder(t.TempDir())
		regressionCheck(t, err)
		return 0, io.EOF
	}))
	before := a.pj().config().ShareDir
	if _, _, err := a.pj().saveUpload(moving, -1, "搬家.mp4", 0); err == nil || !strings.Contains(err.Error(), "刚刚换过") {
		t.Error("换了共享文件夹应该重新上传：", err)
	}
	a.dl.bg.Wait()
	if entries, _ := os.ReadDir(filepath.Join(before, "分享")); len(entries) != 1 || outFiles(a) != "" {
		t.Errorf("没成功的什么都不该留下：%v %s", entries, outFiles(a))
	}
	// 共享文件夹不见了：不能替用户把它建回来
	dir := a.pj().config().ShareDir
	regressionCheck(t, os.Rename(dir, dir+"-挪走"))
	if code, _ := upload(t, a, "x.mp4", "x", 0); code != http.StatusBadRequest || fileExists(dir) {
		t.Error("共享文件夹不在时不能上传，也不能建一个空的：", code)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// 上传到一半退出了程序，留下的临时文件一天以后清掉，用户自己的隐藏文件不动。
func TestSweepUploads(t *testing.T) {
	a := newTestApp(t, "A")
	past := time.Now().Add(-25 * time.Hour)
	stale := writeShareFile(t, a, "分享/"+partName("0123456789abcdef01234567"), "一半")
	fresh := writeShareFile(t, a, "分享/"+partName("fedcba9876543210fedcba98"), "正在传")
	mine := writeShareFile(t, a, "分享/.我的.lanpart", "用户的")
	setTime(t, stale, past)
	setTime(t, mine, past)
	a.pj().sweepParts()
	if fileExists(stale) || !fileExists(fresh) || !fileExists(mine) {
		t.Errorf("只清掉过了一天的：%s", outFiles(a))
	}
}

// 扫描还没赶上外部改写，连大小和修改时间都一样。上传仍应保留两个版本。
func TestUploadRechecksStaleIndex(t *testing.T) {
	a := newTestApp(t, "A")
	pj := a.pj()
	addMedia(t, pj, "first.mp4", "AAAA")
	path := pj.videos.List()[0].Path()
	info, err := os.Stat(path)
	regressionCheck(t, err)
	regressionCheck(t, os.WriteFile(path, []byte("BBBB"), 0o644))
	setTime(t, path, info.ModTime())
	code, body := upload(t, a, "again.mp4", "AAAA", 0)
	if code != 200 || !strings.Contains(body, `"had":false`) || len(pj.videos.List()) != 2 {
		t.Fatalf("没保留两个版本，返回 %d %s，列表 %d 项", code, body, len(pj.videos.List()))
	}
	if readFile(t, path) != "BBBB" || readFile(t, filepath.Join(filepath.Dir(path), "again.mp4")) != "AAAA" {
		t.Fatal("文件内容不符")
	}
}

func TestUploadBeforeRescan(t *testing.T) {
	old := rescanDelay
	rescanDelay = 200 * time.Millisecond
	t.Cleanup(func() { rescanDelay = old })
	a := newTestApp(t, "A")
	first := localPost(t, a, "/upload?name=one.mp4", "same")
	next := localPost(t, a, "/upload?name=two.mp4", "same")
	a.dl.bg.Wait()
	if first.Code != 200 || next.Code != 200 || !strings.Contains(next.Body.String(), `"had":true`) ||
		outFiles(a) != "one.mp4" || len(a.pj().videos.List()) != 1 {
		t.Fatalf("连续上传产生了重复项：%s %s %q", first.Body, next.Body, outFiles(a))
	}
}

func TestUploadChecksUnsampledBytes(t *testing.T) {
	a := newTestApp(t, "A")
	raw := make([]byte, 16<<20)
	addMedia(t, a.pj(), "original.mp4", string(raw))
	raw[5<<20] = 1 // 快速指纹不覆盖这一段
	code, msg := upload(t, a, "new.mp4", string(raw), 0)
	if code == 200 || !strings.Contains(msg, "内容不同") || outFiles(a) != "original.mp4" {
		t.Fatalf("不能把新内容报成已有：%d %s，文件 %q", code, msg, outFiles(a))
	}
}
