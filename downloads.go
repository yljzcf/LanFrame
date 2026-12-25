package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 从同事电脑上拿文件：同事开放的是共享文件夹（见 files.go），这边由程序在后台下载到自己共享文件夹的
// "备份/来源/"里，网页关了也继续；断网、对方离线、程序重启后都从断点接着下。
// 拿来的视频成为原主人视频的备份（见 backups.go），原主人不在时同事也能从这里看。

const (
	partExt      = ".lanpart"       // 没下完的文件
	maxParallel  = 2                // 同时下载的文件数
	stallTimeout = 30 * time.Second // 这么久没收到数据就断开重试
	maxFails     = 10               // 连续失败这么多次（约 6 分钟）就不再自动重试，等用户点"重试"
)

type dlFile struct {
	Path   string `json:"path"`  // 对方共享文件夹里的相对路径
	Local  string `json:"local"` // 存到本机的完整路径
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"`
	PartID string `json:"partID,omitempty"` // 旧记录没有编号，仍从原来的断点继续
	Digest string `json:"sha256,omitempty"` // 新建文件落盘时的完整内容
	Done   bool   `json:"done,omitempty"`
	Err    string `json:"err,omitempty"` // 这个文件下载失败的原因，比如对方已经删了

	got     atomic.Int64 // 已经下载的字节数
	active  bool
	cancel  context.CancelFunc
	fails   int
	retryAt time.Time
	lastErr string
}

// 同一目标路径可能先后属于多个任务。临时文件跟着本次传输走，不跟着文件名走。
func (f *dlFile) partPath() string {
	if f.PartID == "" {
		return f.Local + partExt
	}
	return filepath.Join(filepath.Dir(f.Local), ".lan-"+filepath.Base(f.PartID)+partExt)
}

type dlJob struct {
	ID       string    `json:"id"`
	Project  string    `json:"project"` // 从哪个项目里拿的，存到这个项目的"备份"里
	Peer     string    `json:"peer"`
	PeerName string    `json:"peerName"`
	Name     string    `json:"name"`  // 存到本机的名字
	Local    string    `json:"local"` // 存到本机的文件或文件夹（"备份/来源/…"）
	Dir      bool      `json:"dir,omitempty"`
	Files    []*dlFile `json:"files"`
	Created  int64     `json:"created"`
	Canceled bool      `json:"canceled,omitempty"`
	// 列表上点"备份视频"建的任务：按指纹拿，原主人（Peer）不在或者已经删了时，从在线的、存着备份的同事那里拿
	FP   string `json:"fp,omitempty"`
	Auto bool   `json:"auto,omitempty"` // 自动备份的，见 autobackup.go
	Err  string `json:"err,omitempty"`  // 整个任务停下的原因，比如对方不在项目里了、本机磁盘满了

	removing  bool    // 移除前正在核对内容，期间不能重试或重复清理
	speed     float64 // 字节/秒
	sampleAt  time.Time
	sampleGot int64
	doneAt    time.Time // 这次运行里下完的时间，网页用来提示一次
}

// dlView 是给网页看的一项下载。
type dlView struct {
	ID       string   `json:"id"`
	FP       string   `json:"fp,omitempty"` // "备份视频"的任务才有
	Project  string   `json:"project"`
	Auto     bool     `json:"auto,omitempty"`
	PeerName string   `json:"peerName"`
	Name     string   `json:"name"`
	Dir      bool     `json:"dir"`
	State    string   `json:"state"` // queued running waiting paused nospace retrying done partial failed canceled
	Err      string   `json:"err,omitempty"`
	Files    int      `json:"files"`
	Saved    int      `json:"saved"` // 此任务写入且可检查的文件数
	Location string   `json:"location"`
	Done     int      `json:"done"`
	Failed   []string `json:"failed,omitempty"` // 下载失败的文件和原因，最多 5 条
	Size     int64    `json:"size"`
	Got      int64    `json:"got"`
	Speed    float64  `json:"speed"`
	Created  int64    `json:"created"`
	DoneAt   int64    `json:"doneAt,omitempty"`
}

type downloads struct {
	path   string // downloads.json
	mu     sync.Mutex
	jobs   []*dlJob
	active int
	kickCh chan struct{}
}

