package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sort"
	"strings"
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
	Online   bool                `json:"online"` // 程序开着，并且还在这个项目里
	LastSeen int64               `json:"lastSeen"`
	Version  string              `json:"version,omitempty"`
	Files    bool                `json:"files"`            // 对方开放了共享文件夹里的文件给同事下载
	NoAuto   bool                `json:"noAuto,omitempty"` // 对方不让自动备份他分享的文件
	Videos   []*media.VideoEntry `json:"videos"`
	compact  func() peerCatalog  // 仅本机折叠视图使用，随这份快照一起替换
}

// member 是这次运行见过的成员。
type member struct {
	active   bool // 最近一次握手时还在这个项目里
	lastSeen int64
	files    bool
	noAuto   bool
	videos   []*media.VideoEntry
	compact  func() peerCatalog
}

// knownPeer 是见过的成员，存在 people.json 里，重启以后离线的人也还在成员列表里。
// 用户移除的人记成 Removed，批注里出现过也不再列出；他再上线时自动回到列表里。
type knownPeer struct {
	Name     string `json:"name"`
	LastSeen int64  `json:"lastSeen,omitempty"`
	Version  string `json:"version,omitempty"`
	Removed  bool   `json:"removed,omitempty"`
}

type members struct {
	path string // people.json

	mu       sync.Mutex
	m        map[string]*member
	known    map[string]knownPeer
	saved    []byte               // 上次写进 people.json 的内容，没变就不写
	rejected map[string]time.Time // "电脑 ID/记录 ID" -> 拒绝的时间。按电脑分开记，一台电脑上的副本坏了，还能从别的电脑拿到好的
}

func loadMembers(path string) *members {
	ms := &members{path: path, m: map[string]*member{}, known: map[string]knownPeer{}, rejected: map[string]time.Time{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return ms
	}
	if err := json.Unmarshal(data, &ms.known); err != nil {
		log.Printf("成员目录 %s 坏了，从头记：%v", path, err)
	}
	if ms.known == nil {
		ms.known = map[string]knownPeer{}
	}
	ms.saved = data
	return ms
}

// save 把成员目录写进 people.json，定时调用。
func (ms *members) save() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	data, _ := json.MarshalIndent(ms.known, "", "  ")
	if bytes.Equal(data, ms.saved) {
		return
	}
	if err := store.WriteFileAtomic(ms.path, data); err != nil {
		log.Printf("保存成员目录失败：%v", err)
		return
	}
	ms.saved = data
}

// seen 记下一个成员在线。
func (ms *members) seen(d Device, v projectView) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	p := ms.m[d.ID]
	if p == nil {
		p = &member{}
		ms.m[d.ID] = p
	}
	p.active, p.lastSeen, p.files, p.noAuto = true, time.Now().UnixMilli(), v.Files, v.NoAuto
	ms.known[d.ID] = knownPeer{Name: d.Name, LastSeen: p.lastSeen, Version: d.Version}
}

// left 记下这台电脑不在这个项目里了（退出了项目），之后显示成离线。
func (ms *members) left(id string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if p := ms.m[id]; p != nil {
		p.active = false
	}
}

// 列表按快照替换。仅在有网页收起该成员时建索引，后续轮询无需逐项读取原片。
type peerCatalog struct {
	own    map[string]*media.VideoEntry
	copies []*media.VideoEntry
}

func (ms *members) setVideos(id string, videos []*media.VideoEntry) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if p := ms.m[id]; p != nil {
		p.videos = videos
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
	ms.rejected[peer+"/"+rec] = time.Now()
}

func (ms *members) rejectedRecently(peer, rec string) bool {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	t, ok := ms.rejected[peer+"/"+rec]
	return ok && time.Since(t) < rejectRetry
}

// peers 是这次运行见过的成员，按在线、昵称排序。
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
		d := devices[id]
		out = append(out, Peer{
			ID: id, Name: d.Name, Code: store.DeviceCode(id), Addr: d.Addr, Online: m.active && d.Online,
			LastSeen: m.lastSeen, Version: d.Version, Files: m.files, NoAuto: m.noAuto, Videos: m.videos, compact: m.compact,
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
// 以前见过的同事、批注记录里出现过的人。昵称取最新的：直接见到的和批注里的，哪个时间新用哪个。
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
	removed := map[string]bool{}
	pj.members.mu.Lock()
	for id, k := range pj.members.known {
		if k.Removed {
			removed[id] = true
			continue
		}
		p := get(id)
		p.Name, p.LastSeen, p.Version = k.Name, k.LastSeen, k.Version
	}
	pj.members.mu.Unlock()
	for _, x := range peers {
		if removed[x.ID] && !x.Online {
			continue
		}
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
			if removed[id] {
				continue
			}
			if p := byID[id]; p == nil || p.Name == "" || (!p.Online && r.Time > p.LastSeen) {
				get(id).Name = r.Name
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

// removePerson 把一个离线的人从成员列表里移除（比如离职的同事、不再用的电脑）。
// 写过的批注不受影响；他再上线时自动回到列表里。
func (pj *Project) removePerson(id string) error {
	if id == pj.app.me().ID {
		return errors.New("不能移除自己")
	}
	name := ""
	for _, p := range pj.peers() {
		if p.ID == id {
			if p.Online {
				return errors.New("对方在线，不能移除")
			}
			name = p.Name
		}
	}
	ms := pj.members
	ms.mu.Lock()
	k := ms.known[id]
	if strings.TrimSpace(k.Name) == "" {
		k.Name = name
	}
	k.Removed = true
	ms.known[id] = k
	delete(ms.m, id)
	ms.mu.Unlock()
	ms.save()
	return nil
}
