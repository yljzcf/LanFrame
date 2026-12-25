package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"lanreview/internal/store"
)

// 项目的验证码：码相同就是同一个项目。码由人设定、固定不变。
//
// 码和它的哈希都不发出去。两台电脑连上时先握手（/peer/hello）：发起的一方给一个随机数，对方对自己的每个项目
// 各算一个证明（用项目密钥对双方的随机数和设备 ID 做 HMAC）。发起方用自己的项目密钥核对，对上的就是共同的项目，
// 再算出这个项目的通行证，之后的请求都带着它；只有知道码的人才算得出来。没有共同项目的，看不出对方有哪些项目。
//
// 码是人起的，可能很简单，所以密钥用很慢的算法算（PBKDF2），拿着证明去一个个试码的代价很高。

const (
	codeMinLen  = 6
	codeMaxLen  = 64
	tokenHeader = "X-Project-Token"

	maxSessions = 4096
	sessionIdle = time.Hour
	proofBlock  = 8 // 证明的个数补成 8 的倍数，看不出参加了几个项目
)

// codeRounds 是 PBKDF2 的轮数，所有电脑要一样。只有测试里改小。
var codeRounds = 2_000_000

var (
	errNotMember = errors.New("对方不在这个项目里")
	errNoHello   = errors.New("对方的程序版本太旧，没有项目功能")
)

