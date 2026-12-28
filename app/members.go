package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"sort"
	"sync"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 项目的成员：握手时证明了知道验证码的电脑，一台电脑就是一个人。每个项目各记各的。

// Peer 是项目里的一个同事，给网页看，也给下载、播放找来源用。
type Peer struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Code     string              `json:"code"`
	Addr     string              `json:"addr"`
	Online   bool                `json:"online"`             // 程序开着，并且还在这个项目里
	Scanning bool                `json:"scanning,omitempty"` // 对方还在整理自己的文件，列表先不取
	LastSeen int64               `json:"lastSeen"`
	Version  string              `json:"version,omitempty"`
	Files    bool                `json:"files"`  // 对方开放了共享文件夹里的文件给同事下载
	Videos   []*media.VideoEntry `json:"videos"` // nil 表示还没取到列表，网页显示"正在读取文件…"
	compact  func() peerCatalog  // 仅本机折叠视图使用，随这份快照一起替换
	dropped  []string            // 他删掉、确认不要了的文件，见 backup_gone.go
	listed   bool                // Videos 是从他那里取到的。他的共享文件夹打不开时，Videos 是空的，但不算
}

// member 是这次运行见过的成员。
type member struct {
	active   bool // 最近一次握手时还在这个项目里
	scanning bool // 对方还在整理自己的文件
	lastSeen int64
	files    bool
	dropped  []string
	videos   []*media.VideoEntry
	listed   bool // videos 是从他那里取到的，见 Peer
	compact  func() peerCatalog
	at       progress
}

// progress 是和一个成员同步到哪了，只记在内存里，程序重启后从头对一遍。
// 一台电脑同时只有一轮同步在跑（见 syncNow），只有那一轮会用到它，不用加锁。
type progress struct {
	videos string // 文件列表取到了哪一版

	mine string             // 本机批注库的 Boot，变了（换过共享文件夹）下面的就不算数了
	boot string             // 对方批注库的 Boot
	ver  int64              // 对方的批注记录取到了第几版
	todo []store.RecordStub // 清单上有、还没拿到的，见 pullRecords
	busy <-chan struct{}    // 这一轮里跳过了正在从别人那里拿的东西，他拿完时关上

	lacks   map[string]bool // 本机缺、对方也没有的图片
	lacksIn string          // 记 lacks 时对方的情况，变了就重新问

	sentTo  string // 送给对方哪一次打开的批注库，见 pushTo
	sentVer int64  // 本机的记录送到了第几版
	asOf    time.Time
}

// reset 在每一轮开始时调用。本机的批注库重新打开过的话，从头对一遍。
func (at *progress) reset(mine string) {
	at.busy = nil
	if at.mine != mine {
		*at = progress{videos: at.videos, mine: mine}
	}
}

// checkLacks：对方也没有的图片先不问。他的批注或者缺的张数变了，或者过了 10 分钟，就重新问一遍。
func (at *progress) checkLacks(v projectView) {
	in := fmt.Sprintf("%s %d %d", v.Boot, v.RecVer, v.Missing)
	if at.lacks == nil || at.lacksIn != in || time.Since(at.asOf) > rejectRetry {
		at.lacks, at.lacksIn, at.asOf = map[string]bool{}, in, time.Now()
	}
}

// knownPeer 是见过的成员，存在 people.json 里，重启以后离线的人也还在成员列表里。
type knownPeer struct {
	Name     string `json:"name"`
	LastSeen int64  `json:"lastSeen,omitempty"`
	Version  string `json:"version,omitempty"`
	Addr     string `json:"addr,omitempty"` // 上次的地址。组播到不了时，重启后靠它找回来，见 knownLoop
}

type members struct {
	path string // people.json

	mu       sync.Mutex
	m        map[string]*member
	known    map[string]knownPeer
	ready    bool                 // people.json 读出来了（或者还没有），可以往回写
	saved    []byte               // 上次写进 people.json 的内容，没变就不写
	rejected map[string]time.Time // "电脑 ID/记录 ID" -> 拒绝的时间。按电脑分开记，一台电脑上的副本坏了，还能从别的电脑拿到好的
}

