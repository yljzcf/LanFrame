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
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 从同事电脑上备份文件：同事开放的是共享文件夹（见 share_files.go），这边由程序在后台传到自己共享文件夹的
// “备份/来源/”里，网页关了也继续；断网、对方离线、程序重启后都从断点接着传。
// 拿来的媒体是原主人文件的备份（见 backups.go），原主人不在时同事也能从这里看。

const (
	partExt     = ".lanpart" // 没传完的文件
	maxParallel = 2          // 同时传的文件数
	maxFails    = 10         // 连续失败这么多次（约 6 分钟）就不再自动重试，等用户点“重试”
)

// 测试里会改短
var (
	stallTimeout = 30 * time.Second // 这么久没收到数据就断开重试
	retryBase    = 5 * time.Second  // 第一次重试前等的时间，之后每次翻倍，最长 1 分钟
	goneAfter    = 30 * time.Second // 连续这么久都拿不到，才算真的没了：对方刚打开程序时，列表和项目都要过一会儿才全
	checkingFrom = time.Second      // 核对内容超过这么久才显示出来，一批小文件时状态不会来回闪
)

type dlFile struct {
	Path   string   `json:"path"`  // 对方共享文件夹里的相对路径
	Local  string   `json:"local"` // 存到本机的完整路径
	Size   int64    `json:"size"`
	MTime  int64    `json:"mtime"`
	FP     string   `json:"fp,omitempty"`     // 排队时对方报的指纹，用来认出重复的
	Origin string   `json:"origin,omitempty"` // 转手的备份本来是谁的（设备 ID）；对方自己的不写
	Alike  []string `json:"alike,omitempty"`  // 本机已有、大小一样但时间不一样的文件，轮到时先核对内容，一样就不传了
	PartID string   `json:"partID,omitempty"` // 临时文件的编号
	Digest string   `json:"sha256,omitempty"` // 写下这个文件时的完整内容
	Wrote  bool     `json:"wrote,omitempty"`  // 本次任务写下的，不是复用已有的。移走备份时只动这些
	Done   bool     `json:"done,omitempty"`
	Err    string   `json:"err,omitempty"` // 没备份成功的原因，比如对方已经删了

	// 下面的只在运行时用，由 downloads.mu 保护
	got      int64 // 已经收到的字节数
	leftover bool  // 上次运行留下的，断点和目标文件都可能已经在硬盘上
	started  bool  // 这次运行里建过临时文件
	active   bool
	checkAt  time.Time // 从什么时候开始核对内容，没在核对时是零
	cancel   context.CancelFunc
	fails    int
	retryAt  time.Time
	retryWhy string // 上一次为什么没成功
}

// 同一目标路径可能先后属于多个任务。临时文件跟着本次传输走，不跟着文件名走。
func (f *dlFile) partPath() string {
	return filepath.Join(filepath.Dir(f.Local), partName(f.PartID))
}

func partName(id string) string { return ".lan-" + filepath.Base(id) + partExt }

func (f *dlFile) ended() bool { return f.Done || f.Err != "" }

// kept 是没成功的文件传好、留着的部分，重试时接着传。全部收到了却没核对成的不算，不能显示成已经传完。
func (f *dlFile) kept() int64 {
	if f.got < f.Size {
		return f.got
	}
	return 0
}

// use 直接用本机已有的一份，不用传。
func (f *dlFile) use(local string) {
	f.Local, f.Done, f.Alike, f.got = local, true, nil, f.Size
}

type dlJob struct {
	ID       string    `json:"id"`
	Project  string    `json:"project"` // 从哪个项目里拿的，存到这个项目的“备份”里
	Peer     string    `json:"peer"`
	PeerName string    `json:"peerName"`
	Name     string    `json:"name"`  // 存到本机的名字
	Local    string    `json:"local"` // 存到本机的文件或文件夹（“备份/来源/…”）
	Dir      bool      `json:"dir,omitempty"`
	Files    []*dlFile `json:"files,omitempty"`
	Listed   bool      `json:"listed,omitempty"`  // 文件太多，清单另存，见 backup_jobs_store.go
	Skipped  []string  `json:"skipped,omitempty"` // 对方读不了的子文件夹，没有备份
	Created  int64     `json:"created"`
	DoneAt   int64     `json:"doneAt,omitempty"` // 结束的时间，成功、失败都算；自己取消的不算
	Canceled bool      `json:"canceled,omitempty"`
	// 列表上点“备份”建的任务：按指纹拿，原主人（Peer）不在时，从在线的、存着备份的同事那里拿
	FP   string `json:"fp,omitempty"`
	Auto bool   `json:"auto,omitempty"` // 自动备份的，见 backup_auto.go
	// 自己误删的文件，从同事的备份里拿回来，存回“分享”，见 backup_gone.go。Peer 是自己
	Restore bool   `json:"restore,omitempty"`
	Err     string `json:"err,omitempty"`   // 整个任务停下的原因，比如对方不在项目里了、本机磁盘满了
	Stuck   bool   `json:"stuck,omitempty"` // 停下是因为本机存不下，见 autoStuck

	// 下面的只在运行时用，由 downloads.mu 保护
	active    int    // 正在传、正在核对的文件数
	next      int    // 前面这么多个文件都结束了，从这里往后看，见 finished
	sum       *tally // 结束以后各个数不再变，不用每次重新数
	changed   bool   // 有还没存的变化
	removing  bool   // 移走前正在核对内容，期间不能重试或重复清理
	dropped   bool   // 已经从列表里拿掉，停下以后把断点删了
	away      bool   // 现在没地方拿，见 waitLocked
	goneSince time.Time
	fails     int       // 连着这么多次连不上对方。换哪个文件都一样，所以整个任务一起等，见 missLocked
	retryAt   time.Time // 这之前不开始传新的文件
	retryWhy  string
	waitWhy   string  // 不算失败，只是现在不行，比如本机的移动硬盘拔掉了
	speed     float64 // 字节/秒
	sampleAt  time.Time
	sampleGot int64
}

// finished 判断一项任务是不是不会再往下走了。几万个文件时不能每次都从头数一遍，所以记着数到哪了。
func (j *dlJob) finished() bool {
	for j.next < len(j.Files) && j.Files[j.next].ended() {
		j.next++
	}
	return j.next == len(j.Files) || j.Canceled || j.Err != ""
}

// tally 是一项备份里所有文件加起来的情况。
type tally struct {
	done, saved, failed, retrying, checking int
	size, got                               int64
	reasons                                 []string // 没备份成功的和原因，最多 5 条
	retry, wait                             string
}

