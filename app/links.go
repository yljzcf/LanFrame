package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

// 短链接（用户定的）。都从大家共用的地址打开，由管理员的电脑转到来访的人自己电脑上的程序；没装程序的，资产直接能看，审片的到引导页。
//
//	MOREnMO.local/AB12       一项资产，四位编码
//	MOREnMO.local/k7m2xq     审片里的一个文件，六位编码。要带的东西太长，由管理员的电脑记着
//	MOREnMO.local/j#加入码    邀请加入项目。# 后面的浏览器不会发出去，加入码谁都不用存
//
// 管理员的电脑不在线时，网页改用以前的长链接。转过去以后还是以前的样子（#v=…、#c=…），所以没更新的同事也打得开。

const (
	fileCodeLen = 6
	maxLinks    = 20000
	linkChars   = "23456789abcdefghjkmnpqrstuvwxyz" // 去掉了看着像的 0 o 1 l i
)

type fileLink struct {
	FP      string `json:"v"`
	Owner   string `json:"o"`
	Project string `json:"n"` // 项目名称，还没加入的人看得到是哪个项目
	Ref     string `json:"p"`
	Kind    string `json:"k,omitempty"` // image、audio，只给引导页用
	By      string `json:"u,omitempty"` // 谁分享的
	At      int64  `json:"at"`
}

func (l fileLink) same(x fileLink) bool {
	return l.FP == x.FP && l.Owner == x.Owner && l.Ref == x.Ref && l.By == x.By
}

func (l *fileLink) clean() bool {
	l.Project, l.By = store.CleanName(l.Project, 40), store.CleanName(l.By, store.MaxPersonName)
	return l.FP != "" && len(l.FP) <= 200 && len(l.Owner) <= 100 && len(l.Ref) <= 100 && (l.Kind == "" || l.Kind == "image" || l.Kind == "audio")
}

// hash 是转过去时写在 # 后面的，和以前的长链接一样。
func (l fileLink) hash() string {
	q := url.Values{"v": {l.FP}, "o": {l.Owner}, "n": {l.Project}, "p": {l.Ref}, "u": {l.By}}
	if l.Kind != "" {
		q.Set("k", l.Kind)
	}
	return "#" + q.Encode()
}

// linkBook 是管理员的电脑记着的文件链接。
type linkBook struct {
	mu   sync.Mutex
	read bool
	list map[string]fileLink
}

func (b *linkBook) load(path string) {
	if b.read {
		return
	}
	b.read, b.list = true, map[string]fileLink{}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &b.list)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("以前的短链接读不出来，从头记：%v", err)
	}
	if b.list == nil {
		b.list = map[string]fileLink{}
	}
}

func (a *App) linksPath() string { return filepath.Join(a.dataDir, "links.json") }

// shorten 给一个文件链接一个编码，同一个人分享同一个文件时还是原来的。
func (a *App) shorten(l fileLink) (string, error) {
	if !l.clean() {
		return "", errors.New("链接的内容不对")
	}
	b := &a.links
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load(a.linksPath())
	for code, x := range b.list {
		if x.same(l) {
			return code, nil
		}
	}
	for len(b.list) >= maxLinks { // 太多了，去掉最早的
		oldest := ""
		for code, x := range b.list {
			if oldest == "" || x.At < b.list[oldest].At {
				oldest = code
			}
		}
		delete(b.list, oldest)
	}
	code := newLinkCode()
	for b.list[code].FP != "" {
		code = newLinkCode()
	}
	l.At = time.Now().UnixMilli()
	b.list[code] = l
	if err := store.SaveJSON(a.linksPath(), b.list); err != nil {
		delete(b.list, code)
		return "", err
	}
	return code, nil
}

func newLinkCode() string {
	out := make([]byte, 0, fileCodeLen)
	for one := make([]byte, 1); len(out) < fileCodeLen; {
		rand.Read(one)
		if n := int(one[0]); n < 256/len(linkChars)*len(linkChars) { // 每个字符一样多
			out = append(out, linkChars[n%len(linkChars)])
		}
	}
	return string(out)
}

