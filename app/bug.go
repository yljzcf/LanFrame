package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"lanreview/internal/store"
)

// “提个bug”：谁都能写，发到 Lark 群，带上用户名、发送时间、程序版本和电脑系统。
//
//	POST /api/bug  {text, page}  本机网页提交，返回 {sent, why}
//	POST /peer/bug               同事的程序送来，签了名，由管理员的电脑转发
//
// 群机器人的地址相当于密码，只存在管理员的电脑上，所以同事的先送到那里。管理员没开机、断网时先存在自己的电脑上，
// 过一会儿再试，时间写的是提交的时间。同一条带着编号，回应丢了再送一次时不会发两遍。

const (
	bugFile  = "bugs.json"
	maxBug   = 1000 // 字
	maxBugs  = 20   // 没发出去的最多存这么多，一个人一小时里也最多转发这么多
	bugRetry = time.Minute
)

type bugReport struct {
	ID      string `json:"id"`
	At      int64  `json:"at"`
	Name    string `json:"name"`
	Text    string `json:"text"`
	Page    string `json:"page"` // assets 是资产库，别的是审片
	Version string `json:"version"`
	OS      string `json:"os"`
}

type bugs struct {
	mu     sync.Mutex // 管 list，写文件时也拿着
	list   []bugReport
	loaded bool

	sending sync.Mutex // 一次只有一个在发，按提交的先后
	tried   time.Time

	gotMu sync.Mutex
	got   map[string]map[string]time.Time // 管理员：每个人一小时里送来的，编号 -> 时间
}

func (a *App) bugPath() string { return filepath.Join(a.dataDir, bugFile) }

// waitingBugs 是还没发出去的，先提交的在前。
func (a *App) waitingBugs() []bugReport {
	b := &a.bugs
	b.mu.Lock()
	defer b.mu.Unlock()
	a.loadBugsLocked()
	return append([]bugReport{}, b.list...)
}

func (a *App) loadBugsLocked() {
	if b := &a.bugs; !b.loaded {
		b.loaded = true
		store.LoadJSON(a.bugPath(), &b.list) // 没有或者坏了，就当没有
	}
}

func (a *App) changeBugs(change func([]bugReport) ([]bugReport, error)) error {
	b := &a.bugs
	b.mu.Lock()
	defer b.mu.Unlock()
	a.loadBugsLocked()
	next, err := change(append([]bugReport{}, b.list...))
	if err != nil {
		return err
	}
	if err := store.SaveJSON(a.bugPath(), next); err != nil {
		return err
	}
	b.list = next
	return nil
}

