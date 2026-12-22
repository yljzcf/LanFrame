package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 自动备份：同事分享的、不超过设定大小的文件，在后台自动拿一份存到"备份"里，不用一个个点。
// 每个项目单独开，默认关闭：每个人都存一份很占硬盘和网络。超过大小的照旧，要的话自己点"备份"。
//
//   - 只备份原主人在线时直接从他那里看到的、每个视频最新的版本；
//   - 一次只下一个，用户自己点的下载在前（见 scheduleDownloads）；
//   - 磁盘剩余不到 20GB 时先停下；
//   - 分享的人关了"允许同事自动备份"（或者不让下载文件）的，不自动备份。文件被别人备份以后收不回来，
//     自动备份会让这件事变得很普遍，所以给分享的人一个开关。点"备份"不受影响；
//   - 用户取消过的、自己删掉的，不再自动下。

const (
	autoLimitMB  = 500      // 默认不超过这么大的才自动备份
	autoLimitMax = 1 << 20  // 能设的最大值，1TB
	autoKeepFree = 20 << 30 // 磁盘至少留这么多
	autoKeepDone = 30       // 下载列表里最多留这么多条自动备份的记录
)

// freeSpace 是磁盘剩余空间。测试里换掉。
var freeSpace = platform.FreeSpace

// autoState 是一个项目自动备份的情况。取消过的存在配置目录的 projects/项目标记/autobackup.json 里。
type autoState struct {
	path string
	run  sync.Mutex // 一次只安排一个，见 autoBackup

	mu   sync.Mutex
	skip map[string]bool // 用户取消过的：指纹
	free uint64          // 上次看到的磁盘剩余空间
	low  bool            // 磁盘快满了，先停下
}

func loadAuto(path string) *autoState {
	s := &autoState{path: path, skip: map[string]bool{}}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &s.skip); err != nil || s.skip == nil {
			s.skip = map[string]bool{}
		}
	}
	return s
}

// setSkip 记下（或者忘掉）用户取消过的。fp 是空的时候全部忘掉。
func (s *autoState) setSkip(fp string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case fp == "":
		s.skip = map[string]bool{}
	case on:
		s.skip[fp] = true
	case !s.skip[fp]:
		return
	default:
		delete(s.skip, fp)
	}
	data, _ := json.Marshal(s.skip)
	if err := store.WriteFileAtomic(s.path, data); err != nil {
		log.Printf("保存自动备份的记录失败：%v", err)
	}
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
	bk, limit := pj.getBackups(), pj.config().autoLimit()
	listed := pj.app.dl.listed(pj.id)
	out := []autoItem{}
	if bk == nil {
		return out
	}
	for _, p := range peers {
		if !p.Online || !p.Files || p.NoAuto {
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
			// 有过备份记录的，就算文件不在了也不再下：是用户自己删的。
			// 已经在下载列表里的也不再排：正在下，或者没下成、等用户点"重试"
			if v.Size > limit || listed[v.FP] || pj.videos.Get(v.FP) != nil || bk.Has(v.FP) || pj.auto.skipped(v.FP) {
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

// autoBackup 看看有没有要自动备份的，有的话安排一个。定时调用，自动下完一个也马上调用，接着下一个。
func (pj *Project) autoBackup() {
	pj.auto.run.Lock()
	defer pj.auto.run.Unlock()
	c, d := pj.config(), pj.app.dl
	free, err := freeSpace(c.ShareDir)
	if err != nil || pj.getStore() == nil {
		return
	}
	if !c.AutoBackup {
		pj.auto.setDisk(free, false)
		return
	}
	peers := pj.peers()
	// 对方后来不允许了的，没下完的不要了
	d.drop(func(j *dlJob) bool {
		if j.Project != pj.id || !j.Auto || j.finished() {
			return false
		}
		for _, p := range peers {
			if p.ID == j.Peer && p.Online && (p.NoAuto || !p.Files) {
				return true
			}
		}
		return false
	})
	d.trimAuto(pj.id)
	todo := pj.autoTodo(peers)
	low := free < autoKeepFree || (len(todo) > 0 && free-autoKeepFree < uint64(todo[0].entry.Size))
	if pj.auto.setDisk(free, low) && low {
		log.Printf("磁盘只剩 %s，自动备份先停下", humanSize(int64(free)))
	}
	// 一次只安排一个；用户自己点的还没下完时先等着
	if low || len(todo) == 0 || d.busy(pj.id) {
		return
	}
	it := todo[0]
	if err := pj.startVideoBackup(it.owner, it.entry.FP, true); err != nil {
		log.Printf("自动备份 %s 没有开始：%v", it.entry.Name, err)
	}
}

// setAutoBackup 改自动备份的设置，nil 的不改。
func (pj *Project) setAutoBackup(on *bool, limitMB *int, allow *bool) error {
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
		if allow != nil {
			c.NoAutoBackup = !*allow
		}
	}); err != nil {
		return err
	}
	if on != nil && *on {
		pj.auto.setSkip("", false) // 重新打开，以前取消过的也算上
	}
	// 关掉了，或者改小了：没下完的不要了
	c := pj.config()
	pj.app.dl.drop(func(j *dlJob) bool {
		return j.Project == pj.id && j.Auto && !j.finished() && (!c.AutoBackup || sizeOf(j) > c.autoLimit())
	})
	return nil
}

// autoView 是给网页看的自动备份的情况。
type autoView struct {
	On      bool   `json:"on"`
	LimitMB int    `json:"limitMB"`
	Allow   bool   `json:"allow"` // 允许同事自动备份我分享的
	Todo    int    `json:"todo"`  // 还没备份、大小合适的
	Bytes   int64  `json:"bytes"`
	Free    uint64 `json:"free"`
	Low     bool   `json:"low,omitempty"` // 磁盘快满了，停着
}

func (pj *Project) autoView() autoView {
	c := pj.config()
	v := autoView{On: c.AutoBackup, LimitMB: int(c.autoLimit() >> 20), Allow: !c.NoAutoBackup}
	for _, it := range pj.autoTodo(pj.peers()) {
		v.Todo++
		v.Bytes += it.entry.Size
	}
	pj.auto.mu.Lock()
	v.Free, v.Low = pj.auto.free, pj.auto.low
	pj.auto.mu.Unlock()
	return v
}

func (pj *Project) apiAutoBackup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On      *bool
		LimitMB *int
		Allow   *bool
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	reply(w, pj.setAutoBackup(body.On, body.LimitMB, body.Allow))
}

func (a *App) autoPath(id string) string { return filepath.Join(a.projectDir(id), "autobackup.json") }