// normalizeCode 统一验证码的写法：不分大小写、全角半角，不管空格和看不见的字符（从聊天软件里复制时会带上）。
func normalizeCode(code string) (string, error) {
	s := strings.ToLower(strings.Map(func(r rune) rune {
		if r >= 0xFF01 && r <= 0xFF5E { // 全角的字母、数字、符号
			r -= 0xFEE0
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, code))
	if n := utf8.RuneCountInString(s); n < codeMinLen || n > codeMaxLen {
		return "", fmt.Errorf("验证码至少 %d 位，最多 %d 位（空格不算）", codeMinLen, codeMaxLen)
	}
	return s, nil
}

// projectKey 由验证码算出项目密钥。故意算得很慢（零点几秒），算好以后存在配置里。
func projectKey(code string) ([]byte, error) {
	s, err := normalizeCode(code)
	if err != nil {
		return nil, err
	}
	return pbkdf2.Key(sha256.New, s, []byte(appName+"|project"), codeRounds, 32)
}

func mac(key []byte, parts ...string) string {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s|", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// projectID 是项目标记，写在批注记录和共享文件夹里，本机也用它指代项目。
func projectID(key []byte) string { return mac(key, "id")[:16] }

type helloReq struct {
	ID    string `json:"id"`
	Nonce string `json:"nonce"`
}

type helloResp struct {
	ID     string   `json:"id"`
	Nonce  string   `json:"nonce"`
	Proofs []string `json:"proofs"`
}

func helloProof(key []byte, q helloReq, id, nonce string) string {
	return mac(key, "proof", q.ID, q.Nonce, id, nonce)
}

func helloToken(key []byte, q helloReq, id, nonce string) string {
	return mac(key, "token", q.ID, q.Nonce, id, nonce)
}

// sessions 是发给同事的通行证：通行证 -> 项目。只在内存里，程序重启后同事会重新握手。
type sessions struct {
	mu sync.Mutex
	m  map[string]*session
}

type session struct {
	project string
	used    time.Time
}

func newSessions() *sessions { return &sessions{m: map[string]*session{}} }

func (s *sessions) add(token, project string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= maxSessions {
		for t, x := range s.m {
			if time.Since(x.used) > sessionIdle {
				delete(s.m, t)
			}
		}
		if len(s.m) >= maxSessions {
			clear(s.m) // 有人在狂发握手请求。同事的通行证也没了，会自动重新握手
		}
	}
	s.m[token] = &session{project, time.Now()}
}

func (s *sessions) project(token string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.m[token]
	if x == nil {
		return ""
	}
	if time.Since(x.used) > sessionIdle {
		delete(s.m, token)
		return ""
	}
	x.used = time.Now()
	return x.project
}

// peerHello 回应握手：给自己的每个项目各算一个证明，同时记下对应的通行证。
func (a *App) peerHello(w http.ResponseWriter, r *http.Request) {
	var q helloReq
	if err := readJSON(r, &q); err != nil || !store.ValidDeviceID(q.ID) || len(q.Nonce) != 32 {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	resp := helloResp{ID: a.me().ID, Nonce: store.RandomHex(16), Proofs: []string{}}
	for _, pj := range a.active() {
		resp.Proofs = append(resp.Proofs, helloProof(pj.key, q, resp.ID, resp.Nonce))
		a.sessions.add(helloToken(pj.key, q, resp.ID, resp.Nonce), pj.id)
	}
	for len(resp.Proofs) == 0 || len(resp.Proofs)%proofBlock != 0 {
		resp.Proofs = append(resp.Proofs, store.RandomHex(sha256.Size))
	}
	slices.Sort(resp.Proofs) // 顺序也不透露什么
	writeJSON(w, resp)
}

// hello 和一台电脑握手，返回双方都有的项目的通行证（项目标记 -> 通行证）。
func (a *App) hello(ctx context.Context, id, addr string, keys [][]byte) (map[string]string, error) {
	q := helloReq{ID: a.me().ID, Nonce: store.RandomHex(16)}
	body, _ := json.Marshal(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/peer/hello", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, errNoHello
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s 握手返回 %d", addr, resp.StatusCode)
	}
	var h helloResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&h); err != nil {
		return nil, err
	}
	if h.ID != id {
		return nil, fmt.Errorf("%s 换了一台电脑", addr)
	}
	tokens := map[string]string{}
	for _, key := range keys {
		if slices.Contains(h.Proofs, helloProof(key, q, h.ID, h.Nonce)) {
			tokens[projectID(key)] = helloToken(key, q, h.ID, h.Nonce)
		}
	}
	return tokens, nil
}

// link 是和一台电脑握手的结果。
type link struct {
	rev, mine string            // 握手时对方和自己的项目版本号，变了（加了、归档了项目）就重新握手
	tokens    map[string]string // 共同的项目 -> 通行证
}

// connect 和一台电脑握手，记下共同的项目。rev 是对方的项目版本号，不知道时给空的，下次同步会再握手一次。
func (a *App) connect(ctx context.Context, id, addr, rev string) (*link, error) {
	l := &link{rev: rev, mine: a.rev()}
	var keys [][]byte
	for _, pj := range a.active() {
		keys = append(keys, pj.key)
	}
	var err error
	if l.tokens, err = a.hello(ctx, id, addr, keys); err != nil && !errors.Is(err, errNoHello) {
		return nil, err
	}
	a.peers.setLink(id, l)
	return l, nil
}

// peerDo 带着这个项目的通行证向同事的 /peer/ 接口要东西。
func (pj *Project) peerDo(ctx context.Context, c *http.Client, id, addr, path string, header http.Header) (*http.Response, error) {
	return pj.peerSend(ctx, c, id, addr, http.MethodGet, path, header, nil)
}

// peerSend 带着这个项目的通行证向同事的 /peer/ 接口发一个请求。通行证失效了（对方重启过）时重新握手，再试一次。
func (pj *Project) peerSend(ctx context.Context, c *http.Client, id, addr, method, path string, header http.Header, body []byte) (*http.Response, error) {
	a := pj.app
	for fresh := false; ; fresh = true {
		token := a.peers.token(id, pj.id)
		if token == "" || fresh {
			l, err := a.connect(ctx, id, addr, "")
			if err != nil {
				return nil, err
			}
			if token = l.tokens[pj.id]; token == "" {
				return nil, errNotMember
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		for k, v := range header {
			req.Header[k] = v
		}
		req.Header.Set(tokenHeader, token)
		resp, err := c.Do(req)
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
		resp.Body.Close()
		if fresh {
			return nil, errNotMember
		}
	}
}

func (pj *Project) peerBytes(ctx context.Context, id, addr, path string) ([]byte, error) {
	resp, err := pj.peerDo(ctx, pj.app.client, id, addr, path, nil)
	if err != nil {
		return nil, err
	}
	return readBody(resp, path)
}

func (pj *Project) peerJSON(ctx context.Context, id, addr, path string, v any) error {
	data, err := pj.peerBytes(ctx, id, addr, path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func readBody(resp *http.Response, what string) ([]byte, error) {
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s 返回 %d", what, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

// forPeer 是给同事的项目接口：按通行证找到是哪个项目，没有通行证、失效了、项目归档了的一律 401。
func (a *App) forPeer(h func(*Project, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pj := a.project(a.sessions.project(r.Header.Get(tokenHeader)))
		if pj == nil {
			http.Error(w, errNotMember.Error(), http.StatusUnauthorized)
			return
		}
		h(pj, w, r)
	}
}
