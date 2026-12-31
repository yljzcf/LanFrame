package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

// 看图写标签和提示词。用 Mac 自带的本地大模型，不联网，要 macOS 27、M 系列芯片，并且打开了 Apple 智能。
// 这台电脑能认就自己认；认不了的（旧系统、Windows），签上名送到管理员的电脑，由他代劳，他不在线时就由人手填。
//
//	POST /api/library/describe/{kind}   内容是一张图，网页先缩小过。kind：scene 场景的名称和标签，role 角色的标签，prompt 提示词
//
// 真正看图的是一个单独的小程序 lan-describe，和程序放在一起，源码在 tools/describe。写出来的只是草稿，由人改过再保存。

const (
	describeName  = "lan-describe"
	describeLimit = 60 * time.Second
	maxDescribe   = 6 << 20 // 送给管理员的图最大多少
	describeLine  = 30      // 最多排着几张
	describeDay   = 1000    // 一个同事一天最多请管理员认几张
)

var describeKinds = []string{"scene", "role", "prompt"}

var (
	errCannotSee = errors.New("这台电脑认不了图，管理员的电脑也不在线，请手动填写")
	errSeeBusy   = errors.New("正在认的图太多了，请稍后再试")
	errNotSeen   = errors.New("这张图没认出来，请手动填写")
)

type describer struct {
	checking sync.Mutex
	checked  time.Time

	mu      sync.Mutex
	can     bool
	client  *http.Client  // 排着队，很久才有结果，不限总时间
	line    chan struct{} // 一张张来：同时认几张更慢，还占内存
	waiting int
	day     string
	asked   map[string]int // 设备 -> 今天请管理员认了几张
}

func newDescriber() describer {
	return describer{client: peerClient(directTransport(), 0), line: make(chan struct{}, 1), asked: map[string]int{}}
}

// runDescribe 调用小程序。测试里换成假的
var runDescribe = func(ctx context.Context, arg string, pic []byte) ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(exe), describeName), arg)
	var out, bad bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(pic), &out, &bad
	if err := cmd.Run(); err != nil {
		return nil, errors.New(strings.TrimSpace(err.Error() + " " + bad.String()))
	}
	return out.Bytes(), nil
}

// canDescribe：这台电脑自己能不能认。用户可能刚升级系统、刚打开 Apple 智能，隔一阵再看一次。
func (a *App) canDescribe() bool {
	d := &a.describer
	d.checking.Lock()
	defer d.checking.Unlock()
	if time.Since(d.checked) > 10*time.Minute {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := runDescribe(ctx, "-check", nil)
		d.checked = time.Now()
		d.mu.Lock()
		d.can = err == nil
		d.mu.Unlock()
	}
	return d.sees()
}

// sees 是上次看的结果，不等。
func (d *describer) sees() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.can
}

func (a *App) describe(ctx context.Context, kind string, pic []byte) (map[string][]string, error) {
	d := &a.describer
	d.mu.Lock()
	if d.waiting >= describeLine {
		d.mu.Unlock()
		return nil, errSeeBusy
	}
	d.waiting++
	d.mu.Unlock()
	defer func() { d.mu.Lock(); d.waiting--; d.mu.Unlock() }()
	select {
	case d.line <- struct{}{}:
		defer func() { <-d.line }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, describeLimit)
	defer cancel()
	data, err := runDescribe(ctx, kind, pic)
	if err != nil {
		log.Printf("看图写标签没成：%v", err)
		return nil, errNotSeen
	}
	out := map[string][]string{}
	if json.Unmarshal(data, &out) != nil {
		return nil, errNotSeen
	}
	for k, list := range out { // 模型写的，当作别人写的内容收拾
		clean := []string{}
		for _, t := range list {
			if t = store.CleanName(t, map[bool]int{true: 1500, false: 24}[kind == "prompt"]); t != "" && !slices.Contains(clean, t) {
				clean = append(clean, t)
			}
		}
		out[k] = clean
	}
	return out, nil
}

func (a *App) apiDescribe(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if !slices.Contains(describeKinds, kind) {
		http.NotFound(w, r)
		return
	}
	pic, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDescribe))
	if err != nil || len(pic) == 0 {
		httpErr(w, errors.New("图片太大，认不了"), http.StatusBadRequest)
		return
	}
	if a.canDescribe() {
		out, err := a.describe(r.Context(), kind, pic)
		if err != nil {
			httpErr(w, err, http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, out)
		return
	}
	if a.isLibraryAdmin() {
		httpErr(w, errors.New("这台 Mac 认不了图：要 macOS 27，并且打开 Apple 智能"), http.StatusServiceUnavailable)
		return
	}
	body, err := json.Marshal(map[string][]byte{"pic": pic})
	if err != nil {
		reply(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*describeLimit)
	defer cancel()
	resp, err := a.askAdmin(ctx, "/peer/describe/"+kind, "describe-"+kind, body)
	if err != nil {
		httpErr(w, errCannotSee, http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode == http.StatusNotFound { // 管理员的程序还没更新
		httpErr(w, errCannotSee, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	w.Write(data)
}

// peerDescribe 替同事认。
func (a *App) peerDescribe(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	c := a.checkBigCall(w, r, "describe-"+kind, 2*maxDescribe)
	if c == nil {
		return
	}
	var b struct{ Pic []byte }
	if !slices.Contains(describeKinds, kind) || json.Unmarshal(c.Body, &b) != nil || len(b.Pic) == 0 {
		httpErr(w, errors.New("内容不对"), http.StatusBadRequest)
		return
	}
	if !a.canDescribe() {
		httpErr(w, errCannotSee, http.StatusServiceUnavailable)
		return
	}
	d, today := &a.describer, time.Now().Format(time.DateOnly)
	d.mu.Lock()
	if d.day != today {
		d.day, d.asked = today, map[string]int{}
	}
	d.asked[c.From]++
	many := d.asked[c.From] > describeDay
	d.mu.Unlock()
	if many {
		httpErr(w, errors.New("今天认得太多了，请明天再试，或者手动填写"), http.StatusTooManyRequests)
		return
	}
	out, err := a.describe(r.Context(), kind, b.Pic)
	if err != nil {
		httpErr(w, err, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, out)
}
