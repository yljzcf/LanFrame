package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"

	"lanreview/internal/store"
)

// 手机评分：网页由管理员的电脑提供，地址是 /rate。
//
// 手机上没有程序，认不出是谁，所以要绑定一次：在自己电脑的评分页点「手机评分」，这台电脑生成一个只能用一次的码，
// 写在二维码里，只把码的哈希签名告诉管理员的电脑。手机扫了，拿码换成长期的凭证，存在浏览器的 Cookie 里。
// 管理员的电脑只存凭证的哈希。

const (
	phoneCookie = "moremo_rate"
	inviteLife  = 10 * time.Minute
	maxPhones   = 10 // 一个人最多绑几台
)

type boundPhone struct {
	ID     string `json:"id"`
	Device string `json:"device"` // 是谁的，电脑的设备 ID
	Hash   string `json:"hash"`   // 凭证的哈希
	Name   string `json:"name"`   // iPhone、安卓手机……
	At     int64  `json:"at"`
	Last   int64  `json:"last"`
}

type phoneBook struct {
	mu    sync.Mutex
	path  string
	list  []boundPhone
	codes map[string]phoneCode // 码的哈希 -> 是谁的
}

type phoneCode struct {
	device string
	until  time.Time
}

func newPhoneBook(dataDir string) *phoneBook {
	b := &phoneBook{path: filepath.Join(dataDir, "rating-phones.json"), codes: map[string]phoneCode{}}
	store.LoadJSON(b.path, &b.list) // 读不出来就让大家重新扫一次
	return b
}

// phoneBase 是管理员的电脑回答的：手机打开哪个地址、多久以内有效。
type phoneBase struct {
	Base  string `json:"base"`
	Until int64  `json:"until"`
}

// phoneInvite 是给网页显示的二维码。
type phoneInvite struct {
	phoneBase
	QR   string `json:"qr"`
	URL  string `json:"url"`
	code string
}

func newInvite() *phoneInvite { return &phoneInvite{code: store.RandomHex(10)} }

func (in *phoneInvite) fill(answer []byte) error {
	if json.Unmarshal(answer, &in.phoneBase) != nil || !strings.HasPrefix(in.Base, "http://") {
		return errors.New("管理员的电脑回答得不对，请稍后再试")
	}
	return in.draw()
}

func (in *phoneInvite) draw() error {
	in.URL = in.Base + "/rate#k=" + in.code
	img, err := qr.Encode(in.URL, qr.M)
	if err != nil {
		return err
	}
	img.Scale = 8
	in.QR = "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.PNG())
	return nil
}

// invite 收下一个码的哈希。同一个人只有最新的那个有效。
func (b *phoneBook) invite(device, code, base string) (*phoneBase, error) {
	if len(code) != 64 {
		return nil, errors.New("二维码不对，请重新打开")
	}
	until := time.Now().Add(inviteLife)
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, c := range b.codes {
		if c.device == device || time.Now().After(c.until) {
			delete(b.codes, k)
		}
	}
	b.codes[code] = phoneCode{device, until}
	return &phoneBase{Base: base, Until: until.UnixMilli()}, nil
}

func hashOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// bind 用扫到的码换长期的凭证。码只能用一次。
func (b *phoneBook) bind(code, name string) (token string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := hashOf(code)
	c, ok := b.codes[key]
	delete(b.codes, key)
	if !ok || time.Now().After(c.until) {
		return "", errors.New("这个二维码已经用过或者过期了，请在电脑上重新打开一个")
	}
	token = store.RandomHex(32)
	now := time.Now().UnixMilli()
	next := append(slices.Clone(b.list), boundPhone{ID: store.RandomHex(6), Device: c.device, Hash: hashOf(token), Name: name, At: now, Last: now})
	n := 0
	next = slices.DeleteFunc(next, func(p boundPhone) bool { // 绑得太多时去掉最早的
		if p.Device != c.device {
			return false
		}
		n++
		return n <= countOf(next, c.device)-maxPhones
	})
	if err := store.SaveJSON(b.path, next); err != nil {
		return "", err
	}
	b.list = next
	return token, nil
}