func (t *tally) reason(text string) {
	t.failed++
	if len(t.reasons) < 5 {
		t.reasons = append(t.reasons, text)
	}
}

func (t *tally) retryIn(why string, fails int) {
	if fails > 0 {
		t.retrying++
		t.retry = cmp.Or(t.retry, fmt.Sprintf("%s。稍后自动重试（第 %d 次，共 %d 次）", why, fails, maxFails))
	}
}

func (j *dlJob) tallyLocked() *tally {
	if j.sum != nil {
		return j.sum
	}
	t := &tally{}
	for _, dir := range j.Skipped {
		t.reason(fmt.Sprintf("对方的「%s」文件夹读不了，没有备份", path.Base(dir)))
	}
	if !j.finished() && j.active == 0 {
		t.wait = j.waitWhy
		t.retryIn(j.retryWhy, j.fails)
	}
	for _, f := range j.Files {
		t.size += f.Size
		switch {
		case f.Done:
			t.done++
			t.got += f.Size
			if f.Wrote {
				t.saved++
			}
		case f.Err != "":
			if j.Dir {
				t.reason(f.Path + "：" + f.Err)
			} else {
				t.reason(f.Err)
			}
			t.got += f.kept()
		case j.Err != "": // 整个任务停下了，没传完的都算没成功，原因写在 Err 里
			t.failed++
			t.got += f.kept()
		default:
			t.got += f.got
			if !f.active {
				t.retryIn(f.retryWhy, f.fails)
			} else if !f.checkAt.IsZero() && time.Since(f.checkAt) >= checkingFrom {
				t.checking++
			}
		}
	}
	if j.finished() && j.active == 0 {
		j.sum = t
	}
	return t
}

// stateLocked 是一项备份现在的状态。wait 是现在拿不到的原因，low 是磁盘快满了、自动备份停着。
func (j *dlJob) stateLocked(t *tally, wait string, low bool) string {
	switch {
	case j.removing:
		return "removing"
	case j.Canceled:
		return "canceled"
	case j.active > 0 && t.checking == j.active:
		return "checking"
	case j.active > 0:
		return "running"
	case j.Err != "":
		return "failed"
	case j.finished():
		switch {
		case t.failed == 0:
			return "done"
		case t.done > 0:
			return "partial"
		}
		return "failed"
	case low:
		return "nospace"
	case wait != "" || t.wait != "":
		return "waiting"
	case t.retrying > 0:
		return "retrying"
	}
	return "queued"
}

// dlView 是给网页看的一项备份。
type dlView struct {
	ID       string   `json:"id"`
	FP       string   `json:"fp,omitempty"` // 列表上点“备份”的任务才有
	Project  string   `json:"project"`
	Auto     bool     `json:"auto,omitempty"`
	Restore  bool     `json:"restore,omitempty"` // 从同事的备份里恢复自己的文件
	Peer     string   `json:"peer"`              // 来源的设备 ID，重名时网页靠它带上设备码
	PeerName string   `json:"peerName"`
	Name     string   `json:"name"`
	Dir      bool     `json:"dir"`
	State    string   `json:"state"`          // queued running checking waiting nospace retrying removing done partial failed canceled
	Err      string   `json:"err,omitempty"`  // 失败的、正在重试的原因
	Wait     string   `json:"wait,omitempty"` // 在等什么，比如“在等 小王 上线”
	Files    int      `json:"files"`
	Saved    int      `json:"saved"` // 本次新写下的文件数，复用已有的不算
	Location string   `json:"location"`
	Done     int      `json:"done"`
	FailedN  int      `json:"failedN,omitempty"` // 没备份成功的文件数，读不了的子文件夹每个算一个
	Failed   []string `json:"failed,omitempty"`  // 是哪些、为什么，最多 5 条；只有一个文件的写在 Err 里
	Size     int64    `json:"size"`
	Got      int64    `json:"got"`
	Speed    float64  `json:"speed"`
	Created  int64    `json:"created"`
	DoneAt   int64    `json:"doneAt,omitempty"`
}