func loadMembers(path string) *members {
	ms := &members{path: path, m: map[string]*member{}, known: map[string]knownPeer{}, rejected: map[string]time.Time{}}
	if err := ms.readLocked(); err != nil {
		log.Printf("成员目录 %s 暂时读不出来：%v", path, err)
	}
	return ms
}

// readLocked 把 people.json 里的人加进来。读不出来（没有权限、正被占用）时返回错误，之后保存前再试，
// 不能当成没有，更不能拿现在的盖掉它。
func (ms *members) readLocked() error {
	known := map[string]knownPeer{}
	err := store.LoadJSON(ms.path, &known)
	if errors.Is(err, store.ErrDamaged) {
		known = nil // 解析到一半的不要
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for id, k := range known {
		if ms.known[id].LastSeen <= k.LastSeen {
			ms.known[id] = k
		}
	}
	ms.saved, _ = json.Marshal(known)
	ms.ready = true
	return nil
}

// save 把成员目录写进 people.json，定时调用。
func (ms *members) save() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if !ms.ready && ms.readLocked() != nil {
		return
	}
	data, _ := json.Marshal(ms.known)
	if bytes.Equal(data, ms.saved) {
		return
	}
	if err := store.SaveJSON(ms.path, ms.known); err != nil {
		log.Printf("保存成员目录失败：%v", err)
		return
	}
	ms.saved = data
}

// seen 记下一个成员在线，返回和他同步到哪了。first 表示他刚刚还不在：这次运行第一次见到，或者退出后又加入了。
func (ms *members) seen(d Device, v projectView) (at *progress, first bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	p := ms.m[d.ID]
	if p == nil {
		p = &member{}
		ms.m[d.ID] = p
	}
	first = !p.active
	p.active, p.scanning, p.lastSeen, p.files = true, v.Scanning, time.Now().UnixMilli(), v.Files
	if v.Boot != "" && !v.Scanning { // 他的共享文件夹打不开、还没查完时说不准，用上次的
		p.dropped = v.Dropped
	}
	ms.known[d.ID] = knownPeer{Name: d.Name, LastSeen: p.lastSeen, Version: d.Version, Addr: d.Addr}
	return &p.at, first
}

// left 记下这台电脑不在这个项目里了（退出了项目，或者版本不能互通了），之后显示成离线。
func (ms *members) left(id string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if p := ms.m[id]; p != nil {
		p.active, p.scanning = false, false
	}
}

// addrs 是最近一个月见过的成员上次的地址。
func (ms *members) addrs() []string {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	var out []string
	for _, k := range ms.known {
		if k.Addr != "" && time.Since(time.UnixMilli(k.LastSeen)) < 30*24*time.Hour {
			out = append(out, k.Addr)
		}
	}
	return out
}

// 列表按快照替换。仅在有网页收起该成员时建索引，后续轮询无需逐项读取原片。
type peerCatalog struct {
	own    map[string]*media.VideoEntry
	copies []*media.VideoEntry
}

// noVideos：对方的共享文件夹打不开。以前取到过的列表留着，从没取到过的算空的，免得网页一直写着"正在读取"。
func (ms *members) noVideos(id string) {
	ms.mu.Lock()
	p := ms.m[id]
	never := p != nil && p.videos == nil
	ms.mu.Unlock()
	if never {
		ms.putVideos(id, []*media.VideoEntry{}, false)
	}
}

func (ms *members) setVideos(id string, videos []*media.VideoEntry) {
	ms.putVideos(id, videos, videos != nil)
}

func (ms *members) putVideos(id string, videos []*media.VideoEntry, listed bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if p := ms.m[id]; p != nil {
		p.videos, p.listed = videos, listed
		p.compact = sync.OnceValue(func() peerCatalog {
			list := peerCatalog{own: make(map[string]*media.VideoEntry)}
			for _, e := range videos {
				if e.Origin == "" {
					list.own[e.FP] = e
				} else {
					list.copies = append(list.copies, e)
				}
			}
			return list
		})
	}
}