// loadDownloads 读下载列表。projects 是配置里的项目，已经移除的项目的下载不留。
func loadDownloads(dataDir string, projects []ProjectConfig) *downloads {
	d := &downloads{path: filepath.Join(dataDir, "downloads.json"), kickCh: make(chan struct{}, 1)}
	data, err := os.ReadFile(d.path)
	if err == nil {
		if err := json.Unmarshal(data, &d.jobs); err != nil {
			log.Printf("下载列表读不了，从空的开始：%v", err)
			d.jobs = nil
		}
	}
	d.jobs = slices.DeleteFunc(d.jobs, func(j *dlJob) bool {
		return !slices.ContainsFunc(projects, func(c ProjectConfig) bool { return c.ID == j.Project })
	})
	// 上次没下完的，进度从已经下好的部分算起
	for _, j := range d.jobs {
		for _, c := range projects {
			if j.Project == c.ID && !j.finished() && !j.inRoot(c.ShareDir) {
				j.Err = movedBackupMessage
			}
		}
		for _, f := range j.Files {
			if st, err := os.Stat(f.partPath()); err == nil && !f.Done {
				f.got.Store(st.Size())
			}
		}
	}
	return d
}

// saveLocked 把下载列表存下来，程序重启或自动更新后接着下。调用时要持有 d.mu。
func (d *downloads) saveLocked() {
	data, _ := json.MarshalIndent(d.jobs, "", "  ")
	if err := store.WriteFileAtomic(d.path, data); err != nil {
		log.Printf("保存下载列表失败：%v", err)
	}
}

func (d *downloads) kick() {
	select {
	case d.kickCh <- struct{}{}:
	default:
	}
}