// downloadsView 是给网页看的备份列表，最新的在前面。
func (a *App) downloadsView() []dlView {
	type source struct {
		pj    *Project
		peers []Peer
		low   bool
	}
	projects := map[string]source{}
	for _, pj := range a.active() {
		projects[pj.id] = source{pj, pj.peers(), pj.auto.lowDisk()}
	}
	d := a.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	out := []dlView{}
	for i := len(d.jobs) - 1; i >= 0; i-- {
		j := d.jobs[i]
		from, ok := projects[j.Project]
		if !ok {
			continue
		}
		t := j.tallyLocked()
		var src supply
		if !j.finished() {
			src = from.pj.sourceOf(j, from.peers)
		}
		v := dlView{
			ID: j.ID, FP: j.FP, Auto: j.Auto, Restore: j.Restore, Project: j.Project, Peer: j.Peer, PeerName: j.PeerName, Name: j.Name, Dir: j.Dir,
			Files: len(j.Files), Saved: t.saved, Location: j.Local, Done: t.done, FailedN: t.failed,
			Size: t.size, Got: t.got, Created: j.Created, DoneAt: j.DoneAt,
		}
		if !j.Dir && len(j.Files) == 1 {
			v.Location = j.Files[0].Local
			v.Name = filepath.Base(v.Location)
		}
		v.State = j.stateLocked(t, src.wait, j.Auto && from.low)
		switch v.State {
		case "retrying":
			v.Err = t.retry
		case "waiting":
			v.Wait = cmp.Or(src.wait, t.wait)
		case "failed", "partial":
			v.Err = j.Err
			if j.Dir {
				v.Failed = t.reasons
			} else if v.Err == "" && len(t.reasons) > 0 {
				v.Err = t.reasons[0]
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
		if v.State == "running" {
			v.Speed = j.speed
		}
		out = append(out, v)
	}
	return out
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

func (d *downloads) setGot(f *dlFile, n int64) {
	d.mu.Lock()
	f.got = n
	d.mu.Unlock()
}

// checking 记下一个文件开始核对内容，返回的函数在核对完时调用。
func (d *downloads) checking(f *dlFile) func() {
	set := func(at time.Time) {
		d.mu.Lock()
		f.checkAt = at
		d.mu.Unlock()
	}
	set(time.Now())
	return func() { set(time.Time{}) }
}

// ---- 从谁那里拿 ----

// supply 是一项备份现在能从谁那里拿。拿不到时 wait 是在等什么；gone 不为空表示一直这样的话，等下去也没用。
type supply struct{ id, name, addr, wait, gone string }

func supplyFrom(p *Peer) supply { return supply{id: p.ID, name: p.Name, addr: p.Addr} }

func hasFile(p *Peer, fp string) bool {
	return slices.ContainsFunc(p.Videos, func(v *media.VideoEntry) bool { return v.FP == fp && !v.Missing })
}

// sourceOf 找一项备份这次从哪里拿：一般就是对方；按指纹拿的先找原主人，再找在线的、存着这个文件（包括备份）的同事，
// 上一次没成功的话换下一个人。
func (pj *Project) sourceOf(j *dlJob, peers []Peer) supply {
	if pj.getStore() == nil {
		if pj.shareError() == "" {
			return supply{wait: "正在打开共享文件夹，稍等"}
		}
		return supply{wait: "共享文件夹打不开，恢复后接着备份"}
	}
	var owner *Peer
	var ready, away []*Peer // 存着这个文件的：在线的（原主人在最前）、不在线的
	busy := ""              // 存着它、但刚打开程序还在整理文件的人：现在按指纹去要，他会说没有
	for i := range peers {
		p := &peers[i]
		has := j.FP == "" || hasFile(p, j.FP)
		if j.FP != "" && has && p.Online && p.Scanning {
			busy, has = p.Name, false
		}
		switch {
		case p.ID == j.Peer:
			owner = p
			if has && p.Online && p.Files {
				ready = slices.Insert(ready, 0, p)
			}
		case j.FP == "" || !has || !p.Files:
		case p.Online:
			ready = append(ready, p)
		default:
			away = append(away, p)
		}
	}
	if len(ready) > 0 {
		fails := 0
		if j.FP != "" && len(j.Files) == 1 {
			fails = j.fails + j.Files[0].fails
		}
		return supplyFrom(ready[fails%len(ready)])
	}
	if busy != "" {
		return supply{wait: busy + " 正在整理文件，稍等"}
	}
	return pj.waitFor(j, owner, away)
}

// waitFor 说明一项备份现在为什么拿不到。owner 是原主人，没见过时是 nil；away 是存着这个文件、但不在线的同事。
func (pj *Project) waitFor(j *dlJob, owner *Peer, away []*Peer) supply {
	name := pj.showName(j.Peer, j.PeerName)
	var names []string
	if j.Restore { // 原主人就是自己，只看存着备份的同事
		if len(away) == 0 {
			return supply{wait: "正在确认还有谁存着这个文件", gone: "同事那里已经没有这个文件的备份了"}
		}
	} else if owner != nil && owner.Online {
		switch {
		case owner.Scanning || j.FP != "" && owner.Videos == nil:
			return supply{wait: name + " 正在整理文件，稍等"}
		case !owner.Files:
			return supply{wait: name + " 的共享文件夹暂时打不开"}
		case len(away) == 0:
			return supply{
				wait: "正在确认 " + name + " 那边还有没有这个文件",
				gone: fmt.Sprintf("「%s」已经被替换或删除，请在左侧选最新的文件重新备份", path.Base(j.Files[0].Path)),
			}
		}
	} else {
		names = append(names, name)
		if d := pj.app.peers.device(j.Peer); d.Online && len(away) == 0 { // 他的程序开着，却不在这个项目的成员里
			switch {
			case d.Version != "" && d.Proto != protocol:
				return supply{wait: name + " 的程序版本不一样，两边都更新到最新版以后接着备份"}
			case pj.left(j.Peer):
				return supply{wait: "正在确认 " + name + " 还在不在这个项目里", gone: "对方已经不在这个项目里了"}
			}
		}
	}
	for _, p := range away {
		names = append(names, pj.showName(p.ID, p.Name))
	}
	return supply{wait: "在等 " + strings.Join(names, " 或 ") + " 上线"}
}

// left 判断对方是不是已经不在这个项目里了：最近一次握手没有这个项目的通行证。
func (pj *Project) left(id string) bool {
	ps := pj.app.peers
	return ps.link(id) != nil && ps.token(id, pj.id) == ""
}

// device 是见过的一台电脑，没见过时是空的。
func (ps *Peers) device(id string) Device {
	for _, d := range ps.Snapshot() {
		if d.ID == id {
			return d
		}
	}
	return Device{}
}

// showName 是提示里用的名字：现在的用户名，和别的人重名时带上设备码前四位，和网页上的 personName 一样。
func (pj *Project) showName(id, name string) string {
	mine := pj.app.config().Nickname
	pj.members.mu.Lock()
	defer pj.members.mu.Unlock()
	if k := pj.members.known[id]; k.Name != "" {
		name = k.Name
	}
	same := name == mine
	for other, k := range pj.members.known {
		same = same || other != id && k.Name == name
	}
	if same {
		name += "（" + store.DeviceCode(id)[:4] + "）"
	}
	return name
}

// ---- 安排 ----

// downloadLoop 不停地把排队的文件交给传输，同时最多 maxParallel 个。
func (a *App) downloadLoop() {
	go a.saveLoop()
	for {
		a.dl.retryLoad(a.config().Projects)
		a.scheduleDownloads()
		select {
		case <-a.dl.kickCh:
		case <-time.After(time.Second):
		}
	}
}

// scheduleDownloads 安排能开始的传输：用户点的在前；自动备份的只在没有别的在传时才开始，一次一个。
func (a *App) scheduleDownloads() {
	d := a.dl
	projects, peers := map[string]*Project{}, map[string][]Peer{}
	for _, pj := range a.active() {
		projects[pj.id], peers[pj.id] = pj, pj.peers()
	}
	d.mu.Lock()
	for _, pj := range projects {
		d.resumeLocked(pj)
	}
	var hopeless []*dlJob
	for _, auto := range []bool{false, true} {
		for _, j := range d.jobs {
			pj := projects[j.Project]
			if j.Auto != auto || pj == nil || j.finished() || auto && pj.auto.lowDisk() {
				continue
			}
			if src := pj.sourceOf(j, peers[pj.id]); src.addr != "" {
				pj.startLocked(j, src)
			} else if j.waitLocked(src.gone) {
				hopeless = append(hopeless, j)
			}
		}
	}
	parts := d.giveUpLocked(hopeless)
	d.mu.Unlock()
	for _, p := range parts {
		os.Remove(p)
	}
	if len(hopeless) > 0 {
		d.save()
	}
}

// startLocked 从 src 那里开始传一项备份里轮到的文件。
func (pj *Project) startLocked(j *dlJob, src supply) {
	d, now, limit := pj.app.dl, time.Now(), maxParallel
	if j.Auto {
		limit = 1
	}
	j.away, j.goneSince = false, time.Time{}
	if now.Before(j.retryAt) {
		return
	}
	for _, f := range j.Files[j.next:] {
		if d.active >= limit {
			return
		}
		if f.ended() || f.active || now.Before(f.retryAt) {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		f.active, f.cancel = true, cancel
		d.active++
		j.active++
		d.bg.Go(func() { pj.runDownload(ctx, j, f, src) })
	}
}

// waitLocked 在一项备份现在没地方拿时调用。why 是等下去也没用的原因，在等人上线之类的是空的。
// 连续 goneAfter 都是这样就不再等了，原因记在 Err 里，返回 true。
func (j *dlJob) waitLocked(why string) bool {
	if !j.away && j.active == 0 { // 以前没成功的次数不算了，来源一回来就马上接着传
		j.away = true
		j.freshLocked()
	}
	switch {
	case why == "":
		j.goneSince = time.Time{}
	case j.goneSince.IsZero():
		j.goneSince = time.Now()
	case j.active == 0 && time.Since(j.goneSince) >= goneAfter:
		j.Err, j.goneSince = why, time.Time{}
		return true
	}
	return false
}

// freshLocked 把以前没成功的次数清掉，马上就能再试。
func (j *dlJob) freshLocked() {
	j.fails, j.retryAt, j.retryWhy, j.waitWhy = 0, time.Time{}, "", ""
	for _, f := range j.Files {
		f.fails, f.retryAt, f.retryWhy = 0, time.Time{}, ""
	}
}

// missLocked 记下一次没连上对方。整个任务一起等，不能换下一个文件马上再试：几千个小文件时，
// 他一退出，几秒里就会去连几万次。
func (j *dlJob) missLocked(why string) {
	if time.Now().Before(j.retryAt) {
		return // 同时在传的另一个也没连上，只算一次
	}
	j.fails++
	j.retryWhy, j.retryAt = why, time.Now().Add(backoff(j.fails))
	if j.fails >= maxFails {
		j.Err = giveUpText(why)
	}
	log.Printf("备份 %s 时没连上 %s（第 %d 次）：%s", j.Name, j.PeerName, j.fails, why)
}

// holdLocked：现在不行，但不算失败，过一会儿再试。
func (j *dlJob) holdLocked(why string) {
	j.waitWhy, j.retryAt = why, time.Now().Add(retryBase)
}

// backoff 是连续没成功 fails 次以后，隔多久再试。
func backoff(fails int) time.Duration { return min(retryBase<<(fails-1), time.Minute) }

func giveUpText(why string) string {
	return fmt.Sprintf("试了 %d 次都没成功：%s", maxFails, why)
}

// giveUpLocked 收拾等不到的备份：用户点的留在列表里，写着原因；自动备份的撤掉，让新导出的那份排进来。
// 返回要删的断点。
func (d *downloads) giveUpLocked(jobs []*dlJob) (parts []string) {
	for _, j := range jobs {
		log.Printf("备份 %s 不再等了：%s", j.Name, j.Err)
		if j.Auto {
			parts = append(parts, d.removeLocked(func(x *dlJob) bool { return x == j })...)
			continue
		}
		j.DoneAt = time.Now().UnixMilli()
		d.touchLocked(j)
	}
	return parts
}

// occupied 判断项目里有没有现在就能传的任务。在等同事上线的不算：一个人关了机，不能让整个项目的自动备份都停着。
func (d *downloads) occupied(pj *Project, peers []Peer) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.ContainsFunc(d.jobs, func(j *dlJob) bool {
		return j.Project == pj.id && (j.active > 0 || !j.finished() && pj.sourceOf(j, peers).addr != "")
	})
}

// unfinished 说明一个项目还有哪些备份没结束，都结束了返回空的。更换共享文件夹前要看：
// 在等同事上线的也算，它们记着的还是原来的位置。
func (pj *Project) unfinished() string {
	peers, d := pj.peers(), pj.app.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	n, first := 0, ""
	for _, j := range d.jobs {
		if j.Project != pj.id || j.finished() && j.active == 0 && !j.removing {
			continue
		}
		if n++; n > 1 {
			continue
		}
		first = "「" + j.Name + "」"
		if !j.finished() {
			if wait := pj.sourceOf(j, peers).wait; wait != "" {
				first += "，" + wait
			}
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("还有 %d 项备份没结束（%s）。点左上角“传输”取消，或者等它完成后再更换", n, first)
}

// autoStuck 判断自动备份是不是因为本机存不下停住了（没有权限、硬盘只读）。换一个文件也一样，
// 等用户处理好、点了“重试”再接着，不要一个接一个地失败。
func (d *downloads) autoStuck(project, shareDir string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.ContainsFunc(d.jobs, func(j *dlJob) bool {
		return j.Project == project && j.Auto && j.Stuck && !j.Canceled && j.inRoot(shareDir)
	})
}

// listed 是一个项目的备份列表上，自动备份不用再管的文件：正在传、排着队的，和没成功、等用户点“重试”的。
// 换共享文件夹之前留下的不算，新文件夹里还没有。
func (d *downloads) listed(project, shareDir string) map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string]bool{}
	for _, j := range d.jobs {
		if j.Project != project || j.active == 0 && (j.Canceled || !j.inRoot(shareDir)) {
			continue
		}
		for _, f := range j.Files {
			if fp := cmp.Or(j.FP, f.FP); fp != "" && !f.Done && (j.FP != "" || !f.ended()) {
				out[fp] = true
			}
		}
	}
	return out
}

// ---- 传一个文件 ----

// 没拿到一个文件的几种情况，其余的（传到一半断开、内容对不上）过一会儿再试这一个，别的文件照常传
type (
	errGone   struct{ msg string } // 对方已经没有这个文件了，别的文件照常传
	errSource struct{ err error }  // 没连上对方，或者他那边现在什么都拿不了，见 missLocked
	errLocal  struct{ err error }  // 本机的问题。没权限、磁盘满了这类的，整个任务停下等用户处理
)

func (e errGone) Error() string   { return e.msg }
func (e errSource) Error() string { return e.err.Error() }
func (e errSource) Unwrap() error { return e.err }
func (e errLocal) Error() string  { return e.err.Error() }
func (e errLocal) Unwrap() error  { return e.err }

// stopsAll 判断本机的一个错误是不是换哪个文件都一样。
// 单个文件的问题（名字太长、Windows 上正被杀毒软件扫描）照常重试，不耽误其他文件。
func stopsAll(err error) bool {
	return diskFull(err) || readOnlyDisk(err) || errors.Is(err, fs.ErrPermission)
}

const goneText = "对方已经没有这个文件了"

// refusedText 是对方拒绝时说的原因。
func refusedText(body io.Reader) string {
	msg, _ := io.ReadAll(io.LimitReader(body, 1024))
	if m := strings.TrimSpace(string(msg)); hasChinese(m) {
		return m
	}
	return "对方拒绝了这次请求"
}

// runDownload 在后台拿一个文件，拿完了收尾：记下结果，整个任务结束时保存、扫描，自动备份的接着下一个。
func (pj *Project) runDownload(ctx context.Context, j *dlJob, f *dlFile, src supply) {
	progressed, err := pj.obtain(ctx, j, f, src)
	noShare := errors.As(err, new(errLocal)) && pj.checkShare() != nil // 不是存不下，是移动硬盘拔掉了之类的
	d := pj.app.dl
	d.mu.Lock()
	f.active, f.cancel = false, nil
	d.active--
	j.active--
	if noShare && !j.Canceled {
		j.holdLocked("共享文件夹不见了，可能被移动、改名，或者移动硬盘没接上。恢复后接着备份")
	} else {
		j.resultLocked(f, src, progressed, err)
	}
	over := !j.Canceled && j.active == 0 && j.finished()
	if over {
		j.DoneAt = time.Now().UnixMilli()
		log.Printf("从 %s 备份 %s 结束了", j.PeerName, j.Local)
	}
	d.touchLocked(j)
	dropped, auto := j.dropped, j.Auto
	d.mu.Unlock()
	if dropped {
		os.Remove(f.partPath())
	}
	d.kick()
	if !over {
		return
	}
	if !auto { // 自动备份的由 saveLoop 两秒写一次，见 backup_jobs_store.go
		d.save()
		pj.flushBackups()
	} else if err == nil && pj.autoBackup() {
		return // 接着备份下一个，全部备份完再扫描。没成功的等定时检查，免得一个接一个地失败
	}
	pj.rescanSoon() // 列表里的按钮不用等 5 秒就变成对勾
}

// resultLocked 记下拿一个文件的结果：成了、对方没有了、过一会儿再试，还是整个任务停下。
func (j *dlJob) resultLocked(f *dlFile, src supply, progressed bool, err error) {
	var gone errGone
	var local errLocal
	j.waitWhy = ""
	if !errors.As(err, new(errSource)) {
		j.fails, j.retryWhy = 0, "" // 连上了，成没成是这一个文件的事
	}
	switch {
	case err == nil:
		f.Done, f.Err, f.fails, f.retryWhy = true, "", 0, ""
		if !j.Dir {
			j.Name, j.Local = filepath.Base(f.Local), f.Local
		}
	case j.Canceled: // 断点留着，点“重试”时接着传
	case errors.As(err, &gone) && j.FP == "": // 按指纹拿的，这台没有了还可以换一台，照常重试
		f.Err = gone.msg
	case errors.Is(err, errNotMember): // 可能是对方刚打开程序，项目还没加载完。一直不在的话 waitFor 会认出来
		j.holdLocked("正在重新连接 " + src.name)
	case errors.As(err, new(errSource)):
		j.missLocked(whyFailed(err))
	case errors.As(err, &local) && stopsAll(local.err):
		j.Err, j.Stuck = localError(filepath.Dir(f.Local), local.err).Error(), true
		log.Printf("备份 %s 停下了：%v", f.Local, local.err)
	default:
		if progressed {
			f.fails = 0 // 断之前收到了数据，说明网络是通的，只是不稳
		}
		f.fails++
		f.retryWhy, f.retryAt = whyFailed(err), time.Now().Add(backoff(f.fails))
		if f.fails >= maxFails {
			f.Err = giveUpText(f.retryWhy)
		}
		log.Printf("备份 %s 没成功（第 %d 次）：%v", f.Path, f.fails, err)
	}
}

// obtain 拿到一个文件：先看是不是其实已经有了，没有再传。progressed 表示这一次有没有收到数据。
func (pj *Project) obtain(ctx context.Context, j *dlJob, f *dlFile, src supply) (progressed bool, err error) {
	target := "/peer/file?path=" + url.QueryEscape(f.Path)
	if j.FP != "" {
		target = "/peer/video/" + j.FP
	}
	d := pj.app.dl
	local, wrote := "", false
	if st, err := os.Lstat(f.Local); err == nil && sameFile(st, f.Size, f.MTime) {
		// 上次退出前最后两秒刚写好、没来得及记下来的（见 resume）。不认出来的话，会再传一份“名字 (1)”
		local, wrote = f.Local, f.leftover
	} else if len(f.Alike) > 0 {
		if local, err = pj.findAlike(ctx, f, src, target); err != nil {
			return false, err
		}
	}
	d.mu.Lock()
	f.Alike = nil // 核对过了，以后重试不用再来一遍
	if local != "" {
		f.Wrote = wrote && !d.wroteElsewhereLocked(f)
		f.use(local)
	}
	parted := f.started || f.leftover
	d.mu.Unlock()
	if local != "" && parted {
		os.Remove(f.partPath()) // 不用再传了，以前没传完的部分是看不见的，留着白占地方
	}
	if local == "" {
		return pj.fetchFile(ctx, j, f, src, target)
	}
	if wrote {
		pj.videos.Written(local)
	}
	pj.noteBackup(j, f, src.id, local)
	return false, nil
}

// wroteElsewhereLocked 判断这个位置上的文件是不是别的任务写下的。
func (d *downloads) wroteElsewhereLocked(f *dlFile) bool {
	return slices.ContainsFunc(d.jobs, func(j *dlJob) bool {
		return slices.ContainsFunc(j.Files, func(x *dlFile) bool { return x != f && x.Wrote && x.Local == f.Local })
	})
}

// fetchFile 把一个文件传到独立的 .lanpart，传完核对内容、改回原名。
// 已经有 .lanpart 时从断点接着传；对方的文件改过的话（If-Range 对不上）对方会返回整个文件，从头传。
func (pj *Project) fetchFile(ctx context.Context, j *dlJob, f *dlFile, src supply, target string) (progressed bool, err error) {
	d := pj.app.dl
	part := f.partPath()
	if err := pj.makeBackupDir(filepath.Dir(part)); err != nil {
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
		if j.FP == "" { // 按指纹拿的不看时间：换一个人接着传时，他那份的修改时间可能差一点，内容是一样的
			header.Set("If-Range", time.UnixMilli(f.MTime).UTC().Format(http.TimeFormat))
		}
	}
	resp, err := pj.peerDo(ctx, pj.app.stream, src.id, src.addr, target, header)
	if err != nil {
		return false, errSource{err}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		var start, end, total int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil || start != off || total != f.Size {
			os.Remove(part)
			return false, errors.New("续传的位置对不上，要从头再传一次")
		}
	case http.StatusOK:
		// 没要续传，或者对方的文件改过了，从头传。按指纹拿的大小不一样就不用传了：指纹里包着大小，传回来也对不上
		off = 0
		if j.FP != "" && resp.ContentLength >= 0 && resp.ContentLength != f.Size {
			return false, errors.New("对方刚换了这个文件")
		}
	case http.StatusRequestedRangeNotSatisfiable:
		// 文件没改过（If-Range 对上了），.lanpart 已经是完整的，只差核对和改名
		if off != f.Size {
			os.Remove(part)
			return false, errors.New("续传的位置对不上，要从头再传一次")
		}
		return false, pj.verifyDownload(ctx, j, f, src, target)
	case http.StatusNotFound:
		return false, errGone{goneText}
	case http.StatusServiceUnavailable: // 他的共享文件夹打不开
		return false, errSource{errors.New(refusedText(resp.Body))}
	default:
		log.Printf("同事对 %s 返回 %d", f.Path, resp.StatusCode)
		return false, errors.New(refusedText(resp.Body))
	}

	out, err := openPart(part, off)
	if err != nil {
		return false, errLocal{err}
	}
	if resp.StatusCode == http.StatusOK && j.FP == "" { // 断点已经清空了，以后里面都是这一份的内容
		d.follow(j, f, resp)
	}
	progressed, err = d.receive(f, out, stallReader{ctx, cancel, resp.Body}, off)
	if cerr := out.Close(); err == nil && cerr != nil {
		err = errLocal{cerr}
	}
	if err != nil {
		return progressed, err
	}
	return false, pj.verifyDownload(ctx, j, f, src, target)
}

// openPart 打开断点文件，从 off 接着写；off 是 0 时清空。
func openPart(part string, off int64) (*os.File, error) {
	flag := os.O_WRONLY | os.O_CREATE
	if off == 0 {
		flag |= os.O_TRUNC
	}
	out, err := os.OpenFile(part, flag, 0o644)
	if err != nil {
		return nil, err
	}
	if _, err := out.Seek(off, io.SeekStart); err != nil {
		out.Close()
		return nil, err
	}
	return out, nil
}

// receive 把收到的内容写进断点文件，got 是已经有的字节数。progressed 表示这次有没有收到数据。
func (d *downloads) receive(f *dlFile, out io.Writer, body io.Reader, got int64) (progressed bool, err error) {
	body = io.LimitReader(body, f.Size-got+1)
	d.mu.Lock()
	f.started, f.got = true, got
	d.mu.Unlock()
	buf := make([]byte, 1<<20)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return progressed, errLocal{err}
			}
			got += int64(n)
			progressed = true
			d.setGot(f, got)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return progressed, err
		}
	}
	if got != f.Size {
		log.Printf("%s 收到 %d 字节，应该是 %d 字节", f.Path, got, f.Size)
		return progressed, io.ErrUnexpectedEOF
	}
	return progressed, nil
}