func (ms *members) reject(peer, rec string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if len(ms.rejected) > 1000 { // 到时间的清掉，不会越记越多
		maps.DeleteFunc(ms.rejected, func(_ string, t time.Time) bool { return time.Since(t) >= rejectRetry })
	}
	ms.rejected[peer+"/"+rec] = time.Now()
}

func (ms *members) rejectedRecently(peer, rec string) bool {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	t, ok := ms.rejected[peer+"/"+rec]
	return ok && time.Since(t) < rejectRetry
}

// peers 是这次运行见过的成员，按在线、用户名排序。
func (pj *Project) peers() []Peer {
	devices := map[string]Device{}
	for _, d := range pj.app.peers.Snapshot() {
		devices[d.ID] = d
	}
	ms := pj.members
	ms.mu.Lock()
	defer ms.mu.Unlock()
	out := make([]Peer, 0, len(ms.m))
	for id, m := range ms.m {
		d := devices[id] // 退出项目、离线很久的可能已经不记着了，见 roomLocked
		out = append(out, Peer{
			ID: id, Name: cmp.Or(d.Name, ms.known[id].Name), Code: store.DeviceCode(id), Addr: d.Addr, Online: m.active && d.Online, Scanning: m.scanning,
			LastSeen: m.lastSeen, Version: d.Version, Files: m.files, Videos: m.videos, compact: m.compact, dropped: m.dropped, listed: m.listed,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// onlineNames 是在线的同事，不含自己。
func (pj *Project) onlineNames() []string {
	out := []string{}
	for _, p := range pj.peers() {
		if p.Online {
			out = append(out, p.Name)
		}
	}
	return out
}

// Person 是成员列表里的一个人。一台电脑就是一个人。
type Person struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	Online   bool   `json:"online"`
	LastSeen int64  `json:"lastSeen,omitempty"` // 最后在线的时间；只在批注里出现过、没直接见过的是 0
	Addr     string `json:"addr,omitempty"`
	Version  string `json:"version,omitempty"`
}

// people 是成员列表：这次运行见过的同事（peers，videoView 给的，包括按备份记录补的离线同事）、
// 以前见过的同事、批注记录里出现过的人。用户名取最新的：直接见到的和批注里的，哪个时间新用哪个。
func (pj *Project) people(peers []Peer) []Person {
	me := pj.app.me().ID
	byID := map[string]*Person{}
	get := func(id string) *Person {
		p := byID[id]
		if p == nil {
			p = &Person{ID: id, Code: store.DeviceCode(id)}
			byID[id] = p
		}
		return p
	}
	pj.members.mu.Lock()
	for id, k := range pj.members.known {
		p := get(id)
		p.Name, p.LastSeen, p.Version = k.Name, k.LastSeen, k.Version
	}
	pj.members.mu.Unlock()
	for _, x := range peers {
		p := get(x.ID)
		p.Name, p.Online = x.Name, x.Online
		if x.LastSeen > 0 {
			p.LastSeen, p.Addr = x.LastSeen, x.Addr
		}
		if x.Version != "" {
			p.Version = x.Version
		}
	}
	if st := pj.getStore(); st != nil {
		for id, r := range st.People() {
			if p := byID[id]; p == nil || p.Name == "" || (!p.Online && r.Time > p.LastSeen) {
				get(id).Name = store.CleanName(r.Name, store.MaxPersonName)
			}
		}
	}
	out := make([]Person, 0, len(byID))
	for id, p := range byID {
		if id != me && p.Name != "" {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		if out[i].LastSeen != out[j].LastSeen {
			return out[i].LastSeen > out[j].LastSeen
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// outsiders 是附近开着程序、但不在这个项目里的电脑。看不到同事时，能看出他是没开程序，还是没加入（或者输错了码）。
func (pj *Project) outsiders(peers []Peer) []Device {
	in := map[string]bool{pj.app.me().ID: true}
	for _, p := range peers {
		in[p.ID] = in[p.ID] || p.Online
	}
	out := []Device{}
	for _, d := range pj.app.peers.Snapshot() {
		if d.Online && !in[d.ID] {
			out = append(out, d)
		}
	}
	return out
}
