package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"path/filepath"
	"sort"
	"sync"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 自动备份：同事分享的、不超过设定大小的文件，在后台自动存一份到“备份”里，不用一个个点。
// 每个项目单独开，默认关闭：每个人都存一份很占硬盘和网络。超过大小的照旧，要的话自己点“备份”。
//
//   - 只备份原主人在线时直接从他那里看到的、每个视频最新的版本；
//   - 一次只传一个，用户自己点的在前（见 scheduleDownloads）；在等同事上线的不挡着别的（见 occupied）；
//   - 磁盘剩余不到 20GB 时先停下；
//   - 用户取消过的、自己删掉的，不再自动备份。

const (
	autoLimitMB  = 500      // 默认不超过这么大的才自动备份
	autoLimitMax = 1 << 20  // 能设的最大值，1TB
	autoKeepFree = 20 << 30 // 磁盘至少留这么多
	autoKeepDone = 30       // 备份列表里最多留这么多条自动备份的记录
)

// freeSpace 是磁盘剩余空间。测试里换掉。
var freeSpace = platform.FreeSpace

// autoState 是一个项目自动备份的情况。取消过的存在配置目录的 projects/项目标记/autobackup.json 里。
type autoState struct {
	path string
	run  sync.Mutex // 一次只安排一个，见 autoBackup

	mu     sync.Mutex
	skip   map[string]bool // 用户取消过、自己删掉的：指纹
	broken bool            // 记录读不出来：不知道哪些是用户不要的，先不自动备份，也不往回写
	free   uint64          // 上次看到的磁盘剩余空间
	low    bool            // 磁盘快满了，先停下

	saveMu sync.Mutex // 写文件一次一个
}

func loadAuto(path string) *autoState {
	s := &autoState{path: path, skip: map[string]bool{}, broken: true}
	if !s.ready() {
		log.Printf("自动备份的记录 %s 读不出来，能读之前先不自动备份", path)
	}
	return s
}

// ready 判断记录读出来了没有，上次没读出来的再读一次。
func (s *autoState) ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.broken {
		return true
	}
	var skip map[string]bool
	err := store.LoadSafe(s.path, func(data []byte) error {
		skip = nil
		return json.Unmarshal(data, &skip)
	})
	switch {
	case errors.Is(err, store.ErrDamaged):
		log.Printf("自动备份的记录坏了，从空的开始：取消过的可能会再备份一次")
		skip = nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false
	}
	if skip == nil {
		skip = map[string]bool{}
	}
	s.skip, s.broken = skip, false
	return true
}

// skipFP 记下用户取消过、自己删掉的一个文件，以后不再自动备份。
func (s *autoState) skipFP(fp string) error {
	return s.change(func(skip map[string]bool) { skip[fp] = true })
}

// forget 全部忘掉：重新打开自动备份，以前取消过的也算上。
func (s *autoState) forget() error {
	return s.change(func(skip map[string]bool) { clear(skip) })
}

func (s *autoState) change(edit func(skip map[string]bool)) error {
	if !s.ready() {
		return errors.New("自动备份的记录暂时读不出来，请过几秒再试")
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	edit(s.skip)
	skip := maps.Clone(s.skip)
	s.mu.Unlock()
	err := saveJSON(s.path, skip) // 等硬盘时不占着锁，安排传输、网页轮询都要看 lowDisk
	if err != nil {
		log.Printf("保存自动备份的记录失败：%v", err)
	}
	return err
}

func (s *autoState) skipped(fp string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.skip[fp]
}

// lowDisk 判断是不是因为磁盘快满了停着。
func (s *autoState) lowDisk() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.low
}

func (s *autoState) setDisk(free uint64, low bool) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed = s.low != low
	s.free, s.low = free, low
	return changed
}

// autoLimit 是自动备份的大小上限，字节。
func (c ProjectConfig) autoLimit() int64 {
	mb := c.AutoBackupMB
	if mb <= 0 {
		mb = autoLimitMB
	}
	return int64(mb) << 20
}

type autoItem struct {
	owner string
	entry *media.VideoEntry
}