func (d *downloads) find(id string) *dlJob {
	for _, j := range d.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// stateLocked 是一项下载现在的状态。online 是对方在不在线，low 是磁盘快满了、自动备份停着。
func (j *dlJob) stateLocked(online, paused, low bool) string {
	if j.Canceled {
		return "canceled"
	}
	var done, failed, active, retrying int
	for _, f := range j.Files {
		switch {
		case f.Done:
			done++
		case f.Err != "":
			failed++
		case f.active:
			active++
		case f.fails > 0:
			retrying++
		}
	}
	switch {
	case done+failed == len(j.Files) && failed == 0:
		return "done"
	case done+failed == len(j.Files) && done > 0:
		return "partial"
	case done+failed == len(j.Files) || j.Err != "":
		return "failed"
	case active == 0 && low:
		return "nospace"
	case active > 0:
		return "running"
	case paused:
		return "paused"
	case !online:
		return "waiting"
	case retrying > 0:
		return "retrying"
	}
	return "queued"
}

func (j *dlJob) finished() bool {
	for _, f := range j.Files {
		if !f.Done && f.Err == "" {
			return j.Canceled || j.Err != ""
		}
	}
	return true
}

// localError 把本机写文件失败的原因说成用户能照着做的话。
func localError(dir string, err error) error {
	if errors.Is(err, fs.ErrPermission) && runtime.GOOS == "darwin" {
		return errors.New("macOS 没有允许「局域网审片」把文件存到 " + dir + "。" +
			"请打开 系统设置 → 隐私与安全性 → 文件与文件夹，找到「局域网审片」，打开共享文件夹所在的文件夹（比如\"桌面文件夹\"），再点\"重试\"。")
	}
	return fmt.Errorf("没法把文件存到 %s：%v", dir, err)
}

// onlinePeer 返回项目里在线的同事。
func (pj *Project) onlinePeer(id string) (Peer, bool) {
	for _, p := range pj.peers() {
		if p.ID == id && p.Online {
			return p, true
		}
	}
	return Peer{}, false
}

// listPeerFiles 向同事要共享文件夹里的文件列表；deep 时把选中的文件夹展开成文件清单。
func (pj *Project) listPeerFiles(ctx context.Context, peerID, rel string, deep bool) ([]fileEntry, error) {
	p, ok := pj.onlinePeer(peerID)
	if !ok {
		return nil, errors.New("对方不在线")
	}
	u := "/peer/files?path=" + url.QueryEscape(rel)
	if deep {
		u += "&deep=1"
	}
	resp, err := pj.peerDo(ctx, pj.app.client, p.ID, p.Addr, u, nil)
	if errors.Is(err, errNotMember) {
		return nil, err
	}
	if err != nil {
		return nil, errors.New("连不上对方，请确认对方的程序开着")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(refusedText(resp.Body))
	}
	var list []fileEntry
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("对方返回的文件列表不对：%v", err)
	}
	return list, nil
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func sizeOf(j *dlJob) int64 {
	var n int64
	for _, f := range j.Files {
		n += f.Size
	}
	return n
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// downloadLoop 不停地把排队的文件交给下载，同时最多 maxParallel 个。
func (a *App) downloadLoop() {
	for {
		a.scheduleDownloads()
		select {
		case <-a.dl.kickCh:
		case <-time.After(time.Second):
		}
	}
}

// downloadSource 是这项下载这次从哪里拿：一般就是对方；"备份视频"先找原主人（文件还在的话），
// 不然找在线的、存着这个视频（包括备份）的同事。没有在线的返回空。
func downloadSource(j *dlJob, peers []Peer) (id, addr string) {
	for _, owner := range []bool{true, false} {
		for _, p := range peers {
			if !p.Online || owner != (p.ID == j.Peer) {
				continue
			}
			if j.FP == "" {
				return p.ID, p.Addr
			}
			for _, v := range p.Videos {
				if v.FP == j.FP && !v.Missing {
					return p.ID, p.Addr
				}
			}
		}
		if j.FP == "" {
			break
		}
	}
	return "", ""
}

// scheduleDownloads 安排能开始的下载：用户点的在前；自动备份的只在没有别的在下时才开始，一次一个。
func (a *App) scheduleDownloads() {
	// 暂停服务时不走局域网，下载也停下
	if a.paused() {
		return
	}
	type source struct {
		pj    *Project
		peers []Peer
	}
	projects := map[string]source{}
	for _, pj := range a.active() {
		projects[pj.id] = source{pj, pj.peers()}
	}
	d := a.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	for _, auto := range []bool{false, true} {
		limit := maxParallel
		if auto {
			limit = 1
		}
		for _, j := range d.jobs {
			from := projects[j.Project]
			if j.Auto != auto || from.pj == nil || j.Canceled || j.Err != "" { // 离线项目不启动任务
				continue
			}
			if auto && from.pj.auto.lowDisk() {
				continue
			}
			src, addr := downloadSource(j, from.peers)
			if addr == "" {
				continue
			}
			for _, f := range j.Files {
				if d.active >= limit {
					break
				}
				if f.Done || f.Err != "" || f.active || now.Before(f.retryAt) {
					continue
				}
				ctx, cancel := context.WithCancel(context.Background())
				f.active, f.cancel = true, cancel
				d.active++
				go from.pj.runDownload(ctx, j, f, src, addr)
			}
		}
	}
}

// 下载一个文件失败的几种情况
type (
	errGone  struct{ msg string } // 这个文件拿不到了（对方删了），其他文件照常下
	errLocal struct{ err error }  // 本机的问题（没权限、磁盘满了），整个任务停下等用户处理
	errJob   struct{ msg string } // 对方的问题（不在这个项目里了、关了文件下载），整个任务停下
)

var errStalled = errors.New("30 秒没有收到数据，断开重试")

// retryBase 是第一次重试前等的时间，之后每次翻倍，最长 1 分钟。测试里改短。
var retryBase = 5 * time.Second

// refusedText 是对方拒绝时说的原因，比如关闭了文件下载。
func refusedText(body io.Reader) string {
	msg, _ := io.ReadAll(io.LimitReader(body, 1024))
	if m := strings.TrimSpace(string(msg)); m != "" {
		return m
	}
	return "对方拒绝了"
}

func (e errGone) Error() string  { return e.msg }
func (e errLocal) Error() string { return e.err.Error() }
func (e errJob) Error() string   { return e.msg }

func (pj *Project) runDownload(ctx context.Context, j *dlJob, f *dlFile, src, addr string) {
	target := "/peer/file?path=" + url.QueryEscape(f.Path)
	if j.FP != "" {
		target = "/peer/video/" + j.FP
	}
	progressed, err := pj.fetchFile(ctx, f, src, addr, target)
	d := pj.app.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	f.active, f.cancel = false, nil
	d.active--
	var gone errGone
	var local errLocal
	var job errJob
	switch {
	case err == nil:
		f.Done, f.fails, f.lastErr = true, 0, ""
		if !j.Dir {
			j.Name, j.Local = filepath.Base(f.Local), f.Local
		}
		if j.finished() && !j.Canceled {
			j.doneAt = time.Now()
			log.Printf("从 %s 下载完了 %s", j.PeerName, j.Local)
			if j.Auto {
				go pj.autoBackup() // 接着备份下一个
			}
		}
	case j.Canceled:
		os.Remove(f.partPath())
	case ctx.Err() != nil: // 任务取消或项目退出
	case errors.As(err, &gone) && j.FP == "": // "备份视频"的话这台没有了还可以换一台，照常重试
		f.Err = gone.msg
	case errors.As(err, &local):
		j.Err = localError(filepath.Dir(f.Local), local.err).Error()
		log.Printf("下载 %s 停下了：%v", f.Local, local.err)
	case errors.As(err, &job):
		j.Err = job.msg
	default:
		if progressed {
			f.fails = 0 // 断之前下到了数据，说明网络是通的，只是不稳
		}
		f.fails++
		f.lastErr = err.Error()
		if f.fails >= maxFails {
			f.Err = "多次重试都失败了：" + f.lastErr
		} else {
			f.retryAt = time.Now().Add(min(retryBase<<(f.fails-1), time.Minute))
		}
		log.Printf("下载 %s 失败（第 %d 次）：%v", f.Path, f.fails, err)
	}
	d.saveLocked()
	d.kick()
}

// fetchFile 下载一个文件到独立的 .lanpart，下完核对大小、改回原名，再设成原文件的修改时间。
// 已经有 .lanpart 时从断点接着下；对方的文件改过的话（If-Range 对不上）对方会返回整个文件，从头下。
// progressed 表示这一次有没有收到数据。
func (pj *Project) fetchFile(ctx context.Context, f *dlFile, peerID, addr, target string) (progressed bool, err error) {
	part := f.partPath()
	if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
		return false, errLocal{err}
	}
	var off int64
	if st, err := os.Stat(part); err == nil && st.Size() <= f.Size {
		off = st.Size()
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	header := http.Header{}
	if off > 0 {
		header.Set("Range", fmt.Sprintf("bytes=%d-", off))
		header.Set("If-Range", time.UnixMilli(f.MTime).UTC().Format(http.TimeFormat))
	}
	resp, err := pj.peerDo(ctx, pj.app.stream, peerID, addr, target, header)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	size, mtime := f.Size, f.MTime
	modern := resp.Header.Get(verifyHeader) == "sha256"
	// 旧版本没有内容校验接口，无法证明断点仍属于同一文件。回退为完整请求。
	if off > 0 && !modern && (resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable) {
		if err := os.Remove(part); err != nil {
			return false, errLocal{err}
		}
		f.got.Store(0)
		return false, errors.New("对方版本不支持续传校验，将从头备份")
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		var start, end, total int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil || start != off || total != f.Size {
			os.Remove(part)
			return false, errors.New("续传的位置对不上，从头备份")
		}
	case http.StatusOK:
		off = 0 // 没要续传，或者对方的文件改过了，从头下
		if resp.ContentLength >= 0 {
			size = resp.ContentLength
		}
		if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil && t.Unix() != time.UnixMilli(mtime).Unix() {
			mtime = t.UnixMilli()
		}
	case http.StatusRequestedRangeNotSatisfiable:
		// 文件没改过（If-Range 对上了），.lanpart 已经是完整的，只差改名
		if off != f.Size {
			os.Remove(part)
			return false, errors.New("续传的位置对不上，从头备份")
		}
		return false, pj.verifyDownload(ctx, f, peerID, addr, target, size, mtime, modern)
	case http.StatusNotFound:
		return false, errGone{"对方已经没有这个文件了"}
	case http.StatusForbidden:
		return false, errJob{refusedText(resp.Body)}
	default:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return false, fmt.Errorf("对方返回 %d %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	flag := os.O_WRONLY | os.O_CREATE
	if off == 0 {
		flag |= os.O_TRUNC
	}
	out, err := os.OpenFile(part, flag, 0o644)
	if err != nil {
		return false, errLocal{err}
	}
	if _, err := out.Seek(off, io.SeekStart); err != nil {
		out.Close()
		return false, errLocal{err}
	}
	// 30 秒没有新数据就断开，交给重试
	stall := time.AfterFunc(stallTimeout, func() { cancel(errStalled) })
	defer stall.Stop()
	got := off
	f.got.Store(got)
	buf := make([]byte, 1<<20)
	body := io.LimitReader(resp.Body, size-off+1)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return progressed, errLocal{werr}
			}
			got += int64(n)
			f.got.Store(got)
			progressed = true
			stall.Reset(stallTimeout)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			if errors.Is(context.Cause(ctx), errStalled) {
				return progressed, errStalled
			}
			return progressed, rerr
		}
	}
	if err := out.Close(); err != nil {
		return progressed, errLocal{err}
	}
	if got != size {
		return progressed, fmt.Errorf("收到 %d 字节，应该是 %d 字节，接着下", got, size)
	}
	stall.Stop()
	return false, pj.verifyDownload(ctx, f, peerID, addr, target, size, mtime, modern)
}

// finishFile 把下完的 .lanpart 改回原名。下载期间有人在本机放了同名文件的话，换一个名字，不覆盖。
// 改名之前先看是不是同事的视频，是的话记成备份。
func (pj *Project) finishFile(peerID string, f *dlFile, part string, size, mtime int64) error {
	d := pj.app.dl
	d.mu.Lock()
	if size != f.Size || mtime != f.MTime {
		f.Size, f.MTime = size, mtime
	}
	if _, err := os.Lstat(f.Local); err == nil {
		f.Local = uniqueName(filepath.Dir(f.Local), filepath.Base(f.Local), false, nil)
	}
	local := f.Local
	d.mu.Unlock()
	pj.noteBackup(peerID, local, part, size)
	if err := os.Rename(part, local); err != nil {
		return errLocal{err}
	}
	t := time.UnixMilli(mtime)
	os.Chtimes(local, t, t) // 剪辑软件按修改时间认素材，和对方的保持一致
	if err := platform.MarkDownloaded(local); err != nil {
		log.Printf("给 %s 加来源标记失败：%v", local, err)
	}
	f.got.Store(size)
	return nil
}

// snapshot 是给网页看的下载列表，最新的在前面。
func (a *App) downloadsView() []dlView {
	peers := map[string][]Peer{} // 正在用的项目 -> 里面的同事
	low := map[string]bool{}
	for _, pj := range a.active() {
		peers[pj.id], low[pj.id] = pj.peers(), pj.auto.lowDisk()
	}
	paused := a.paused()
	d := a.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	out := []dlView{}
	for i := len(d.jobs) - 1; i >= 0; i-- {
		j := d.jobs[i]
		v := dlView{
			ID: j.ID, FP: j.FP, Auto: j.Auto, Project: j.Project, PeerName: j.PeerName, Name: j.Name, Dir: j.Dir, Files: len(j.Files), Created: j.Created,
			Err: j.Err,
		}
		here, ok := peers[j.Project]
		if !ok {
			continue
		}
		v.Location = j.Local
		if !j.Dir && len(j.Files) == 1 {
			v.Location = j.Files[0].Local
			v.Name = filepath.Base(v.Location)
		}
		_, addr := downloadSource(j, here)
		v.State = j.stateLocked(addr != "", paused, j.Auto && low[j.Project])
		for _, f := range j.Files {
			v.Size += f.Size
			switch {
			case f.Done:
				v.Done++
				if f.Digest != "" {
					v.Saved++
				}
				v.Got += f.Size
			case f.Err != "":
				if len(v.Failed) < 5 {
					v.Failed = append(v.Failed, f.Path+"："+f.Err)
				}
				v.Got += f.Size // 失败的不再算剩余
			default:
				v.Got += f.got.Load()
				if v.Err == "" && f.lastErr != "" && !f.active {
					v.Err = "正在重试：" + f.lastErr
				}
			}
		}
		// 速度：和上一次看的时候比，平滑一下
		if dt := now.Sub(j.sampleAt).Seconds(); dt >= 1 {
			if v.State == "running" && !j.sampleAt.IsZero() {
				j.speed = 0.6*float64(max(v.Got-j.sampleGot, 0))/dt + 0.4*j.speed
			} else {
				j.speed = 0
			}
			j.sampleAt, j.sampleGot = now, v.Got
		}
		v.Speed = j.speed
		if !j.doneAt.IsZero() {
			v.DoneAt = j.doneAt.UnixMilli()
		}
		out = append(out, v)
	}
	return out
}

// drop 把符合的下载从列表里拿掉：正在下的停下，没下完的部分删掉，已经下完的文件保留。
func (d *downloads) drop(match func(j *dlJob) bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := len(d.jobs)
	d.jobs = slices.DeleteFunc(d.jobs, func(j *dlJob) bool {
		if !match(j) {
			return false
		}
		j.Canceled = true
		for _, f := range j.Files {
			if f.active {
				f.cancel() // 停下以后 runDownload 删掉 .lanpart
			} else if !f.Done {
				os.Remove(f.partPath())
			}
		}
		return true
	})
	if len(d.jobs) != n {
		d.saveLocked()
	}
}

// busy 判断一个项目还有没有没下完的。
func (d *downloads) busy(project string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.ContainsFunc(d.jobs, func(j *dlJob) bool { return j.Project == project && (!j.finished() || hasActive(j)) })
}

// listed 是一个项目里，下载列表上按指纹拿的那些文件。
func (d *downloads) listed(project string) map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string]bool{}
	for _, j := range d.jobs {
		if j.Project == project && j.FP != "" && (!j.Canceled || hasActive(j)) {
			out[j.FP] = true
		}
	}
	return out
}