func (a *App) apiBug(w http.ResponseWriter, r *http.Request) {
	var in struct{ Text, Page string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		httpErr(w, errors.New("没有收到内容，请再试一次"), http.StatusBadRequest)
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	switch n := utf8.RuneCountInString(in.Text); {
	case n == 0:
		httpErr(w, errors.New("请写下遇到的问题"), http.StatusBadRequest)
		return
	case n > maxBug:
		httpErr(w, fmt.Errorf("最多写 %d 个字", maxBug), http.StatusBadRequest)
		return
	}
	x := bugReport{ID: store.RandomHex(8), At: time.Now().UnixMilli(), Name: a.config().Nickname, Text: in.Text, Page: in.Page, Version: version, OS: runtime.GOOS}
	err := a.changeBugs(func(list []bugReport) ([]bugReport, error) { // 先存下来再发，发到一半退出也不会丢
		if len(list) >= maxBugs {
			return nil, fmt.Errorf("还有 %d 条没发出去，等它们发出以后再写", len(list))
		}
		return append(list, x), nil
	})
	if err != nil {
		reply(w, err)
		return
	}
	out := map[string]any{"sent": true}
	if err := a.sendBugs(r.Context()); err != nil {
		out = map[string]any{"sent": false, "why": err.Error()}
	}
	writeJSON(w, out)
}

// retryBugs 在后台接着发没发出去的。
func (a *App) retryBugs(now time.Time) {
	if len(a.waitingBugs()) == 0 {
		return
	}
	a.bugs.sending.Lock()
	wait := now.Sub(a.bugs.tried) < bugRetry
	a.bugs.sending.Unlock()
	if !wait {
		a.sendBugs(context.Background())
	}
}

// sendBugs 按先后一条条发，发不出去就停在那一条，返回原因。
func (a *App) sendBugs(ctx context.Context) error {
	a.bugs.sending.Lock()
	defer a.bugs.sending.Unlock()
	a.bugs.tried = time.Now()
	for _, x := range a.waitingBugs() {
		if err := a.sendBug(ctx, x); err != nil {
			return err
		}
		if err := a.changeBugs(func(list []bugReport) ([]bugReport, error) {
			for i, y := range list {
				if y.ID == x.ID {
					return append(list[:i], list[i+1:]...), nil
				}
			}
			return list, nil
		}); err != nil {
			log.Printf("提的 bug 发出去了，但没能记下来：%v", err)
			return nil
		}
	}
	return nil
}

func (a *App) sendBug(ctx context.Context, x bugReport) error {
	if a.isLibraryAdmin() {
		return a.postBug(a.me().ID, x)
	}
	body, err := json.Marshal(x)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := a.askAdmin(ctx, "/peer/bug", "bug", body)
	if err != nil {
		return errors.New("管理员的电脑现在不在线")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return errors.New("管理员的电脑还没有更新")
	}
	why, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	return errors.New(strings.TrimSpace(string(why)))
}

// postBug 在管理员的电脑上发到群里。from 是核对过签名的设备。
func (a *App) postBug(from string, x bugReport) error {
	hook := a.config().Webhook
	if hook == "" {
		return errors.New("管理员还没有设好群通知")
	}
	text := strings.TrimSpace(x.Text)
	if text == "" || utf8.RuneCountInString(text) > maxBug || len(x.ID) > 64 || len(x.Version) > 40 {
		return errors.New("内容不对，请重新提交")
	}
	b, now := &a.bugs, time.Now()
	b.gotMu.Lock()
	defer b.gotMu.Unlock() // 发的时候也拿着：同一条同时送来两次，只发一次
	mine := b.got[from]
	for id, at := range mine {
		if now.Sub(at) > time.Hour {
			delete(mine, id)
		}
	}
	if _, again := mine[x.ID]; again {
		return nil
	}
	if len(mine) >= maxBugs {
		return errors.New("一小时里提得太多了，过一会儿会自动再发")
	}
	name := store.CleanName(x.Name, store.MaxPersonName)
	for _, d := range a.peers.Snapshot() { // 名字以核对过的设备为准
		if d.ID == from && d.Name != "" {
			name = d.Name
		}
	}
	at := time.UnixMilli(x.At)
	if at.After(now) { // 他的电脑时间快了
		at = now
	}
	page, system := "审片", x.OS
	if x.Page == "assets" {
		page = "资产库"
	}
	switch x.OS {
	case "darwin":
		system = "Mac"
	case "windows":
		system = "Windows"
	default:
		system = "其他系统"
	}
	lines := []string{text, "", name + "（" + store.DeviceCode(from)[:4] + "） · " + at.Format("2006-01-02 15:04"), page + " · " + store.CleanName(x.Version, 40) + " · " + system}
	if err := postGroup(hook, name+" 提了个 bug", lines); err != nil {
		log.Printf("提的 bug 没有转发到群里：%v", err)
		return err
	}
	if mine == nil {
		mine = map[string]time.Time{}
		if b.got == nil {
			b.got = map[string]map[string]time.Time{}
		}
		b.got[from] = mine
	}
	mine[x.ID] = now
	return nil
}

func (a *App) peerBug(w http.ResponseWriter, r *http.Request) {
	c := a.checkCall(w, r, "bug")
	if c == nil {
		return
	}
	var x bugReport
	if json.NewDecoder(bytes.NewReader(c.Body)).Decode(&x) != nil {
		httpErr(w, errors.New("内容不对，请重新提交"), http.StatusBadRequest)
		return
	}
	if err := a.postBug(c.From, x); err != nil {
		httpErr(w, err, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// ---- 签了名、送给管理员的请求，评分也用 ----

var errNoAdmin = errors.New("管理员的电脑不在线")

// askAdmin 把请求签上名送到管理员的电脑。两边的时间差太多时，照他说的时间对准了再来一次。
func (a *App) askAdmin(ctx context.Context, path, op string, body []byte) (*http.Response, error) {
	var admin *Device
	for _, d := range a.peers.Snapshot() {
		if d.ID == libraryAdmin && d.Online {
			admin = &d
		}
	}
	if admin == nil {
		return nil, errNoAdmin
	}
	resp, err := a.callAdmin(ctx, *admin, path, op, body)
	if err == nil && resp.StatusCode == http.StatusConflict && resp.Header.Get(timeHeader) != "" {
		if at, e := strconv.ParseInt(resp.Header.Get(timeHeader), 10, 64); e == nil {
			resp.Body.Close()
			a.rater.ahead.Store(at - time.Now().UnixMilli())
			resp, err = a.callAdmin(ctx, *admin, path, op, body)
		}
	}
	return resp, err
}
