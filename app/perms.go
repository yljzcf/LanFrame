package main

import (
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"lanreview/internal/platform"
)

// 系统权限：Mac 的本地网络、文件夹访问，和防火墙。询问框都由系统一个个弹，程序只能触发、看结果、打开对应的设置。
//
// 第一次打开时先只在本机监听，也不找同事，系统什么都不会问；用户在引导页上点了“开始”，再集中触发。
// 之后定时看有没有哪一项没开，没开的话网页顶部会提示。

// lanHost 是给同事连的监听地址，空的是所有网卡。开发时用 -ldflags "-X main.lanHost=127.0.0.1" 换成只在本机，
// 测试实例就不会让系统弹出防火墙询问。
var lanHost = ""

const (
	permWait      = 1500 * time.Millisecond // 看一次本地网络最多等多久
	permAskFolder = time.Minute             // 等用户回答文件夹的询问，不回答就先问下一项
)

// permItem 是一项权限现在的情况，给网页看。
type permItem struct {
	ID    string             `json:"id"`
	State platform.PermState `json:"state"`
}

type perms struct {
	asked chan struct{}                      // 问过权限以后关掉，找同事的循环等着它
	check func(id string) platform.PermState // 看一项，测试里换掉
	next  chan net.Listener                  // 换成对局域网开放的监听，见 serve

	mu         sync.Mutex
	asking     bool
	saveFailed bool // 本次运行已经问过，只需重试写配置
	busy       map[string]bool
	state      map[string]platform.PermState
	inbound    bool         // 有别的电脑连进来过，防火墙一定是通的
	ln         net.Listener // 现在的监听
}

func newPerms(a *App) *perms {
	p := &perms{
		asked: make(chan struct{}), next: make(chan net.Listener, 1),
		busy: map[string]bool{}, state: map[string]platform.PermState{},
	}
	p.check = a.checkPerm
	if !a.cfg.needPerms() {
		close(p.asked)
	}
	return p
}

// needPerms：第一次打开，还没问过权限。
func (c Config) needPerms() bool {
	return !c.PermsAsked && c.Nickname == "" && len(platform.PermKinds) > 0
}

// listenAddr 是程序监听的地址：没问过权限时只在本机。
func listenAddr(c Config, port int) string {
	if c.needPerms() {
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	}
	return net.JoinHostPort(lanHost, strconv.Itoa(port))
}

// serve 一直提供服务。问权限时监听会换成对局域网开放的（见 openLAN），正在处理的请求不受影响。
func (a *App) serve(ln net.Listener) {
	h := a.routes()
	for {
		a.perms.mu.Lock()
		a.perms.ln = ln
		a.perms.mu.Unlock()
		err := http.Serve(ln, h)
		select {
		case ln = <-a.perms.next:
		case <-time.After(10 * time.Second):
			log.Fatal(err)
		}
	}
}

// openLAN 把只在本机的监听换成对局域网开放的，系统防火墙会在这时询问。
func (a *App) openLAN() error {
	a.perms.mu.Lock()
	ln := a.perms.ln
	a.perms.mu.Unlock()
	if ln == nil {
		return nil
	}
	local := ln.Addr().String()
	ln.Close()
	var err error
	for _, addr := range []string{net.JoinHostPort(lanHost, strconv.Itoa(a.port)), local} {
		for range 10 {
			next, e := net.Listen("tcp", addr)
			if e == nil {
				a.perms.next <- next
				return err // 换不成、退回只在本机时，是换不成的原因
			}
			err = e
			time.Sleep(200 * time.Millisecond)
		}
	}
	return err
}

// askPerms 集中触发系统的询问：先是文件夹（系统会等用户回答），再是防火墙，最后是本地网络。
func (a *App) askPerms() {
	p := a.perms
	p.mu.Lock()
	start := !p.asking && a.config().needPerms()
	retry := p.saveFailed
	p.asking = p.asking || start
	p.mu.Unlock()
	if !start {
		a.checkPerms()
		return
	}
	go func() {
		if !retry {
			done := make(chan struct{})
			go func() {
				a.updatePerm(platform.PermFolder)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(permAskFolder):
			}
			if err := a.openLAN(); err != nil {
				log.Printf("没能对局域网开放：%v", err)
			}
			close(p.asked)
		}
		err := a.editConfig(func(c *Config) { c.PermsAsked = true })
		if err != nil {
			log.Printf("保存设置失败：%v", err)
		}
		p.mu.Lock()
		p.asking, p.saveFailed = false, err != nil
		p.mu.Unlock()
		a.checkPerms()
	}()
}