// trimAuto 只留最近的一些自动备份的记录，免得下载列表越来越长。文件不动。
func (d *downloads) trimAuto(project string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	extra := -autoKeepDone
	done := func(j *dlJob) bool { return j.Project == project && j.Auto && j.finished() && !hasActive(j) }
	for _, j := range d.jobs {
		if done(j) {
			extra++
		}
	}
	if extra <= 0 {
		return
	}
	d.jobs = slices.DeleteFunc(d.jobs, func(j *dlJob) bool { // 旧的在前
		if extra > 0 && done(j) {
			extra--
			return true
		}
		return false
	})
	d.saveLocked()
}

// cancelDownload 取消一项下载：删掉没下完的部分，已经下完的文件保留。
func (a *App) cancelDownload(id string) error {
	d := a.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	j := d.find(id)
	if j == nil {
		return errors.New("没有这项备份")
	}
	j.Canceled = true
	for _, f := range j.Files {
		if f.active {
			f.cancel() // 正在下的，停下以后 runDownload 删掉 .lanpart
		} else if !f.Done {
			os.Remove(f.partPath())
		}
	}
	d.saveLocked()
	if pj := a.project(j.Project); pj != nil && j.Auto {
		pj.auto.setSkip(j.FP, true) // 不想要的，以后也不自动下
	}
	log.Printf("取消了从 %s 下载 %s", j.PeerName, j.Name)
	return nil
}

