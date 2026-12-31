package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 大家用的什么电脑：每个人的程序版本和系统版本，只告诉管理员，别的同事看不到。用来判断谁能自己认图、谁该升级。
//
//	POST /peer/about          同事的程序签上名，把自己的情况告诉管理员的电脑：连上时、变了时、每隔 6 小时一次
//	GET  /api/library/devices 管理员看的列表

const (
	aboutFile  = "devices.json"
	aboutEvery = 6 * time.Hour
	maxAbout   = 500
)

type deviceAbout struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Sees    bool   `json:"sees"` // 能自己认图
	At      int64  `json:"at"`
}

type aboutBook struct {
	mu     sync.Mutex
	loaded bool
	list   map[string]deviceAbout
	told   deviceAbout // 上次告诉管理员的
	next   time.Time
}

func (a *App) aboutMe() deviceAbout {
	return deviceAbout{Name: a.config().Nickname, Version: version, OS: platform.OSVersion(), Arch: runtime.GOARCH, Sees: a.canDescribe()}
}

// tellAbout 在后台告诉管理员。
func (a *App) tellAbout(now time.Time) {
	if a.isLibraryAdmin() || a.config().Nickname == "" {
		return
	}
	b := &a.about
	b.mu.Lock()
	wait := now.Before(b.next)
	if !wait {
		b.next = now.Add(time.Minute) // 没送到的，一分钟后再试
	}
	b.mu.Unlock()
	if wait {
		return
	}
	body, err := json.Marshal(a.aboutMe())
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := a.askAdmin(ctx, "/peer/about", "about", body)
	if err != nil {
		return
	}
	resp.Body.Close()
	b.mu.Lock()
	b.next = now.Add(aboutEvery)
	b.mu.Unlock()
}

func (a *App) aboutLocked() map[string]deviceAbout {
	if b := &a.about; !b.loaded {
		b.loaded, b.list = true, map[string]deviceAbout{}
		store.LoadJSON(filepath.Join(a.dataDir, aboutFile), &b.list) // 没有或者坏了，等大家再告诉一遍
	}
	return a.about.list
}

func (a *App) peerAbout(w http.ResponseWriter, r *http.Request) {
	c := a.checkCall(w, r, "about")
	if c == nil {
		return
	}
	var x deviceAbout
	if json.NewDecoder(bytes.NewReader(c.Body)).Decode(&x) != nil {
		httpErr(w, errors.New("内容不对"), http.StatusBadRequest)
		return
	}
	x.Name, x.Version, x.OS, x.Arch = store.CleanName(x.Name, store.MaxPersonName), store.CleanName(x.Version, 20), store.CleanName(x.OS, 60), store.CleanName(x.Arch, 20)
	x.At = time.Now().UnixMilli()
	b := &a.about
	b.mu.Lock()
	defer b.mu.Unlock()
	list := a.aboutLocked()
	if _, ok := list[c.From]; !ok && len(list) >= maxAbout {
		httpErr(w, errors.New("记的电脑太多了"), http.StatusServiceUnavailable)
		return
	}
	list[c.From] = x
	if err := store.SaveJSON(filepath.Join(a.dataDir, aboutFile), list); err != nil {
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

type deviceView struct {
	ID     string `json:"id"`
	Code   string `json:"code"`
	Online bool   `json:"online"`
	deviceAbout
}

// apiDevices 列出见过的电脑。还没更新、没告诉过系统版本的，只有程序版本。
func (a *App) apiDevices(w http.ResponseWriter, _ *http.Request) {
	if !a.isLibraryAdmin() {
		httpErr(w, errAdmin, http.StatusForbidden)
		return
	}
	mine := a.aboutMe()
	mine.At = time.Now().UnixMilli()
	me := a.me().ID
	all := map[string]deviceView{me: {ID: me, Online: true, deviceAbout: mine}}
	a.about.mu.Lock()
	for id, x := range a.aboutLocked() {
		all[id] = deviceView{ID: id, deviceAbout: x}
	}
	a.about.mu.Unlock()
	for _, d := range a.peers.Snapshot() {
		x := all[d.ID]
		x.ID, x.Online = d.ID, d.Online
		if d.ID == me {
			continue
		}
		x.Name = cmp.Or(d.Name, x.Name)
		x.Version = cmp.Or(d.Version, x.Version)
		all[d.ID] = x
	}
	out := []deviceView{}
	for _, x := range all {
		x.Code = store.DeviceCode(x.ID)
		out = append(out, x)
	}
	slices.SortFunc(out, func(x, y deviceView) int {
		return cmp.Or(cmp.Compare(btoi(y.Online), btoi(x.Online)), strings.Compare(x.Name, y.Name), strings.Compare(x.ID, y.ID))
	})
	writeJSON(w, out)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
