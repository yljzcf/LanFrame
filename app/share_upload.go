package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 上传：在网页上选好文件，复制一份到自己的“分享”文件夹，和用户自己放进去的完全一样。
//
//   - 浏览器不告诉网页文件在哪，只能把内容整个送过来，所以是复制，原来的文件不动；
//   - 先写成隐藏的临时文件，写完才改成正式的名字：扫描和同事都看不到写了一半的；
//   - 从不覆盖：内容已经有了的不再存一份，同名但内容不一样的叫“名字 (1)”。

// saveUpload 把 body 存进“分享”，返回存成了什么名字。had 为真表示同样的内容本来就有，没有再存，name 是原来那份的名字。
// size 是文件的大小，不知道时是 -1；mtime 是它的修改时间，毫秒。
func (pj *Project) saveUpload(body io.Reader, size int64, name string, mtime int64) (saved string, had bool, err error) {
	fail := func(err error) (string, bool, error) { return "", false, err }
	name = safeName(name)
	kind := media.KindOf(name)
	switch {
	case store.HiddenName(name):
		return fail(errors.New("以句点开头的是隐藏文件，同事看不到，请先改名"))
	case kind == "":
		return fail(errors.New("这种格式这里放不了，请导出成 MP4、MOV，或者用常见的图片、音频格式"))
	case size == 0:
		return fail(errors.New("这个文件是空的"))
	}
	if err := pj.checkShare(); err != nil {
		return fail(err)
	}
	dir := pj.config().ShareDir
	out := filepath.Join(dir, store.OutDirName)
	if err := os.Mkdir(out, 0o755); err != nil && !errors.Is(err, fs.ErrExist) { // 用户把“分享”删了
		return fail(err)
	}
	if free, err := freeSpace(out); err == nil && size > 0 && uint64(size) > free {
		return fail(fmt.Errorf("磁盘空间不够，这个文件有 %s，只剩 %s", humanSize(size), humanSize(int64(free))))
	}

	part := filepath.Join(out, partName(store.RandomHex(12)))
	defer os.Remove(part) // 改成正式名字以后就没有它了。传到一半退出了程序的，见 sweepParts
	n, err := writeNew(part, body)
	if err != nil {
		return fail(err)
	}
	if n == 0 {
		return fail(errors.New("这个文件是空的"))
	}
	fp, err := media.Fingerprint(part, kind, n)
	if err != nil {
		return fail(err)
	}

	// 挑名字和改名之间，不能换了共享文件夹，也不能有另一个上传挑中同一个名字
	pj.shareMu.Lock()
	defer pj.shareMu.Unlock()
	if pj.app.project(pj.id) != pj {
		return fail(errors.New("项目已退出"))
	}
	if pj.config().ShareDir != dir {
		return fail(errors.New("共享文件夹刚刚换过，请重新上传"))
	}
	if err := pj.checkShare(); err != nil {
		return fail(err)
	}
	// 只列一份内容相同的，再存一份只会占地方。“备份”里的不算：那是同事的，现在要当成自己的分享
	if v := pj.videos.Get(fp); v != nil && !inBackupDir(v.Dir) && fileExists(v.Path()) {
		return v.Name, true, nil
	}
	path := uniqueName(out, name, false, nil)
	if err := store.Rename(part, path, 3*time.Second); err != nil {
		return fail(err)
	}
	if mtime > 0 { // 剪辑软件按修改时间认素材，和原来的保持一致
		t := time.UnixMilli(mtime)
		os.Chtimes(path, t, t)
	}
	pj.videos.Written(path)
	return filepath.Base(path), false, nil
}

// writeNew 把 body 写进新文件 path，返回写了多少字节。
func writeNew(path string, body io.Reader) (int64, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.CopyBuffer(struct{ io.Writer }{f}, body, make([]byte, 1<<20))
	return n, cmp.Or(err, f.Close())
}

// apiUpload：请求的正文就是文件内容，名字和修改时间在地址里。
func (pj *Project) apiUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mtime, _ := strconv.ParseInt(q.Get("mtime"), 10, 64)
	name, had, err := pj.saveUpload(r.Body, r.ContentLength, q.Get("name"), mtime)
	if err != nil {
		// 没收完就回应的话，有的浏览器只会说连接断了，看不到原因
		io.Copy(io.Discard, r.Body)
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	if !had {
		log.Printf("上传了 %s", name)
		pj.rescanSoon()
	}
	writeJSON(w, map[string]any{"name": name, "had": had})
}
