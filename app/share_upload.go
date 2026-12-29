package main

import (
	"cmp"
	"context"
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
	dest, err := os.Lstat(out)
	if err != nil || !dest.IsDir() {
		return fail(errors.New("无法确认“分享”文件夹的位置，请检查它是否被替换"))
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
	if size >= 0 && n != size {
		return fail(errors.New("文件没有传完整，请重新上传"))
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
	if now, err := os.Lstat(out); err != nil || !os.SameFile(dest, now) {
		return fail(errors.New("上传期间“分享”文件夹发生了变化，请重新上传"))
	}
	// 扫描可能滞后，候选必须重新读盘。备份不算自己的分享。
	candidate := pj.uploaded[fp]
	if filepath.Dir(candidate) != out {
		candidate = ""
		if v := pj.videos.Get(fp); v != nil && !inBackupDir(v.Dir) {
			candidate = v.Path()
		}
	}
	if candidate != "" {
		same, err := sameUpload(candidate, part, fp, n)
		if err != nil {
			return fail(err)
		}
		if same {
			return filepath.Base(candidate), true, nil
		}
		pj.videos.Recheck(dir, candidate)
	}
	path := uniqueName(out, name, false, nil)
	if err := store.Rename(part, path, 3*time.Second); err != nil {
		return fail(err)
	}
	if mtime > 0 { // 剪辑软件按修改时间认素材，和原来的保持一致
		t := time.UnixMilli(mtime)
		os.Chtimes(path, t, t)
	}
	if pj.uploaded == nil {
		pj.uploaded = map[string]string{}
	}
	pj.uploaded[fp] = path
	pj.videos.Written(path)
	return filepath.Base(path), false, nil
}

// sameUpload 只在确认两份内容相同、核对期间文件没被换掉时才跳过上传。
func sameUpload(path, part, fp string, size int64) (bool, error) {
	before, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || !before.Mode().IsRegular() {
		return false, errors.New("无法核对已有文件，请检查分享文件夹后重试")
	}
	if before.Size() != size {
		return false, nil
	}
	kind := media.KindOf(path)
	have, err := media.Fingerprint(path, kind, size)
	if err != nil || have != fp {
		return false, err
	}
	if media.Sampled(kind, size) {
		a, err := localDigest(context.Background(), path)
		if err != nil {
			return false, err
		}
		b, err := localDigest(context.Background(), part)
		if err != nil {
			return false, err
		}
		if a != b {
			return false, fmt.Errorf("与「%s」的快速指纹相同，但内容不同。请重新导出后再上传", filepath.Base(path))
		}
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) || after.Size() != size || !before.ModTime().Equal(after.ModTime()) {
		return false, errors.New("核对时已有文件发生了变化，请重新上传")
	}
	return true, nil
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
	u := pj.app.upd
	u.mu.Lock()
	if u.applying {
		u.mu.Unlock()
		httpErr(w, errors.New("程序正在更新，请稍后再上传"), http.StatusConflict)
		return
	}
	u.uploads++
	u.mu.Unlock()
	defer func() { u.mu.Lock(); u.uploads--; u.mu.Unlock() }()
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