// checkPerms 重新看一遍每一项，在后台进行，结果从 permItems 拿。还没问过的不看，看了系统就会弹出询问。
func (a *App) checkPerms() {
	select {
	case <-a.perms.asked:
	default:
		return
	}
	for _, id := range platform.PermKinds {
		go a.updatePerm(id)
	}
}

// updatePerm 看一项并记下结果，同一项同时只看一次。
func (a *App) updatePerm(id string) {
	p := a.perms
	p.mu.Lock()
	if p.busy[id] || !slices.Contains(platform.PermKinds, id) {
		p.mu.Unlock()
		return
	}
	p.busy[id] = true
	p.mu.Unlock()
	s := p.check(id)
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.busy, id)
	if old := p.state[id]; old != s && (old != "" || s != platform.PermOK) {
		log.Printf("权限 %s：%s", id, s)
	}
	p.state[id] = s
}

func (a *App) checkPerm(id string) platform.PermState {
	switch id {
	case platform.PermFolder:
		return a.folderPerm()
	case platform.PermNetwork:
		// 随便一个同网段的地址，不会真的发东西过去
		for _, ip := range a.lanAddrs() {
			b := net.ParseIP(ip).To4()
			last := byte(1)
			if b[3] == last {
				last = 2
			}
			return platform.LocalNetwork(net.IPv4(b[0], b[1], b[2], last).String(), permWait)
		}
		return platform.PermUnknown // 没连局域网
	case platform.PermFirewall:
		return platform.Firewall()
	}
	return platform.PermUnknown
}

// folderPerm 看打不打得开共享文件夹。还没有项目时看桌面：大家一般把共享文件夹放在那里，选文件夹时也要列出来。
func (a *App) folderPerm() platform.PermState {
	var dirs []string
	for _, pj := range a.active() {
		dirs = append(dirs, pj.config().ShareDir)
	}
	if root := a.config().LibraryDir; root != "" {
		dirs = append(dirs, root)
	}
	if len(dirs) == 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			return platform.PermUnknown
		}
		dirs = []string{filepath.Join(home, "Desktop")}
	}
	for _, dir := range dirs {
		f, err := os.Open(dir)
		if err == nil {
			_, err = f.Readdirnames(1)
			f.Close()
		}
		if errors.Is(err, fs.ErrPermission) {
			return platform.PermDenied
		}
	}
	return platform.PermOK // 文件夹不在了之类的不是权限问题，另有提示
}

// permItems 是每一项现在的情况。
func (a *App) permItems() []permItem {
	p := a.perms
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []permItem{}
	for _, id := range platform.PermKinds {
		s := p.state[id]
		if s == "" {
			s = platform.PermUnknown
		}
		if id == platform.PermFirewall && p.inbound {
			s = platform.PermOK
		}
		out = append(out, permItem{id, s})
	}
	return out
}

// permLoop 定时看权限：都开着时一分钟看一次，有没开的 5 秒看一次，用户开了以后提示很快消失。
func (a *App) permLoop() {
	for {
		a.checkPerms()
		wait := time.Minute
		for i := 0; i < int(wait/(5*time.Second)); i++ {
			time.Sleep(5 * time.Second)
			if slices.ContainsFunc(a.permItems(), func(x permItem) bool { return x.State == platform.PermDenied }) {
				break
			}
		}
	}
}

// noteInbound 记下有别的电脑连进来过。
func (a *App) noteInbound(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			a.perms.mu.Lock()
			known := a.perms.inbound
			a.perms.mu.Unlock()
			if ip := net.ParseIP(host); !known && ip != nil && !ip.IsLoopback() && !slices.Contains(a.lanAddrs(), ip.String()) {
				a.perms.mu.Lock()
				a.perms.inbound = true
				a.perms.mu.Unlock()
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) permsView() map[string]any {
	need := a.config().needPerms()
	a.perms.mu.Lock()
	// 问过以后，还有哪一项没看出结果的，也算还在问
	asking := a.perms.asking || (!need && len(a.perms.state) < len(platform.PermKinds))
	failed := a.perms.saveFailed
	a.perms.mu.Unlock()
	return map[string]any{"need": need, "asking": asking, "saveFailed": failed, "items": a.permItems()}
}

// apiPerms：ask 触发系统的询问，check 重新看一遍，open 打开系统设置里对应的那一页。
func (a *App) apiPerms(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("action") {
	case "ask":
		a.askPerms()
	case "check":
		a.checkPerms()
	case "open":
		var body struct{ ID string }
		if err := readJSON(r, &body); err != nil {
			httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
			return
		}
		if err := platform.OpenPermSettings(body.ID); err != nil {
			httpErr(w, errors.New("没能打开系统设置，请自己打开"), http.StatusBadRequest)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	writeJSON(w, a.permsView())
}