// retryDownload 让失败的文件重新下载，整个任务停下的原因也清掉。
func (a *App) retryDownload(id string) error {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	d := a.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	j := d.find(id)
	if j == nil {
		return errors.New("没有这项备份")
	}
	pj := a.project(j.Project)
	if pj == nil || !j.inRoot(pj.config().ShareDir) {
		return errors.New(movedBackupMessage)
	}
	if j.removing || hasActive(j) || !j.finished() {
		return errors.New("任务仍在处理中，请稍后重试")
	}
	taken := d.takenPathsLocked()
	for _, f := range j.Files {
		if !f.Done && taken[strings.ToLower(f.Local)] {
			return errors.New("同名文件正在备份，请等待当前任务结束")
		}
	}
	j.Err, j.Canceled = "", false
	for _, f := range j.Files {
		if !f.Done {
			f.Err, f.fails, f.retryAt, f.lastErr = "", 0, time.Time{}, ""
		}
	}
	j.doneAt = time.Time{}
	d.saveLocked()
	d.kick()
	return nil
}

// revealDownload 在访达或资源管理器里显示下载到的东西。只接受下载列表里记着的路径。
func (a *App) revealDownload(id string) error {
	d := a.dl
	d.mu.Lock()
	j := d.find(id)
	var target string
	if j != nil {
		target = j.Local
		if !j.Dir && len(j.Files) == 1 {
			target = j.Files[0].Local // 下载期间同名的话改过名
		}
	}
	d.mu.Unlock()
	if j == nil {
		return errors.New("没有这项备份")
	}
	if _, err := os.Stat(target); err != nil {
		target = filepath.Dir(target) // 还没下完，显示存放的文件夹
		if _, err := os.Stat(target); err != nil {
			return errors.New("文件已经不在了")
		}
	}
	return platform.Reveal(target)
}