// follow 跟着对方现在的文件走：排队以后他改过、又导出过一次的话，大小和时间都变了。马上记下来，
// 传到一半断了才能接着这一份传，进度也才对得上。
func (d *downloads) follow(j *dlJob, f *dlFile, resp *http.Response) {
	size, mtime := f.Size, f.MTime
	if resp.ContentLength >= 0 {
		size = resp.ContentLength
	}
	if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil && t.Unix() != time.UnixMilli(mtime).Unix() {
		mtime = t.UnixMilli()
	}
	if size == f.Size && mtime == f.MTime {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	f.Size, f.MTime, f.FP = size, mtime, ""
	d.touchLocked(j)
}

var markDownloaded = platform.MarkDownloaded // 测试里换掉

// finishFile 把核对过的 .lanpart 改回原名。传的时候有人在本机放了同名文件的话，换一个名字，不覆盖；
// 放的刚好就是这一份的话（比如另一项备份先传完了），用它，不再多存一份。
func (pj *Project) finishFile(j *dlJob, f *dlFile, from, sum string) error {
	if err := pj.checkShare(); err != nil { // 归属记不下来，先不改名，恢复以后再接着
		return errLocal{err}
	}
	part := f.partPath()
	// 来源标记和修改时间在改名之前弄好，文件一露面就是完整的样子。先写标记、再改时间：
	// Windows 的标记写在文件的附加数据流里，写它会把修改时间改成现在。
	if err := markDownloaded(part); err != nil {
		pj.app.dl.markOnce.Do(func() {
			log.Printf("给备份的文件加来源标记失败，多半是磁盘格式不支持（只记一次）：%v", err)
		})
	}
	t := time.UnixMilli(f.MTime)
	os.Chtimes(part, t, t) // 剪辑软件按修改时间认素材，和对方的保持一致

	d, local := pj.app.dl, f.Local
	if st, err := os.Lstat(local); err == nil && st.Mode().IsRegular() && st.Size() == f.Size {
		if have, err := localDigest(context.Background(), local); err == nil && have == sum {
			os.Remove(part)
			fp := pj.noteBackup(j, f, from, local)
			pj.getBackups().Verified(fp, sum)
			d.mu.Lock()
			f.use(local)
			d.mu.Unlock()
			return nil
		}
	}
	fp := ""
	for noted := false; !noted || fileExists(local); noted = true {
		d.mu.Lock()
		f.Digest = sum
		if fileExists(f.Local) {
			f.Local = uniqueName(filepath.Dir(f.Local), filepath.Base(f.Local), false, d.takenPathsLocked())
		}
		local = f.Local
		d.mu.Unlock()
		// 先记归属再改名，免得扫描先看到一个不知道是谁的文件。要给大文件算指纹，可能好几秒，所以记完再看一次名字有没有被占
		fp = pj.noteBackup(j, f, from, part)
	}
	if err := store.Rename(part, local, 3*time.Second); err != nil {
		pj.getBackups().Stored(fp, "", "")                                 // 没存成。不改回来的话，会当成用户自己删掉的，不再自动备份
		if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) { // 等了 3 秒还占着。过一会儿再试，不算没有权限
			return fmt.Errorf("「%s」正被别的程序占用，可能是杀毒软件在扫描", filepath.Base(local))
		}
		return errLocal{err}
	}
	pj.getBackups().Verified(fp, sum)
	pj.videos.Written(local)
	d.mu.Lock()
	f.got, f.Wrote = f.Size, true
	d.mu.Unlock()
	return nil
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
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

// localError 把本机存不了文件的原因说成用户能照着做的话。
func localError(dir string, err error) error {
	if errors.Is(err, fs.ErrPermission) && runtime.GOOS == "darwin" {
		return errors.New("macOS 没有允许“局域网审片”把文件存到 " + dir + "。" +
			"请打开“系统设置 → 隐私与安全性 → 文件与文件夹”，找到“局域网审片”，打开共享文件夹所在的文件夹（比如“桌面文件夹”），再点“重试”。")
	}
	return fmt.Errorf("没法把文件存到 %s：%v", dir, explain(err))
}

// ---- 取消、重试、删除 ----

var (
	errNoJob    = errors.New("没有这项备份")
	errRemoving = errors.New("正在核对这项备份，请稍等")
)

// unsaved 说明一个操作已经生效、但没能记进硬盘。
func unsaved(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("已经生效，但没能记下来，重新打开程序后可能会变回去：%v", explain(err))
}

// cancelDownload 取消一项备份：正在传的停下，没传完的部分先留着，点“重试”能接着传；
// 删除、清除这条记录时才一起删掉。
func (a *App) cancelDownload(id string) error {
	d := a.dl
	d.mu.Lock()
	j := d.find(id)
	switch {
	case j == nil:
		d.mu.Unlock()
		return errNoJob
	case j.removing:
		d.mu.Unlock()
		return errRemoving
	case j.finished() && j.active == 0:
		d.mu.Unlock()
		return errors.New("这项备份已经结束了，不用取消")
	}
	j.Canceled = true
	for _, f := range j.Files {
		if f.active {
			f.cancel()
		}
	}
	d.touchLocked(j)
	project, fp := j.Project, j.FP
	log.Printf("取消了从 %s 备份 %s", j.PeerName, j.Name)
	d.mu.Unlock()
	err := d.save()
	if pj := a.project(project); pj != nil && fp != "" {
		err = cmp.Or(err, pj.auto.skipFP(fp)) // 不想要的，以后也不自动备份
	}
	return unsaved(err)
}

// retryDownload 让没成功的、取消了的接着备份，整个任务停下的原因也清掉。
func (a *App) retryDownload(id string) error {
	more, err := a.relist(id) // 上次对方读不了的子文件夹再问一次。要等对方，这时不占着锁
	if err != nil {
		return err
	}
	a.projMu.Lock()
	defer a.projMu.Unlock()
	d := a.dl
	d.mu.Lock()
	j := d.find(id)
	if err := a.retryableLocked(j); err != nil {
		d.mu.Unlock()
		return err
	}
	taken := d.takenPathsLocked()
	for _, f := range j.Files {
		if !f.Done && taken[strings.ToLower(f.Local)] {
			d.mu.Unlock()
			return errors.New("另一项备份正在传同名的文件，等它结束再重试")
		}
	}
	j.restartLocked()
	if more != nil {
		files, _ := d.placeLocked(j.Project, j.Peer, more.files, d.takenPathsLocked())
		j.Files, j.Skipped = append(j.Files, files...), more.skipped
	}
	if j.finished() { // 这次一看，都已经有了
		j.DoneAt = time.Now().UnixMilli()
	}
	d.touchLocked(j)
	d.mu.Unlock()
	d.kick()
	return unsaved(d.save())
}

func (a *App) retryableLocked(j *dlJob) error {
	if j == nil {
		return errNoJob
	}
	pj := a.project(j.Project)
	switch {
	case pj == nil || !j.inRoot(pj.config().ShareDir):
		return errors.New(movedBackupMessage)
	case j.removing:
		return errRemoving
	case j.active > 0 || !j.finished():
		return errors.New("这项备份还没结束，不用重试")
	case j.Err != "" && len(j.Files) == 0: // 文件清单坏了，没有东西可以重试
		return errors.New(j.Err)
	}
	return nil
}

// restartLocked 把一项结束了的任务重新排上，没成功的文件从断点接着传。
func (j *dlJob) restartLocked() {
	j.Err, j.Stuck, j.Canceled, j.DoneAt, j.next = "", false, false, 0, 0
	j.freshLocked()
	for _, f := range j.Files {
		if !f.Done {
			f.Err = ""
		}
	}
}

// revealDownload 在访达或资源管理器里显示备份到的东西。只接受备份列表里记着的路径。
func (a *App) revealDownload(id string) error {
	d := a.dl
	d.mu.Lock()
	j := d.find(id)
	var target string
	if j != nil {
		target = j.Local
		if !j.Dir && len(j.Files) == 1 {
			target = j.Files[0].Local // 传的时候碰上同名的话改过名
		}
	}
	d.mu.Unlock()
	if j == nil {
		return errNoJob
	}
	if _, err := os.Stat(target); err != nil {
		target = filepath.Dir(target) // 还没传完，显示存放的文件夹
		if _, err := os.Stat(target); err != nil {
			return errors.New("文件已经不在了")
		}
	}
	return platform.Reveal(target)
}

// clearDownloads 只清掉用户确认过的、已经结束的记录，和它们没传完的部分，备份好的文件保留。
func (a *App) clearDownloads(ids []string) error {
	return unsaved(a.dl.drop(func(j *dlJob) bool {
		return slices.Contains(ids, j.ID) && j.finished() && j.active == 0 && !j.removing
	}))
}

// trashPath 把文件或文件夹移到废纸篓（Windows 是回收站）。测试里换掉，免得往真的废纸篓里放东西。
var trashPath = platform.Trash

// trashResult 是移走一项备份的结果。
type trashResult struct {
	Moved   int    `json:"moved"`          // 真正移走的文件数
	Missing int    `json:"missing"`        // 不在原来位置的，多半是用户自己挪走、改名或者删了
	Note    string `json:"note,omitempty"` // 有文件没动时说明原因，比如在本机改过
}

// deleteDownload 把一项备份写下的文件移到废纸篓，再从列表里拿掉，省得用户去“备份”里自己找着删。
// 在本机改过的保留。没传完的部分直接删掉。只动“备份”里的东西；还在传的要先取消。
func (a *App) deleteDownload(id string) (res trashResult, err error) {
	d := a.dl
	d.mu.Lock()
	j := d.find(id)
	switch {
	case j == nil:
		err = errNoJob
	case j.removing:
		err = errRemoving
	case j.active > 0 || !j.finished():
		err = errors.New("这项备份还没结束，请先点“取消”")
	}
	if err != nil {
		d.mu.Unlock()
		return res, err
	}
	j.removing = true // 大文件要通读一遍才知道改没改过，可能要几分钟，这期间列表里显示正在核对
	defer func() {
		d.mu.Lock()
		j.removing = false
		d.mu.Unlock()
	}()
	var wrote []*dlFile
	var parts []string
	for _, f := range j.Files {
		if f.Done && f.Wrote {
			c := *f
			wrote = append(wrote, &c)
		} else if !f.Done {
			parts = append(parts, f.partPath())
		}
	}
	folder, fp := j.Local, j.FP
	if !j.Dir {
		folder = ""
	}
	pj := a.project(j.Project)
	d.mu.Unlock()

	if len(wrote) > 0 {
		if pj == nil {
			return res, errors.New("这个项目已经退出了")
		}
		if err := pj.checkShare(); err != nil { // 硬盘没接上时不能当成“文件不见了”
			return res, err
		}
		if res, err = pj.trash(folder, wrote, parts); err != nil {
			return res, err
		}
	}
	err = d.drop(func(x *dlJob) bool { return x == j })
	log.Printf("移除了 %s 的备份记录，移走 %d 个文件，%d 个不在原来的位置", j.Name, res.Moved, res.Missing)
	if pj != nil {
		if fp != "" && res.Moved > 0 {
			if saveErr := pj.auto.skipFP(fp); saveErr != nil {
				res.Note = strings.TrimSpace(res.Note + " 文件已移走，但未能保存停止自动备份的设置：" + explain(saveErr).Error())
			}
		}
		pj.rescanSoon() // 移走的文件马上从列表里消失，备份按钮也变回来
	}
	return res, unsaved(err)
}

// trash 核对一项备份写下的文件，没改过的移到废纸篓。folder 是整个文件夹备份时的那个文件夹：
// 里面只有这项备份的文件时整个一起移走；还有别的东西（再备份一次时另存的、用户自己放的）时只移走这项的文件。
// parts 是没传完的部分，直接删掉，不放进废纸篓。
func (pj *Project) trash(folder string, wrote []*dlFile, parts []string) (res trashResult, err error) {
	root := filepath.Join(pj.config().ShareDir, store.BackupDirName)
	var files, kept []string
	checked := map[string]os.FileInfo{}
	unknown := 0
	for _, f := range wrote {
		if !inside(root, f.Local) {
			res.Note = "文件在原来的共享文件夹里，没有移走，只移除了记录"
			return res, nil
		}
		switch info, err := checkedCopy(root, f); {
		case errors.Is(err, errUnverified):
			unknown++
		case errors.Is(err, fs.ErrNotExist):
			res.Missing++
		case err != nil:
			return res, err
		case info == nil:
			kept = append(kept, filepath.Base(f.Local))
		default:
			files = append(files, f.Local)
			checked[f.Local] = info
		}
	}
	switch len(kept) {
	case 0:
	case 1:
		res.Note = fmt.Sprintf("「%s」在本机改过，已经保留", kept[0])
	default:
		res.Note = fmt.Sprintf("「%s」等 %d 个文件在本机改过，已经保留", kept[0], len(kept))
	}
	if unknown > 0 {
		res.Note = strings.TrimSpace(res.Note + fmt.Sprintf(" 共 %d 个文件缺少原始校验值，已保留", unknown))
	}
	for _, p := range parts {
		if checkBackupPath(root, p) == nil {
			os.Remove(p)
		}
	}
	whole := folder != "" && folder != root && inside(root, folder) && len(files) > 0 &&
		checkBackupDir(root, folder) == nil && onlyFiles(folder, files)
	targets := files
	if whole {
		targets = []string{folder}
	}
	for _, p := range targets {
		check := []string{p}
		if whole {
			check = files
		}
		for _, file := range check {
			if !pj.stillChecked(root, file, checked[file]) {
				return res, errors.New("文件或备份位置已经变化，请重新核对")
			}
		}
		if whole && (checkBackupDir(root, folder) != nil || !onlyFiles(folder, files)) {
			return res, errors.New("文件夹内容已变化，请重新核对")
		}
		if err := trashPath(p); err != nil { // 系统给的原因可能是英文
			log.Printf("%s 没能移到%s：%v", p, platform.TrashName, err)
			return res, fmt.Errorf("「%s」没能移到%s，可能正被别的程序占用，或者没有权限", filepath.Base(p), platform.TrashName)
		}
		res.Moved += len(check)
	}
	if folder != "" && !whole {
		removeEmptyDirs(root, folder, files)
	}
	return res, nil
}

// removeEmptyDirs：只移走了一部分文件时，空下来的子文件夹（还有这项备份的文件夹本身）删掉。
func removeEmptyDirs(root, folder string, files []string) {
	for _, p := range files {
		for dir := filepath.Dir(p); dir != root && inside(folder, dir); dir = filepath.Dir(dir) {
			if os.Remove(dir) != nil {
				break
			}
		}
	}
}

// onlyFiles 判断文件夹里是不是只有这些文件（忽略 .DS_Store 和 Thumbs.db）。
func onlyFiles(dir string, files []string) bool {
	want := map[string]bool{}
	for _, f := range files {
		if !inside(dir, f) {
			return false
		}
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
	list, err := pj.listFolder(r.Context(), q.Get("peer"), q.Get("path"))
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, list)
}

// apiStartDownloads 备份选中的文件和文件夹。有跳过的写在 note 里。
func (pj *Project) apiStartDownloads(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Peer  string
		Paths []string
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	note, err := pj.startDownloads(body.Peer, body.Paths)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "note": note})
}