func (a *App) linkOf(code string) (fileLink, bool) {
	b := &a.links
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load(a.linksPath())
	l, ok := b.list[strings.ToLower(code)]
	return l, ok
}

func (a *App) peerLink(w http.ResponseWriter, r *http.Request) {
	c := a.checkCall(w, r, "link")
	if c == nil {
		return
	}
	var l fileLink
	if json.NewDecoder(bytes.NewReader(c.Body)).Decode(&l) != nil {
		httpErr(w, errors.New("链接的内容不对"), http.StatusBadRequest)
		return
	}
	for _, d := range a.peers.Snapshot() { // 名字以核对过的设备为准
		if d.ID == c.From && d.Name != "" {
			l.By = d.Name
		}
	}
	code, err := a.siteLink(l)
	if err != nil {
		httpErr(w, err, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]string{"code": code})
}

// siteLink：共用的地址现在打得开，才给短的。
func (a *App) siteLink(l fileLink) (string, error) {
	if a.sitePort.Load() == 0 {
		return "", errors.New("共用的地址现在打不开")
	}
	if l.FP == "" { // 邀请、资产不用记，只问打不打得开
		return "", nil
	}
	return a.shorten(l)
}

// apiShortLink 给网页一个短链接。内容是空的时只看共用的地址打不打得开。给不了时网页用长的。
func (a *App) apiShortLink(w http.ResponseWriter, r *http.Request) {
	var l fileLink
	if err := readJSON(r, &l); err != nil {
		httpErr(w, errors.New("链接的内容不对"), http.StatusBadRequest)
		return
	}
	l.By = a.config().Nickname
	code, err := "", error(nil)
	if a.isLibraryAdmin() {
		code, err = a.siteLink(l)
	} else {
		code, err = a.askLink(r.Context(), l)
	}
	if err != nil {
		httpErr(w, err, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]string{"code": code})
}

func (a *App) askLink(ctx context.Context, l fileLink) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	body, _ := json.Marshal(l)
	resp, err := a.askAdmin(ctx, "/peer/link", "link", body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var got struct{ Code string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<10)).Decode(&got) != nil || (l.FP != "" && !reFileCode.MatchString(got.Code)) {
		return "", errors.New("管理员的电脑给不了短链接") // 还没更新，或者共用的地址打不开
	}
	return got.Code, nil
}

var (
	reAssetCode = regexp.MustCompile(`^[0-9A-Za-z]{4}$`)
	reFileCode  = regexp.MustCompile(`^[0-9A-Za-z]{6}$`)
)

// openShort 是 MOREnMO.local/编码 。
func (a *App) openShort(w http.ResponseWriter, r *http.Request) {
	code, port := r.PathValue("code"), a.libraryPortOf(r)
	w.Header().Set("Cache-Control", "no-store")
	home := "http://localhost:" + strconv.Itoa(port) + "/"
	if reAssetCode.MatchString(code) {
		to := "/"
		if port != 0 {
			to = home
		}
		http.Redirect(w, r, to+"#/c/"+strings.ToUpper(code), http.StatusFound)
		return
	}
	l, ok := a.linkOf(code)
	if !reFileCode.MatchString(code) || !ok {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if port = cmp.Or(port, a.visitorAppPort(r)); port != 0 {
		http.Redirect(w, r, "http://localhost:"+strconv.Itoa(port)+"/"+l.hash(), http.StatusFound)
		return
	}
	http.Redirect(w, r, a.guideAt(r)+l.hash(), http.StatusFound)
}

// guideAt 是这台电脑上引导页的地址，页面在程序自己的端口上。
func (a *App) guideAt(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(a.port)) + "/"
}

// openInvite 是 MOREnMO.local/j ：加入码在 # 后面，只有网页看得到，由 join.js 转过去。
func (a *App) openInvite(w http.ResponseWriter, r *http.Request) {
	to := a.guideAt(r)
	if port := cmp.Or(a.libraryPortOf(r), a.visitorAppPort(r)); port != 0 {
		to = "http://localhost:" + strconv.Itoa(port) + "/"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	joinTmpl.Execute(w, map[string]string{"To": to})
}