// clearDownloads 只清理确认过的已结束任务及其专属断点，保留已落盘的副本。
func (a *App) clearDownloads(ids ...string) {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	d := a.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	keep := d.jobs[:0]
	for _, j := range d.jobs {
		if j.removing || !j.finished() || hasActive(j) || (len(selected) > 0 && !selected[j.ID]) {
			keep = append(keep, j)
		} else if c, ok := a.projectConfig(j.Project); ok && j.inRoot(c.ShareDir) {
			for _, f := range j.Files {
				if !f.Done && f.PartID != "" {
					os.Remove(f.partPath())
				}
			}
		}
	}
	d.jobs = keep
	d.saveLocked()
}

func hasActive(j *dlJob) bool {
	for _, f := range j.Files {
		if f.active {
			return true
		}
	}
	return false
}

// trashPath 把文件或文件夹移到废纸篓（Windows 是回收站）。测试里换掉，免得往真的废纸篓里放东西。
var trashPath = platform.Trash

// deleteDownload 把一项下载拿到的东西移到废纸篓，再从列表里拿掉，省得用户去"备份"里自己找着删。
// 文件夹里只有这项下载的文件时整个文件夹一起移走；还有别的东西（再拿一次时另存的、用户自己放的）时只移走这项下载的文件。
// 没下完的部分直接删掉。只动"备份"里的东西；还在下的要先取消。
func (a *App) deleteDownload(id string) error {
	d := a.dl
	d.mu.Lock()
	j := d.find(id)
	if j == nil {
		d.mu.Unlock()
		return errors.New("没有这项备份")
	}
	if j.removing || !j.finished() || hasActive(j) {
		d.mu.Unlock()
		return errors.New("请先取消正在进行的备份，再移除记录")
	}
	j.removing = true
	defer func() {
		d.mu.Lock()
		j.removing = false
		d.mu.Unlock()
	}()
	isDir, local, project, fp, auto := j.Dir, j.Local, j.Project, j.FP, j.Auto
	var done, parts []string
	sums := map[string]string{}
	for _, f := range j.Files {
		if f.Done {
			if f.Digest != "" {
				done = append(done, f.Local)
				sums[f.Local] = f.Digest
			}
		} else if f.PartID != "" {
			// 旧版任务可能共享断点，清记录时不删除无法确认归属的临时文件。
			parts = append(parts, f.partPath())
		}
	}
	d.mu.Unlock()

	c, _ := a.projectConfig(project)
	root := filepath.Join(c.ShareDir, store.BackupDirName)
	if !j.inRoot(c.ShareDir) {
		parts = nil // 换目录后只允许清旧记录，不再动旧位置上的断点。
	}
	paths := append(slices.Clone(done), parts...)
	if len(paths) > 0 && (!isDir || local != root) {
		paths = append(paths, local)
	}
	for _, p := range paths {
		if rel, err := filepath.Rel(root, p); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("文件不在当前备份目录，已保留原件。请检查原位置 %s", p)
		}
	}
	for _, p := range done {
		if err := checkBeforeTrash(p, sums[p]); err != nil {
			return err
		}
	}
	for _, p := range parts {
		os.Remove(p)
	}
	targets := done
	if isDir && local != root && len(done) > 0 && onlyFiles(local, done) {
		targets = []string{local}
	}
	for _, p := range targets {
		if !fileExists(p) {
			continue // 已经自己删掉了
		}
		if err := trashPath(p); err != nil {
			return fmt.Errorf("%s 没能移到%s：%v", filepath.Base(p), platform.TrashName, err)
		}
	}
	if isDir {
		// 只移走了一部分时，空下来的子文件夹（还有这项下载的文件夹本身）删掉
		for _, p := range done {
			for dir := filepath.Dir(p); dir != root && (dir == local || strings.HasPrefix(dir, local+string(filepath.Separator))); dir = filepath.Dir(dir) {
				if os.Remove(dir) != nil {
					break
				}
			}
		}
	}

	d.mu.Lock()
	for i, x := range d.jobs {
		if x == j {
			d.jobs = append(d.jobs[:i], d.jobs[i+1:]...)
			break
		}
	}
	d.saveLocked()
	d.mu.Unlock()
	if len(done) > 0 {
		log.Printf("已处理 %s 的备份记录，移除 %d 个备份文件", local, len(done))
	} else {
		log.Printf("已移除 %s 的备份记录，保留已有文件", local)
	}
	if pj := a.project(project); pj != nil {
		if auto && len(done) > 0 {
			pj.auto.setSkip(fp, true) // 自己删掉的，不再自动下
		}
		go pj.rescan() // 删掉的视频马上从列表里消失，备份按钮也变回来
	}
	return nil
}