// autoTodo 是还没有备份、该自动备份的文件，新的在前。
func (pj *Project) autoTodo(peers []Peer) []autoItem {
	c, bk := pj.config(), pj.getBackups()
	listed := pj.app.dl.listed(pj.id, c.ShareDir)
	out := []autoItem{}
	if bk == nil {
		return out
	}
	for _, p := range peers {
		if !p.Online || !p.Files {
			continue
		}
		latest := map[string]*media.VideoEntry{} // 版本组 -> 最新的版本
		for _, v := range p.Videos {
			if v.Origin != "" || v.Missing {
				continue // 别人的备份，等原主人在线时从他那里拿
			}
			if old := latest[v.Group]; old == nil || v.Version > old.Version {
				latest[v.Group] = v
			}
		}
		for _, v := range latest {
			// 在这个文件夹里备份过的，就算文件不在了也不再备份：是用户自己删的。
			// 已经在备份列表里的也不再排：正在传，或者没成功、等用户点“重试”
			if v.Size > c.autoLimit() || listed[v.FP] || pj.videos.Get(v.FP) != nil || bk.StoredIn(v.FP, c.ShareDir) || pj.auto.skipped(v.FP) {
				continue
			}
			out = append(out, autoItem{p.ID, v})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].entry, out[j].entry; a.ModTime != b.ModTime {
			return a.ModTime > b.ModTime
		}
		return out[i].entry.FP < out[j].entry.FP
	})
	return out
}

// autoBackup 看看有没有要自动备份的，有的话安排一个，返回安排了没有。定时调用，自动传完一个也马上调用，接着下一个。
func (pj *Project) autoBackup() bool {
	pj.auto.run.Lock()
	defer pj.auto.run.Unlock()
	c, d := pj.config(), pj.app.dl
	free, err := freeSpace(c.ShareDir)
	if err != nil || pj.checkShare() != nil || pj.scanning() {
		return false
	}
	if !c.AutoBackup {
		pj.auto.setDisk(free, false)
		return false
	}
	if !pj.auto.ready() {
		return false
	}
	peers := pj.peers()
	d.trimAuto(pj.id)
	todo := pj.autoTodo(peers)
	low := free < autoKeepFree || (len(todo) > 0 && free-autoKeepFree < uint64(todo[0].entry.Size))
	if pj.auto.setDisk(free, low) && low {
		log.Printf("磁盘只剩 %s，自动备份先停下", humanSize(int64(free)))
	}
	// 一次只安排一个；有正在传的、轮到就能传的（比如用户自己点的），先等它
	if low || len(todo) == 0 || d.occupied(pj, peers) || d.autoStuck(pj.id, c.ShareDir) {
		return false
	}
	var name string
	for i, it := range todo[:min(len(todo), 20)] { // 有一个安排不上的，不能让后面的都等着
		if e := pj.startVideoBackup(it.owner, it.entry.FP, true); e == nil {
			return true
		} else if i == 0 {
			err, name = e, it.entry.Name
		}
	}
	if d.newlySaid("自动备份 "+pj.id, err) {
		log.Printf("自动备份 %s 没有开始：%v", name, err)
	}
	return false
}

// setAutoBackup 改自动备份的设置，nil 的不改。
func (pj *Project) setAutoBackup(on *bool, limitMB *int) error {
	if limitMB != nil && (*limitMB < 1 || *limitMB > autoLimitMax) {
		return errors.New("大小要在 1 MB 以上")
	}
	if err := pj.editConfig(func(c *ProjectConfig) {
		if on != nil {
			c.AutoBackup = *on
		}
		if limitMB != nil {
			c.AutoBackupMB = *limitMB
		}
	}); err != nil {
		return err
	}
	var err error
	if on != nil && *on {
		err = pj.auto.forget() // 重新打开，以前取消过的也算上
	}
	// 关掉了，或者改小了：没传完的不要了
	c := pj.config()
	return unsaved(cmp.Or(err, pj.app.dl.drop(func(j *dlJob) bool {
		return j.Project == pj.id && j.Auto && !j.finished() && (!c.AutoBackup || j.tallyLocked().size > c.autoLimit())
	})))
}

// autoView 是给网页看的自动备份的情况。
type autoView struct {
	On      bool   `json:"on"`
	LimitMB int    `json:"limitMB"`
	Todo    int    `json:"todo"` // 还没备份、大小合适的
	Bytes   int64  `json:"bytes"`
	Free    uint64 `json:"free"`
	Low     bool   `json:"low,omitempty"` // 磁盘快满了，停着
}

// 一般轮询只需开关、限额和磁盘状态。设置页才需要按全部成员计算待备份数量。
func (pj *Project) autoSummary() autoView {
	c := pj.config()
	v := autoView{On: c.AutoBackup, LimitMB: int(c.autoLimit() >> 20)}
	pj.auto.mu.Lock()
	v.Free, v.Low = pj.auto.free, pj.auto.low
	pj.auto.mu.Unlock()
	return v
}

func (pj *Project) autoView() autoView {
	v := pj.autoSummary()
	for _, it := range pj.autoTodo(pj.peers()) {
		v.Todo++
		v.Bytes += it.entry.Size
	}
	return v
}

func (pj *Project) apiAutoBackup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On      *bool
		LimitMB *int
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	reply(w, pj.setAutoBackup(body.On, body.LimitMB))
}

func (a *App) autoPath(id string) string { return filepath.Join(a.projectDir(id), "autobackup.json") }