// apiDownloadAction：取消、重试、在访达或资源管理器里显示、删除（移到废纸篓）。
func (a *App) apiDownloadAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.PathValue("action") {
	case "cancel":
		reply(w, a.cancelDownload(id))
	case "retry":
		reply(w, a.retryDownload(id))
	case "reveal":
		reply(w, a.revealDownload(id))
	case "delete":
		res, err := a.deleteDownload(id)
		if err != nil {
			httpErr(w, err, http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	default:
		http.NotFound(w, r)
	}
}

func (a *App) apiClearDownloads(w http.ResponseWriter, r *http.Request) {
	var body struct{ IDs []string }
	if err := readJSON(r, &body); err != nil || len(body.IDs) == 0 {
		httpErr(w, errors.New("没有选中要移除的记录，请重新打开“传输”再试"), http.StatusBadRequest)
		return
	}
	reply(w, a.clearDownloads(body.IDs))
}

// apiOpenBackup 打开“备份”文件夹。
func (pj *Project) apiOpenBackup(w http.ResponseWriter, r *http.Request) {
	dir, err := pj.backupRoot()
	if err == nil {
		err = pj.makeBackupDir(dir)
	}
	if err == nil {
		err = platform.OpenFolder(dir)
	}
	reply(w, err)
}

// apiOpenShare 打开“分享”文件夹，告诉用户要给同事看的东西放在哪。
func (pj *Project) apiOpenShare(w http.ResponseWriter, r *http.Request) {
	if err := pj.checkShare(); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	if err := platform.OpenFolder(filepath.Join(pj.config().ShareDir, store.OutDirName)); err != nil {
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