func countOf(list []boundPhone, device string) (n int) {
	for _, p := range list {
		if p.Device == device {
			n++
		}
	}
	return n
}

// who 认出带着凭证来的手机是谁的。
func (b *phoneBook) who(token string) string {
	if token == "" {
		return ""
	}
	h := hashOf(token)
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.list {
		if b.list[i].Hash == h {
			if now := time.Now().UnixMilli(); now-b.list[i].Last > 3600_000 { // 上次用的时间，不用每次都写硬盘
				b.list[i].Last = now
				store.SaveJSON(b.path, b.list)
			}
			return b.list[i].Device
		}
	}
	return ""
}

type phoneView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	At   int64  `json:"at"`
	Last int64  `json:"last"`
}

func (b *phoneBook) of(device string) []phoneView {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []phoneView{}
	for _, p := range b.list {
		if p.Device == device {
			out = append(out, phoneView{p.ID, p.Name, p.At, p.Last})
		}
	}
	return out
}

func (b *phoneBook) unbind(device, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(b.list), func(p boundPhone) bool { return p.Device == device && p.ID == id })
	if len(next) == len(b.list) {
		return nil
	}
	if err := store.SaveJSON(b.path, next); err != nil {
		return err
	}
	b.list = next
	return nil
}

// phoneURL 是手机打开的地址。用内网地址，不用 moreandmo.local：有的安卓手机打不开 .local。
func (a *App) phoneURL() (string, error) {
	port := int(a.sitePort.Load())
	addrs := a.lanAddrs()
	switch {
	case port == 0 && !a.opened():
		return "", errors.New("资产库开放以后，才能用手机评分")
	case port == 0 || len(addrs) == 0:
		return "", errors.New("管理员的电脑还没有打开手机网页，或者没有连上网络，请稍后再试")
	case port == 80:
		return "http://" + addrs[0], nil
	}
	return "http://" + net.JoinHostPort(addrs[0], strconv.Itoa(port)), nil
}

// phoneName 从浏览器的自我介绍里认出是什么手机。
func phoneName(agent string) string {
	for _, x := range [][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "安卓手机"}, {"Macintosh", "Mac"}, {"Windows", "Windows 电脑"}} {
		if strings.Contains(agent, x[0]) {
			return x[1]
		}
	}
	return "手机"
}

var errUnbound = errors.New("在自己电脑的资产库里打开「评分」，点「手机评分」，用手机扫二维码")

// ratePhoneRoutes 是手机网页的接口，挂在只读网页的服务上。
func (a *App) ratePhoneRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /rate", func(w http.ResponseWriter, r *http.Request) { servePage(w, "rate.html") })
	api := http.NewServeMux()
	api.HandleFunc("POST /rate/api/bind", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Code string `json:"code"`
		}
		if err := readJSON(r, &b); err != nil {
			reply(w, errUnbound)
			return
		}
		token, err := a.rater.phones.bind(b.Code, phoneName(r.UserAgent()))
		if err != nil {
			reply(w, err)
			return
		}
		log.Printf("绑定了一台评分用的手机")
		http.SetCookie(w, &http.Cookie{Name: phoneCookie, Value: token, Path: "/rate", MaxAge: 400 * 86400, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		reply(w, nil)
	})
	api.HandleFunc("POST /rate/api/{op}", func(w http.ResponseWriter, r *http.Request) {
		who := ""
		if c, err := r.Cookie(phoneCookie); err == nil {
			who = a.rater.phones.who(c.Value)
		}
		if who == "" {
			httpErr(w, errUnbound, http.StatusUnauthorized)
			return
		}
		op := r.PathValue("op")
		if op != "next" && op != "fail" && op != "mine" { // 绑定、解除只能在电脑上做
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRateBody))
		if err != nil {
			reply(w, err)
			return
		}
		a.answerRate(w, who, op, body)
	})
	mux.Handle("/rate/api/", ownPageOnly(api))
}
