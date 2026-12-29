package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 完整性检查只用于备份，播放、列目录和扫描仍然不需要通读大文件。
//
// 几十 GB 的文件算一遍校验值、几万个文件列一遍清单都要好几分钟，所以向同事要这些东西时不设总时限：
// 对方还在忙的时候每隔几秒送一个空行过来（heartbeat），连续 30 秒什么都没收到才算断了（stallReader）。

var beatEvery = 3 * time.Second // 测试里改短

// heartbeat 在要忙很久才有结果的回应里先送空行。头几秒不送，很快就出错的还能用正常的状态码回应。
type heartbeat struct {
	w    http.ResponseWriter
	last time.Time
	sent bool
}

func newHeartbeat(w http.ResponseWriter) *heartbeat { return &heartbeat{w: w, last: time.Now()} }

func (h *heartbeat) beat() {
	if time.Since(h.last) < beatEvery {
		return
	}
	h.last, h.sent = time.Now(), true
	io.WriteString(h.w, "\n")
	http.NewResponseController(h.w).Flush()
}

func fileDigest(ctx context.Context, f *os.File, beat func()) (string, error) {
	before, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		beat()
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	after, err := f.Stat()
	if err != nil {
		return "", err
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return "", errors.New("校验时文件发生了变化")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func localDigest(ctx context.Context, p string) (string, error) {
	st, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("请检查文件类型")
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return fileDigest(ctx, f, func() {})
}

// 文件与校验使用同一套项目和路径检查。单独请求校验值，避免长视频拖慢首帧或触发下载的首包超时。
func serveChecksum(w http.ResponseWriter, r *http.Request, f *os.File) bool {
	if !strings.HasPrefix(r.URL.Path, "/peer/check/") {
		return false
	}
	w.Header().Set("Content-Type", "text/plain")
	alive := newHeartbeat(w)
	sum, err := fileDigest(r.Context(), f, alive.beat)
	switch {
	case err == nil:
		fmt.Fprint(w, sum)
	case !alive.sent:
		http.Error(w, digestText, http.StatusConflict)
	}
	// 空行已经送出去的，状态码改不了了；后面没有校验值，对方就知道没算成
	return true
}

var errStalled = errors.New("30 秒没有收到数据")

// stallReader 读对方送来的数据，等了 stallTimeout 还没有就断开。只算等网络的时间，本机硬盘写得慢不算。
type stallReader struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	r      io.Reader
}

func (s stallReader) Read(p []byte) (int, error) {
	timer := time.AfterFunc(stallTimeout, func() { s.cancel(errStalled) })
	n, err := s.r.Read(p)
	timer.Stop()
	if err != nil && err != io.EOF && errors.Is(context.Cause(s.ctx), errStalled) {
		err = errStalled
	}
	return n, err
}

// slowGet 向同事要一份可能要忙很久才给得出来的东西，规则见文件开头。
func (pj *Project) slowGet(ctx context.Context, src supply, path string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(stallTimeout, func() { cancel(errStalled) }) // 等对方开口的时间
	resp, err := pj.peerDo(ctx, pj.app.dl.client, src.id, src.addr, path, nil)
	timer.Stop()
	if err != nil {
		if errors.Is(context.Cause(ctx), errStalled) {
			err = errStalled
		}
		return nil, errSource{err}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return io.ReadAll(io.LimitReader(stallReader{ctx, cancel, resp.Body}, limit))
	case http.StatusNotFound:
		return nil, errGone{refusedText(resp.Body)}
	case http.StatusServiceUnavailable:
		return nil, errSource{errors.New(refusedText(resp.Body))}
	}
	return nil, errors.New(refusedText(resp.Body))
}

const digestText = "对方的文件暂时没法核对，可能正在改动"

// remoteDigest 向对方要一个文件的校验值。target 是拿这个文件用的地址。
func (pj *Project) remoteDigest(ctx context.Context, src supply, target string) (string, error) {
	data, err := pj.slowGet(ctx, src, strings.Replace(target, "/peer/", "/peer/check/", 1), 1<<20)
	if errors.As(err, new(errGone)) {
		return "", errGone{goneText}
	}
	if err != nil {
		return "", err
	}
	sum := strings.TrimSpace(string(data))
	if _, err := hex.DecodeString(sum); err != nil || len(sum) != sha256.Size*2 {
		return "", errors.New(digestText)
	}
	return sum, nil
}

// listTree 把同事共享文件夹里的一个文件夹展开成清单；rel 是文件时就只有它自己。
func (pj *Project) listTree(ctx context.Context, src supply, rel string) (*fileTree, error) {
	data, err := pj.slowGet(ctx, src, "/peer/files?deep=1&path="+url.QueryEscape(rel), 64<<20)
	if err != nil {
		if !errors.As(err, new(errGone)) && !errors.Is(err, errNotMember) {
			log.Printf("没要到 %s 的文件清单：%v", rel, err)
			err = errors.New(whyFailed(err))
		}
		return nil, err
	}
	var tree fileTree
	if err := json.Unmarshal(data, &tree); err != nil {
		log.Printf("%s 的文件清单不完整：%v", rel, err)
		return nil, errors.New("对方的文件清单没有传完整，请再试一次")
	}
	if tree.Err != "" {
		return nil, errors.New(tree.Err)
	}
	return &tree, nil
}

// whyFailed 把一次传输失败说成用户看得懂的话，不带网址和英文，原文由调用的地方写进日志。
func whyFailed(err error) string {
	switch {
	case errors.As(err, new(*url.Error)): // 请求没有得到回应
		return errPeerGone.Error()
	case errors.As(err, new(*net.OpError)), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "传到一半断开了"
	}
	text := explain(err).Error()
	if reAddr.MatchString(text) { // 握手没成功之类的，里面是对方的地址
		return errPeerGone.Error()
	}
	return text
}

var reAddr = regexp.MustCompile(`\d+(\.\d+){3}`)

// sameTime 判断两个修改时间（毫秒）是不是同一个。FAT、exFAT 这类格式的磁盘存不下毫秒，会取整到 1 秒或者 2 秒：
// 本机的时间正好是整的，又差不到一格，就算一样。本机时间带着毫秒却差了一两秒的，是对方又改过，要核对内容才知道。
func sameTime(local, remote int64) bool {
	diff := max(local-remote, remote-local)
	return diff <= 10 || local%1000 == 0 && diff < 1000 || local%2000 == 0 && diff < 2000
}

// sameFile 判断本机的一个文件，是不是以前从对方那里备份来的那一份：备份时修改时间会设成和对方一致，
// 所以大小和修改时间都一样就算，不用通读内容。
func sameFile(st os.FileInfo, size, mtime int64) bool {
	return st.Mode().IsRegular() && st.Size() == size && sameTime(st.ModTime().UnixMilli(), mtime)
}

// findAlike 在大小一样、时间不一样的几个已有文件里，找内容和对方现在的一样的，没有时返回空。
// 对方的校验值没要到时返回错误，过一会儿再核对：没核对成不等于没有，不能就此又传一份“名字 (1)”。
func (pj *Project) findAlike(ctx context.Context, f *dlFile, src supply, target string) (string, error) {
	defer pj.app.dl.checking(f)()
	want := ""
	for _, p := range f.Alike {
		if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || st.Size() != f.Size {
			continue // 排队的时候又动过
		}
		if want == "" {
			var err error
			if want, err = pj.remoteDigest(ctx, src, target); err != nil {
				return "", err
			}
		}
		sum, err := localDigest(ctx, p)
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case err != nil:
			log.Printf("已有的 %s 读不出来，不能当备份用：%v", p, err)
		case sum == want:
			return p, nil
		}
	}
	return "", nil
}