// onlyFiles 判断文件夹里是不是只有这些文件（忽略 .DS_Store 和 Thumbs.db）。
func onlyFiles(dir string, files []string) bool {
	want := map[string]bool{}
	for _, f := range files {
		want[f] = true
	}
	only := true
	filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			only = false
			return filepath.SkipAll
		case e.IsDir() || e.Name() == ".DS_Store" || e.Name() == "Thumbs.db":
			return nil
		case !want[p]:
			only = false
			return filepath.SkipAll
		}
		return nil
	})
	return only
}

// ---- 本机网页用的接口 ----

// apiPeerFiles 浏览同事共享文件夹里的一层。网页不能直接访问同事的 /peer/，由程序代为去要。
func (pj *Project) apiPeerFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := pj.listPeerFiles(r.Context(), q.Get("peer"), q.Get("path"), false)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, list)
}

func (pj *Project) apiStartDownloads(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Peer  string
		Paths []string
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	if err := pj.startDownloads(body.Peer, body.Paths); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// apiDownloadAction：取消、重试、在访达或资源管理器里显示、删除（移到废纸篓）。
func (a *App) apiDownloadAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var err error
	switch r.PathValue("action") {
	case "cancel":
		err = a.cancelDownload(id)
	case "retry":
		err = a.retryDownload(id)
	case "reveal":
		err = a.revealDownload(id)
	case "delete":
		err = a.deleteDownload(id)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) apiClearDownloads(w http.ResponseWriter, r *http.Request) {
	var body struct{ IDs []string }
	if err := readJSON(r, &body); err != nil || len(body.IDs) == 0 {
		httpErr(w, errors.New("请重新打开备份列表并确认要清除的记录"), http.StatusBadRequest)
		return
	}
	a.clearDownloads(body.IDs...)
	writeJSON(w, map[string]bool{"ok": true})
}

// apiOpenBackup 打开"备份"文件夹。
func (pj *Project) apiOpenBackup(w http.ResponseWriter, r *http.Request) {
	dir, err := pj.backupRoot()
	if err == nil {
		err = platform.OpenFolder(dir)
	}
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// apiOpenShare 打开"分享"文件夹，告诉用户要给同事看的东西放在哪。
func (pj *Project) apiOpenShare(w http.ResponseWriter, r *http.Request) {
	if pj.getStore() == nil {
		httpErr(w, errors.New("共享文件夹打不开"), http.StatusBadRequest)
		return
	}
	if err := platform.OpenFolder(filepath.Join(pj.config().ShareDir, store.OutDirName)); err != nil {
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