// verifyDownload 在改名、登记备份之前核对传来的内容，对得上才算数。
func (pj *Project) verifyDownload(ctx context.Context, j *dlJob, f *dlFile, src supply, target string) error {
	defer pj.app.dl.checking(f)()
	part := f.partPath()
	sum, err := localDigest(ctx, part)
	if err != nil {
		return errLocal{err}
	}
	expected, err := pj.remoteDigest(ctx, src, target)
	if err != nil {
		return err
	}
	same := sum == expected
	if same && j.FP != "" {
		fp, err := fingerprintOf(part, f.Local, f.Size)
		if err != nil {
			return errLocal{err}
		}
		same = fp == j.FP
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !same {
		if err := os.Remove(part); err != nil {
			return errLocal{err}
		}
		pj.app.dl.setGot(f, 0)
		return errors.New("收到的内容和原文件对不上，要从头再传一次")
	}
	return pj.finishFile(j, f, src.id, sum)
}

// fingerprintOf 算一个文件的指纹。name 是它的正式名字：没传完的临时文件从名字看不出是什么类型。
func fingerprintOf(path, name string, size int64) (string, error) {
	return media.Fingerprint(path, media.KindOf(name), size)
}

var errUnverified = errors.New("缺少原始校验值，已保留文件")

// checkBackupPath 要求从“备份”到文件的每一层都仍是本项目的普通目录，不能通过链接移走别处的文件。
func checkBackupPath(root, path string) error {
	if root == path || filepath.Clean(path) != path {
		return errors.New("文件不在本项目的备份文件夹内")
	}
	return checkBackupDir(root, filepath.Dir(path))
}

func checkBackupDir(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) || filepath.Clean(dir) != dir {
		return errors.New("文件不在本项目的备份文件夹内")
	}
	for ; ; dir = filepath.Dir(dir) {
		st, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return errors.New("备份文件夹已被替换，请核对路径")
		}
		if dir == root {
			return nil
		}
		if dir == filepath.Dir(dir) {
			return errors.New("无法确认备份路径")
		}
	}
}

// checkedCopy 供传输记录删除、移除备份和批量清理共用。旧记录只有指纹时，必须能覆盖整个文件。
func checkedCopy(root string, f *dlFile) (os.FileInfo, error) {
	if err := checkBackupPath(root, f.Local); err != nil {
		return nil, err
	}
	st, err := os.Lstat(f.Local)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() != f.Size {
		return nil, nil
	}
	var sum string
	want := f.Digest
	if want != "" {
		sum, err = localDigest(context.Background(), f.Local)
	} else if kind := media.KindOf(f.Local); kind != "" && media.ValidFP(f.FP) && !media.Sampled(kind, f.Size) {
		want = f.FP
		sum, err = fingerprintOf(f.Local, f.Local, f.Size)
	} else {
		return nil, errUnverified
	}
	if err != nil {
		return nil, fmt.Errorf("「%s」没能核对，已保留：%v", filepath.Base(f.Local), explain(err))
	}
	if sum != want {
		return nil, nil
	}
	return st, nil
}

// stillChecked 核对大文件和等待文件解除占用都可能耗时，真正移走前再检查位置和身份。
func (pj *Project) stillChecked(root, path string, before os.FileInfo) bool {
	if pj.app.project(pj.id) != pj || filepath.Join(pj.config().ShareDir, store.BackupDirName) != root || checkBackupPath(root, path) != nil {
		return false
	}
	after, err := os.Lstat(path)
	return err == nil && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}
