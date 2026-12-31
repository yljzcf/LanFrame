package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 见过的电脑，和它们之间的同步。怎么发现它们见 discovery.go，握手见 auth.go，每个项目的成员见 members.go。
//
//   - 平时每 10 秒和每台在线的电脑同步一轮（syncPeer）。先问版本号，没变就到此为止，一轮不到 1 KB；
//     变了才取对应的清单，批注记录只取新增的。
//   - 本机有新东西时不等下一轮（news）：告诉在线的成员来取；他连不过来的，由这边送过去（pushTo）。
//   - 从同事那里收到的不再转告，靠平时那一轮带到，和谁都连得通的人就成了中转。

// protocol 是两台电脑之间传东西的格式版本，一样才能互通。改了格式、旧的程序看不懂时加 1，
// 这时旧版本必须更新才能继续同步（见 update.go 的 Must），发布说明里也要写明不兼容。
const protocol = 1

const (
	onlineTimeout = 25 * time.Second // 这么久没有动静就算离线
	syncEvery     = 10 * time.Second // 平时多久和在线的同步一轮
	offlineEvery  = 30 * time.Second // 离线的多久试一次
	dialTimeout   = 3 * time.Second  // 局域网里 3 秒还连不上，就是连不上
	infoTimeout   = 5 * time.Second  // 问基本信息最多等这么久
	idleTimeout   = 20 * time.Second // 传图片时这么久没有一点进展就算断了
	newsDelay     = 300 * time.Millisecond
	roundGap      = 200 * time.Millisecond // 接连两轮之间歇一下
	// 没收下的（记录校验不过、图片内容不对、本机存不下）隔这么久才再要、再送，
	// 免得每轮都下载、拒绝、写一行日志，一直占着网络
	rejectRetry = 10 * time.Minute

	maxDevices  = 500 // 最多记这么多台，免得有人在局域网里乱发把内存撑爆
	forgetAfter = 10 * time.Minute
)

// 测试里改的
var (
	// pushWait：等了对方这么久，他还没来取过东西，才算他连不过来，由这边送。刚上线时两边都会马上来取，这时送就重复了
	pushWait = onlineTimeout
	// roundBudget：一轮里最多连着传这么久，没传完的下一轮接着传，免得第一次同步很多东西时，新写的批注要等很久
	roundBudget = 10 * time.Second
	// catalogAge：文件列表算一次能用多久。每 5 秒扫描完都会重算（见 noteListing），同事来问时直接用那一份；
	// 自己刚改了东西要告诉同事时，会先重算再告诉
	catalogAge = 6 * time.Second
)

// Device 是局域网里开着审片程序的一台电脑，不管在不在同一个项目里。
type Device struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	Addr     string `json:"addr"`
	Online   bool   `json:"online"`
	LastSeen int64  `json:"lastSeen"`
	Version  string `json:"version,omitempty"` // 对方运行的版本
	Update   string `json:"update,omitempty"`  // 对方缓存里安装包都下载好、可以给别人的版本
	Proto    int    `json:"proto,omitempty"`   // 对方的 protocol，和这台不一样就不能互通

	checked  bool          // 问到过基本信息，上面的版本这些是准的
	projects []infoProject // 对方正在用的项目
	spare    string        // 听到过的另一个地址：对方有几张网卡时会有几个。现在的连不上再换
	since    time.Time     // 从什么时候起该等他来：这次上线，或者刚和他有了共同的项目，见 mustPush
	okAt     time.Time     // 上次按 Addr 连通的时间
	cameAt   time.Time     // 上次带着通行证连过来的时间

	running bool // 正在同步
	again   bool // 同步期间又被要求，跑完再来一次
	triedAt time.Time
}

func (p *Device) online() bool {
	// 取绝对值：有人把电脑的时间往回调过的话，上次的时间会在"将来"，不能一直算在线
	return time.Since(time.UnixMilli(p.LastSeen)).Abs() < onlineTimeout
}

// alive 记下有动静。返回 true 表示本来是离线的。
func (p *Device) alive() bool {
	back := !p.online()
	p.LastSeen = time.Now().UnixMilli()
	if back {
		p.since = time.Now()
	}
	return back
}

// working 判断现在的地址是不是刚连通过。
func (p *Device) working() bool { return time.Since(p.okAt) < onlineTimeout }

// isAt 判断是不是听到过这台电脑在这个地址（IP:端口）上。
func (p *Device) isAt(addr string) bool { return addr != "" && (p.Addr == addr || p.spare == addr) }

// Peers 是发现到的电脑，和同它们握手的结果。
type Peers struct {
	mu     sync.Mutex
	byID   map[string]*Device
	links  map[string]*link
	called map[string]time.Time // 来过、却还没发现他的电脑 -> 上次顺着他的 IP 去找的时间
}

func newPeers() *Peers {
	return &Peers{byID: map[string]*Device{}, links: map[string]*link{}, called: map[string]time.Time{}}
}

func (ps *Peers) link(id string) *link {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.links[id]
}

func (ps *Peers) setLink(id string, l *link) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.links[id] = l
}

// token 是这台电脑给的某个项目的通行证，没有握手过、对方不在这个项目里时是空的。
func (ps *Peers) token(id, project string) string {
	if l := ps.link(id); l != nil {
		return l.tokens[project]
	}
	return ""
}

// addLocked 登记一台新的电脑，满了又腾不出地方时返回 nil。
func (ps *Peers) addLocked(id, name, addr string) *Device {
	if !store.ValidDeviceID(id) || !ps.roomLocked() {
		return nil
	}
	p := &Device{ID: id, Code: store.DeviceCode(id), Addr: addr}
	ps.byID[id] = p
	if name == "" {
		name = "还没起名的电脑"
	}
	log.Printf("发现 %s（%s）", name, addr)
	return p
}

// roomLocked 记满了时腾地方：先清掉不在项目里、离线超过 10 分钟的；还不够就清一台不在项目里的，
// 没连通过的在前，这样有人乱报一堆假的也挤不掉同事。
func (ps *Peers) roomLocked() bool {
	if len(ps.byID) < maxDevices {
		return true
	}
	var worst *Device
	for id, p := range ps.byID {
		if l := ps.links[id]; l != nil && len(l.tokens) > 0 {
			continue
		}
		if time.Since(time.UnixMilli(p.LastSeen)) > forgetAfter {
			delete(ps.byID, id)
			delete(ps.links, id)
			continue
		}
		if worst == nil || (worst.checked && !p.checked) || (worst.checked == p.checked && p.LastSeen < worst.LastSeen) {
			worst = p
		}
	}
	if len(ps.byID) < maxDevices {
		return true
	}
	if worst == nil {
		return false
	}
	delete(ps.byID, worst.ID)
	delete(ps.links, worst.ID)
	return true
}

// seen 记下听到了一台电脑。返回 true 表示是新发现的、重新上线的，或者换了地址，要马上同步一次。
func (ps *Peers) seen(id, name, addr string) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	name = store.CleanName(name, store.MaxPersonName)
	p := ps.byID[id]
	if p == nil {
		if p = ps.addLocked(id, name, addr); p == nil {
			return false
		}
	}
	if !p.checked { // 广播谁都能冒充，连通以后以他自己说的名字为准
		p.Name = name
	}
	fresh := p.alive()
	if p.isAt(addr) && (p.Addr == addr || p.working()) {
		return fresh
	}
	if p.working() {
		// 现在的地址刚连通过，先不换，马上试一次：连不上了会自己换过来（见 unreachable）。
		// 对方有几张网卡时，几个地址会轮着听到，第二次就不当成新的了
		p.spare = addr
	} else {
		p.spare, p.Addr = p.Addr, addr
	}
	return true
}

// met 记下按 addr 连通了一台电脑，info 是它刚说的。返回 true 表示是新发现的或者重新上线的。
func (ps *Peers) met(info *peerInfo, addr string) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.byID[info.ID]
	if p == nil {
		if p = ps.addLocked(info.ID, info.Name, addr); p == nil {
			return false
		}
	}
	switch {
	case p.Addr == addr:
	case p.working():
		p.spare = addr
	default:
		p.spare, p.Addr = p.Addr, addr
	}
	if p.Addr == addr {
		p.okAt = time.Now()
	}
	p.Name, p.Version, p.Update, p.Proto = info.Name, info.Version, info.Update, info.Proto
	p.projects, p.checked = info.Projects, true
	return p.alive()
}

// answered 记下这台电脑回应了。
func (ps *Peers) answered(id string) {
	ps.update(id, func(p *Device) {
		p.alive()
		p.okAt = time.Now()
	})
}

// unreachable 记下按 addr 连不上了。听到过别的地址的话换过去，返回 true，马上再试一次。
func (ps *Peers) unreachable(id, addr string) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.byID[id]
	if p == nil || p.Addr != addr {
		return p != nil
	}
	p.okAt = time.Time{}
	if p.spare == "" {
		return false
	}
	p.Addr, p.spare = p.spare, "" // 只换一次，两个地址都不通时不会来回跳；还在的话会再听到
	return true
}

// bye：对方说要退出了，马上显示离线。只认从他自己的地址发来的。
func (ps *Peers) bye(id, addr string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if p := ps.byID[id]; p != nil && p.isAt(addr) {
		p.LastSeen, p.okAt, p.cameAt = 0, time.Time{}, time.Time{}
	}
}

// came 记下这台电脑带着通行证从 ip 连过来了。known 是以前有没有发现过它；back 表示这边还当它离线，也有一阵没去试过了。
func (ps *Peers) came(id, ip string) (known, back bool) {
	ps.update(id, func(p *Device) {
		p.cameAt = time.Now()
		known, back = true, !p.online() && time.Since(p.triedAt) > infoTimeout
		// 他换了网络、广播又到不了时，来访的 IP 就是他的新地址
		if host, port, err := net.SplitHostPort(p.Addr); err == nil && ip != "" && ip != host && !p.working() {
			p.spare = net.JoinHostPort(ip, port)
		}
	})
	return known, back
}

// callBack 判断要不要顺着来访的 IP 去找一台还没发现的电脑，30 秒内不重复。
func (ps *Peers) callBack(id string) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.byID[id] != nil || time.Since(ps.called[id]) < offlineEvery {
		return false
	}
	if len(ps.called) > maxDevices {
		clear(ps.called)
	}
	ps.called[id] = time.Now()
	return true
}

// mustPush：对方在线，却一直没有连过来取东西，连接多半只有一个方向是通的（比如他的 Mac 没给程序"本地网络"权限，
// 或者他那边没发现这台电脑），新东西得由这边送过去。
func (ps *Peers) mustPush(id string) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.byID[id]
	return p != nil && time.Since(p.since) >= pushWait && time.Since(p.cameAt) >= onlineTimeout
}

// expect：刚和他有了共同的项目，他以前没有理由来，从现在起再等等看。
func (ps *Peers) expect(id string) {
	ps.update(id, func(p *Device) { p.since = time.Now() })
}

func (ps *Peers) update(id string, fn func(p *Device)) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if p := ps.byID[id]; p != nil {
		fn(p)
	}
}

// Snapshot 返回所有见过的电脑，按在线、用户名排序。
func (ps *Peers) Snapshot() []Device {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	out := make([]Device, 0, len(ps.byID))
	for _, p := range ps.byID {
		c := *p
		c.Online = p.online()
		out = append(out, c)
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

func (ps *Peers) anyOnline() bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.byID {
		if p.online() {
			return true
		}
	}
	return false
}

// hasAddr：这个地址是不是哪台见过的电脑的，是的话平时的同步就会去试，不用另外找。
func (ps *Peers) hasAddr(addr string) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.byID {
		if p.isAt(addr) {
			return true
		}
	}
	return false
}

// appPortAt：这个 IP 的电脑上开着审片程序（最近发现过）的话，返回程序的端口，否则返回 0。
func (ps *Peers) appPortAt(ip string) int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.byID {
		if !p.online() {
			continue
		}
		for _, addr := range []string{p.Addr, p.spare} {
			if host, port, err := net.SplitHostPort(addr); err == nil && host == ip {
				n, _ := strconv.Atoi(port)
				return n
			}
		}
	}
	return 0
}

// ---- 基本信息 ----

// peerInfo 是谁都能看的本机信息（/peer/info），任何版本的程序都能读，旧版本靠它知道该更新。
// 项目只有名称和标记，选项目时列给人看，进去仍然要验证码。
type peerInfo struct {
	App      string        `json:"app"`
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Port     int           `json:"port"`
	Version  string        `json:"version,omitempty"`
	Update   string        `json:"update,omitempty"`   // 缓存里安装包都下载好、可以给别人的版本，见 update.go
	Rev      string        `json:"rev,omitempty"`      // 项目版本号，变了说明加入或退出了项目，要重新握手
	Proto    int           `json:"proto,omitempty"`    // 见 protocol
	Projects []infoProject `json:"projects,omitempty"` // 正在用的项目
	Lib      *libInfo      `json:"lib,omitempty"`      // 资产库，见 library_sync.go
	LibOpen  *libOpen      `json:"libOpen,omitempty"`  // 资产库对大家开放了，见 library_open.go
	Scores   int64         `json:"scores,omitempty"`   // 手上的全库分是什么时候的，见 rating.go
}

// infoProject 是基本信息里的一个项目。
type infoProject struct {
	Ref  string `json:"ref"` // 见 Project.linkRef
	Name string `json:"name"`
}

const maxInfoProjects = 100 // 基本信息里最多带、最多收这么多个项目

func (a *App) fetchInfo(ctx context.Context, addr string) (*peerInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/peer/info", nil)
	if err != nil {
		return nil, err
	}
	var info peerInfo
	if err := a.fetchJSON(req, smallReply, &info); err != nil {
		return nil, err
	}
	if info.App != appName || !store.ValidDeviceID(info.ID) {
		return nil, fmt.Errorf("%s 不是审片程序", addr)
	}
	info.Name = store.CleanName(info.Name, store.MaxPersonName)
	info.Version, info.Update = store.CleanName(info.Version, 20), store.CleanName(info.Update, 20)
	projects := info.Projects[:0]
	for _, p := range info.Projects {
		if p.Name = store.CleanName(p.Name, store.MaxProjectName); p.Name != "" && reRef.MatchString(p.Ref) && len(projects) < maxInfoProjects {
			projects = append(projects, p)
		}
	}
	info.Projects = projects
	return &info, nil
}

// fetchJSON 发一个请求，读回 JSON，最多读 limit 字节。
func (a *App) fetchJSON(req *http.Request, limit int64, v any) error {
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	data, err := readBody(resp, req.URL.String(), limit)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// ---- 什么时候同步 ----

// syncLoop 安排平时的同步：在线的每 10 秒一轮，离线的 30 秒试一次。
func (a *App) syncLoop() {
	for {
		time.Sleep(time.Second)
		every := syncEvery
		if a.look.active() {
			every = lookSync
		}
		for _, d := range a.peers.Snapshot() {
			wait := every
			if !d.Online {
				wait = offlineEvery
			}
			if !d.running && time.Since(d.triedAt) >= wait {
				a.syncNow(d.ID)
			}
		}
	}
}

// refused 判断是不是对方的电脑直接拒绝了连接，也就是那个端口上没有程序。
func refused(err error) bool {
	const winRefused = syscall.Errno(10061) // Windows 的错误码，两个系统都能编译
	return errors.Is(err, syscall.ECONNREFUSED) || isWindows && errors.Is(err, winRefused)
}

// syncNow 马上和一台电脑同步一轮。一台电脑同时只有一轮在跑，期间又被要求的，跑完再来一次。
func (a *App) syncNow(id string) {
	if !a.live.Load() {
		return
	}
	a.peers.update(id, func(p *Device) {
		p.again = true
		if !p.running {
			p.running = true
			go a.rounds(id)
		}
	})
}

// syncAll 马上和每台见过的电脑都同步一轮，比如刚加入了项目、刚打开共享文件夹。
func (a *App) syncAll() {
	for _, d := range a.peers.Snapshot() {
		a.syncNow(d.ID)
	}
}

func (a *App) rounds(id string) {
	for {
		var d Device
		a.peers.update(id, func(p *Device) {
			if p.running = p.again && a.live.Load(); p.running {
				p.again, p.triedAt = false, time.Now()
				d = *p
			}
		})
		if !d.running {
			return
		}
		if a.syncPeer(d) {
			a.peers.update(id, func(p *Device) { p.again = true })
		}
		time.Sleep(roundGap)
	}
}

// askedAgain：同步期间又有新东西了，手上慢慢传的先放一放。
func (ps *Peers) askedAgain(id string) (again bool) {
	ps.update(id, func(p *Device) { again = p.again })
	return again
}

// syncPeer 和一台电脑同步一轮：看看对方的情况，需要时握手，再逐个同步共同的项目。
// 返回 true 表示要马上再来一轮：还有图片没传完，或者换了一个地址再试。
func (a *App) syncPeer(p Device) (more bool) {
	ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
	defer cancel()
	info, err := a.fetchInfo(ctx, p.Addr)
	switch {
	case err != nil:
		if a.peers.unreachable(p.ID, p.Addr) {
			return true
		}
		if refused(err) { // 电脑开着，端口上没有程序：他退出了，那句 bye 没听到，不用再等 25 秒
			a.peers.bye(p.ID, p.Addr)
		}
		return false
	case info.ID == a.me().ID:
		return false
	case info.ID != p.ID: // 这个地址现在是另一台电脑
		if a.peers.met(info, p.Addr) {
			a.syncNow(info.ID)
		}
		return a.peers.unreachable(p.ID, p.Addr)
	}
	a.peers.met(info, p.Addr)
	a.heardOpen(info.LibOpen)
	if a.upd.wanted(info.Update) {
		a.upd.kick(updateKick{}) // 对方有更新的版本（或者自己缓存里还没有的当前版本），去要一份
	}
	if info.Proto != protocol { // 不能互通，要等有一边更新
		for _, pj := range a.active() {
			pj.members.left(p.ID)
		}
		return false
	}
	defer func() { // 先同步项目，资产库的图可能很多
		more = a.syncLibrary(p, info.Lib) || more
		if info.Lib != nil {
			a.syncScores(p, info.Scores)
		}
	}()
	l := a.peers.link(p.ID)
	if l == nil || l.rev != info.Rev || l.mine != a.rev() {
		if l, err = a.connect(ctx, p.ID, p.Addr, info.Rev); err != nil {
			return false
		}
	}
	p.Name, p.Version = info.Name, info.Version
	for _, pj := range a.active() {
		if l.tokens[pj.id] == "" {
			pj.members.left(p.ID)
			continue
		}
		more = pj.syncPeer(p) || more
	}
	return more
}

// visited 记下同事带着通行证从 remote 连过来了。他重新打开了程序、这边还当他离线的话，马上也去同步一次。
func (a *App) visited(id, remote string) {
	host, _, _ := net.SplitHostPort(remote)
	known, back := a.peers.came(id, host)
	if known {
		if back {
			a.syncNow(id)
		}
		return
	}
	a.findBack(id, host)
}

// findBack：他找得到这边，这边却没发现他：组播到不了，他是按地址或者邀请链接连上来的。顺着他的 IP 回去找。
func (a *App) findBack(id, host string) {
	if host == "" || !a.live.Load() || !a.peers.callBack(id) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
		defer cancel()
		a.reach(ctx, net.JoinHostPort(host, strconv.Itoa(a.port)))
	}()
}

// ---- 同步一个项目 ----

// syncPeer 和一个成员同步一个项目：项目信息、对方的文件列表，再补齐自己缺的批注记录和图片。
func (pj *Project) syncPeer(p Device) (more bool) {
	ctx := context.Background()
	var view projectView
	if err := pj.peerJSON(ctx, p.ID, p.Addr, "/peer/project", smallReply, &view); err != nil {
		if errors.Is(err, errNotMember) {
			pj.members.left(p.ID)
		}
		return false
	}
	at, first := pj.members.seen(p, view)
	if first && pj.app.live.Load() {
		// 这边刚加入项目，或者刚打开程序：跟他说一声，他马上来看一眼，不用等下一轮才看得到这边
		pj.app.peers.expect(p.ID)
		go pj.poke(Peer{ID: p.ID, Addr: p.Addr})
	}
	st := pj.getStore()
	if st != nil && view.Info != nil {
		changed, err := st.SetInfo(view.Info)
		if changed {
			pj.noteName(st)
		}
		if err != nil && !pj.members.rejectedRecently(p.ID, "项目信息") { // 每一轮都会再试，日志不用每次都写
			pj.members.reject(p.ID, "项目信息")
			log.Printf("没有采用 %s 的项目信息：%v", p.Name, err)
		}
	}
	pj.pullVideos(ctx, p, view, st, at)
	if st == nil || view.Boot == "" {
		return false // 有一边的共享文件夹打不开，批注先不同步
	}
	at.reset(st.Boot())
	if ok, more := pj.pullRecords(ctx, p, view, st, at); !ok {
		return more
	}
	more = pj.pullImages(ctx, p, view, st, at)
	if pj.app.peers.mustPush(p.ID) {
		more = pj.pushTo(ctx, p, view, st, at) || more
	}
	if at.busy != nil && !more {
		// 有的东西跳过了，因为正在从别人那里拿。等那边有了结果马上再看一遍：他可能也没有，那就由这边接着拿
		select {
		case <-at.busy:
		case <-time.After(time.Second):
		}
		return true
	}
	return more
}

// using 判断还要不要接着同步：做到一半时用户可能退出了项目、换了共享文件夹，或者共享文件夹不见了。
func (pj *Project) using(st *store.Store) bool {
	return pj.app.project(pj.id) == pj && pj.getStore() == st
}

// pullVideos 对方的文件列表变了才取。对方还在整理时列表不全，先不取，免得把没查到的当成删掉了。
func (pj *Project) pullVideos(ctx context.Context, p Device, view projectView, st *store.Store, at *progress) {
	if view.Scanning {
		return
	}
	if view.Boot == "" { // 对方的共享文件夹打不开：取到过的列表留着，从没取到过的算空的
		pj.members.noVideos(p.ID)
		return
	}
	// 本机的批注库重新打开过，备份的归属也重新读了，要按对方的列表再核对一遍
	mine := ""
	if st != nil {
		mine = st.Boot()
	}
	if at.videos == view.VidVer+mine {
		return
	}
	data, err := pj.peerBytes(ctx, p.ID, p.Addr, "/peer/videos", bigReply)
	if err != nil {
		return
	}
	var videos []*media.VideoEntry
	if err := json.Unmarshal(data, &videos); err != nil {
		log.Printf("%s 的文件列表看不懂，或者太长了（%d 字节）：%v", p.Name, len(data), err)
		at.videos = view.VidVer + mine // 他的列表没变就不再取，免得每一轮都白传一遍
		return
	}
	videos = media.CleanEntries(videos)
	pj.members.setVideos(p.ID, videos)
	pj.refreshBackups(p.ID, p.Name, videos)
	at.videos = digest(data) + mine
}

// digest 是文件列表的版本号：内容的摘要。
func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// pullRecords 取对方新增的批注记录，没有新的就不问清单。要拿的先记在 at.todo 里，一轮拿不完（第一次同步时很多）、
// 或者中途断了，下一轮接着拿；期间对方又写了新的，新的排在前面。
// ok 为 false 表示这一轮到此为止，more 表示是自己停下的，马上接着来。
func (pj *Project) pullRecords(ctx context.Context, p Device, view projectView, st *store.Store, at *progress) (ok, more bool) {
	if at.boot != view.Boot || at.ver != view.RecVer {
		path := "/peer/records"
		if at.boot == view.Boot {
			path += "?boot=" + url.QueryEscape(at.boot) + "&since=" + strconv.FormatInt(at.ver, 10)
		}
		var fresh recordList
		if err := pj.peerJSON(ctx, p.ID, p.Addr, path, bigReply, &fresh); err != nil {
			return false, false
		}
		if at.boot != fresh.Boot {
			at.todo = nil // 他重新打开过，给的是全部
		}
		// 先拿删除记录，被删的批注就不用再下载了
		sort.SliceStable(fresh.List, func(i, j int) bool { return fresh.List[i].Type == "delete" && fresh.List[j].Type != "delete" })
		at.boot, at.ver, at.todo = fresh.Boot, fresh.Ver, append(fresh.List, at.todo...)
	}
	todo, begin, tried := at.todo, time.Now(), 0
	at.todo = nil
	later := func(s ...store.RecordStub) { at.todo = append(at.todo, s...) }
	for i, s := range todo {
		if !store.ValidRecordID(s.ID) || st.Has(s.ID) || (s.Type != "delete" && st.IsDeleted(s.Ann)) {
			continue
		}
		if pj.members.rejectedRecently(p.ID, s.ID) { // 刚拒绝过，隔一阵再要
			later(s)
			continue
		}
		if tried > 0 && pj.takeBreak(p, begin) {
			later(todo[i:]...)
			return false, true
		}
		if !pj.using(st) {
			later(todo[i:]...)
			return false, false
		}
		done, busy := pj.flights.begin(s.ID)
		if done == nil { // 正在从别人那里拿
			at.busy = busy
			later(s)
			continue
		}
		if st.Has(s.ID) { // 刚好别人那里拿完了
			done()
			continue
		}
		tried++
		got, err := pj.pullRecord(ctx, p, st, s.ID)
		done()
		if err != nil {
			later(todo[i:]...)
			return false, false
		}
		if !got {
			later(s)
		}
	}
	return true, false
}

// pullRecord 拿一条批注记录。ok 为 false 表示对方给不出来，或者校验不过，隔一阵再要；
// err 表示连接断了，或者本机存不下，这一轮到此为止。
func (pj *Project) pullRecord(ctx context.Context, p Device, st *store.Store, id string) (ok bool, err error) {
	data, err := pj.peerBytes(ctx, p.ID, p.Addr, "/peer/record/"+id, bigReply)
	var reply *replyError
	if errors.As(err, &reply) && reply.code < 500 {
		pj.members.reject(p.ID, id)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var r store.Record
	bad := json.Unmarshal(data, &r)
	if bad == nil && r.ID != id {
		bad = errors.New("给的不是这一条")
	}
	if bad == nil {
		bad = r.Validate(pj.id)
	}
	if bad != nil {
		pj.members.reject(p.ID, id)
		log.Printf("拒绝来自 %s 的记录 %s：%v", p.Name, id, bad)
		return false, nil
	}
	if _, err := st.Add(&r); err != nil {
		pj.cannotSave("批注", err)
		return false, err
	}
	return true, nil
}

// cannotSave 记下本机存不下同步来的东西（磁盘满了、文件夹写不进去）。10 分钟写一次日志，saveFailed 在这期间是真的。
func (pj *Project) cannotSave(what string, err error) {
	if !pj.saveFailed(what) {
		log.Printf("项目「%s」存不下同事的%s：%v", pj.config().Name, what, err)
		pj.members.reject("本机", what)
	}
}

func (pj *Project) saveFailed(what string) bool { return pj.members.rejectedRecently("本机", what) }

// pullImages 把批注里用到、自己还没有的图片拿过来。返回 true 表示还没拿完，马上接着来。
func (pj *Project) pullImages(ctx context.Context, p Device, view projectView, st *store.Store, at *progress) (more bool) {
	missing := st.MissingImages()
	if len(missing) == 0 || pj.saveFailed("图片") {
		return false
	}
	at.checkLacks(view)
	begin, tried := time.Now(), 0
	for _, name := range missing {
		if at.lacks[name] || pj.members.rejectedRecently(p.ID, name) {
			continue
		}
		if tried > 0 && pj.takeBreak(p, begin) {
			return true
		}
		if !pj.using(st) {
			return false
		}
		done, busy := pj.flights.begin(name)
		if done == nil { // 正在从别人那里拿
			at.busy = busy
			continue
		}
		tried++
		err := pj.pullImage(ctx, p, st, name, at)
		done()
		if err != nil {
			return false
		}
	}
	return false
}

func (pj *Project) pullImage(ctx context.Context, p Device, st *store.Store, name string, at *progress) error {
	if !st.NeedsImage(name) {
		return nil // 刚从别人那里拿到了
	}
	ctx, alive, stop := pj.app.patient(ctx, p.ID)
	defer stop()
	resp, err := pj.peerDo(ctx, pj.app.stream, p.ID, p.Addr, "/peer/image/"+name, nil)
	if err != nil {
		return err
	}
	resp.Body = watched{resp.Body, alive}
	data, err := readBody(resp, name, bigReply)
	var reply *replyError
	if errors.As(err, &reply) && reply.code < 500 {
		at.lacks[name] = true // 他也没有
		return nil
	}
	if err != nil {
		return err
	}
	switch err := st.AddImage(name, data); {
	case errors.Is(err, store.ErrBadImage):
		pj.members.reject(p.ID, name)
		log.Printf("没有收下 %s 的图片 %s：%v", p.Name, name, err)
	case err != nil: // 本机存不下，别的图片也一样，先不拿了
		pj.cannotSave("图片", err)
		return err
	}
	return nil
}

// pushTo 把对方缺的批注记录和图片送过去，只在对方连不过来时用，见 mustPush。
// 第一次先要一份对方的清单比一比，之后只送新增的。返回 true 表示还没送完，马上接着来。
func (pj *Project) pushTo(ctx context.Context, p Device, view projectView, st *store.Store, at *progress) (more bool) {
	first := at.sentTo != view.Boot
	if first {
		at.sentVer = 0
	}
	mine, ver := st.Since(at.sentVer)
	if first {
		var theirs recordList
		if pj.peerJSON(ctx, p.ID, p.Addr, "/peer/records", bigReply, &theirs) != nil {
			return false
		}
		has, deleted := map[string]bool{}, map[string]bool{}
		for _, s := range theirs.List {
			has[s.ID] = true
			if s.Type == "delete" {
				deleted[s.Ann] = true
			}
		}
		mine = slices.DeleteFunc(mine, func(s store.RecordStub) bool { return has[s.ID] || (s.Type != "delete" && deleted[s.Ann]) })
	}
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].Type == "delete" && mine[j].Type != "delete" })
	for _, s := range mine {
		if !pj.using(st) {
			return false
		}
		r := st.Get(s.ID)
		if r == nil || pj.members.rejectedRecently("送给 "+p.ID, s.ID) {
			continue // 刚被删了，或者他刚才没收
		}
		data, err := json.Marshal(r)
		if err != nil {
			continue
		}
		switch code, err := pj.peerPost(ctx, p, "/peer/record", data); {
		case err != nil:
			return false
		case code == http.StatusBadRequest:
			pj.members.reject("送给 "+p.ID, s.ID)
			log.Printf("%s 没有收下记录 %s", p.Name, s.ID)
		case code != http.StatusOK:
			return false // 对方的共享文件夹打不开之类的，下一轮再送
		}
	}
	at.sentTo, at.sentVer = view.Boot, ver
	if view.Missing == 0 && len(mine) == 0 {
		return false
	}
	return pj.pushImages(ctx, p, view, st)
}

// pushImages 把对方缺的图片送过去。
func (pj *Project) pushImages(ctx context.Context, p Device, view projectView, st *store.Store) (more bool) {
	to := "送给 " + p.ID
	// 他缺的这里也没有时，两边都没变化就不用每一轮都去要一次清单
	same := fmt.Sprintf("图片 %s %d %d %d", view.Boot, view.RecVer, view.Missing, len(st.MissingImages()))
	if pj.members.rejectedRecently(to, "图片") || pj.members.rejectedRecently(to, same) {
		return false
	}
	var missing []string
	if pj.peerJSON(ctx, p.ID, p.Addr, "/peer/missing-images", bigReply, &missing) != nil {
		return false
	}
	begin, sent := time.Now(), 0
	for _, name := range missing {
		// 送之前先核对自己这份，坏的不送
		if pj.members.rejectedRecently(to, name) || st.CheckImage(name) != nil {
			continue
		}
		if sent > 0 && pj.takeBreak(p, begin) {
			return true
		}
		if !pj.using(st) {
			return false
		}
		sent++
		data, err := os.ReadFile(st.ImagePath(name))
		if err != nil {
			continue
		}
		switch code, err := pj.pushImage(ctx, p, name, data); {
		case err != nil:
			return false
		case code >= 500: // 对方存不下，别的图片也一样
			pj.members.reject(to, "图片")
			return false
		case code != http.StatusOK && code != http.StatusNotFound: // 404 是他刚从别处拿到了
			pj.members.reject(to, name)
			log.Printf("%s 没有收下图片 %s", p.Name, name)
		}
	}
	if sent == 0 {
		pj.members.reject(to, same)
	}
	return false
}

// takeBreak：这一轮传了一阵了，或者对方又有新东西，手上的先放一放，看看别的再接着传。
func (pj *Project) takeBreak(p Device, begin time.Time) bool {
	spent := time.Since(begin)
	return spent > roundBudget || spent > newsDelay && pj.app.peers.askedAgain(p.ID)
}

func (pj *Project) pushImage(ctx context.Context, p Device, name string, data []byte) (int, error) {
	ctx, alive, stop := pj.app.patient(ctx, p.ID)
	defer stop()
	// 先问对方要不要再传，他不要的（刚从别处拿到了）就不用白传一遍
	header := http.Header{"Expect": {"100-continue"}}
	resp, err := pj.peerSend(ctx, pj.app.stream, p.ID, p.Addr, http.MethodPost, "/peer/image/"+name, header, data, alive)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

// peerPost 给同事送一份东西，返回对方回应的状态码。
func (pj *Project) peerPost(ctx context.Context, p Device, path string, data []byte) (int, error) {
	resp, err := pj.peerSend(ctx, pj.app.client, p.ID, p.Addr, http.MethodPost, path, nil, data, nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16)) // 读完才能接着用这个连接
	return resp.StatusCode, nil
}

// patient 给传图片这种说不准多久的事配一个时限：不限总时长，但 20 秒没有一点进展就算断了。
// 有进展时调用 alive，这期间对方一直算在线：网很慢时，一张图可能要传几十秒。
func (a *App) patient(parent context.Context, id string) (ctx context.Context, alive, stop func()) {
	ctx, cancel := context.WithCancel(parent)
	t := time.AfterFunc(idleTimeout, cancel)
	return ctx, func() { t.Reset(idleTimeout); a.peers.answered(id) }, func() { t.Stop(); cancel() }
}

// watched 每读到一点数据就报一次有进展。
type watched struct {
	io.ReadCloser
	alive func()
}

func (w watched) Read(b []byte) (int, error) {
	n, err := w.ReadCloser.Read(b)
	if n > 0 {
		w.alive()
	}
	return n, err
}

// flights 是正在拿的批注记录和图片，同一样东西同时只从一台电脑那里拿。
// 新成员第一次同步时好几个同事都有他缺的东西，这样是分头拿，不是每人都给他传一遍。
type flights struct {
	mu sync.Mutex
	m  map[string]chan struct{}
}

// begin 占下一样东西，拿完（不管成没成）调用 done。已经有别人在拿时 done 是 nil，busy 在他拿完时关上。
func (f *flights) begin(key string) (done func(), busy <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ch := f.m[key]; ch != nil {
		return nil, ch
	}
	if f.m == nil {
		f.m = map[string]chan struct{}{}
	}
	ch := make(chan struct{})
	f.m[key] = ch
	return func() {
		f.mu.Lock()
		delete(f.m, key)
		f.mu.Unlock()
		close(ch)
	}, nil
}

// ---- 本机有新东西 ----

// news 在本机有新东西时调用：自己写、改、删了批注，改了项目名，或者自己的文件列表变了。
// 攒 300 毫秒，一连串改动只告诉同事一次。
func (pj *Project) news() {
	if !pj.app.live.Load() || !pj.telling.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(newsDelay, func() {
		pj.telling.Store(false)
		pj.tell()
	})
}

// tell 告诉在线的成员来取。他连不过来的，由这边送过去。
func (pj *Project) tell() {
	a := pj.app
	if a.project(pj.id) != pj {
		return
	}
	pj.catalogNow(0) // 他们马上会来问，先换成最新的
	for _, p := range pj.peers() {
		if !p.Online {
			continue
		}
		if a.peers.mustPush(p.ID) {
			a.syncNow(p.ID)
			continue
		}
		go pj.poke(p)
	}
}

// poke 告诉一个成员"我这里有新东西"，他马上会来取。没告诉到也没关系，他 10 秒内会来问。
func (pj *Project) poke(p Peer) {
	ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
	defer cancel()
	pj.peerPost(ctx, Device{ID: p.ID, Addr: p.Addr}, "/peer/poke", nil)
}

// catalog 是发给同事的文件列表。内容没变，摘要（ver）就一样，同事不用再取一遍。
type catalog struct {
	mu   sync.Mutex
	at   time.Time
	data []byte // /peer/videos 的内容
	ver  string
	own  string // 只算自己的文件的摘要
	told string // 上次告诉同事时的 own，见 noteListing
}

// catalogNow 是现在的文件列表和它的版本号，算好不超过 age 的直接用。
func (pj *Project) catalogNow(age time.Duration) (data []byte, ver string) {
	c := &pj.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data != nil && time.Since(c.at) < age {
		return c.data, c.ver
	}
	at := time.Now()
	buf, own := bytes.NewBufferString("["), sha256.New()
	for _, v := range pj.listing() {
		v.Suggest = "" // 只给本机看的
		e, err := json.Marshal(v)
		if err != nil { // 比如文件坏了，帧率算出来不是个数。跳过它，别的照常列出
			continue
		}
		if buf.Len() > 1 {
			buf.WriteByte(',')
		}
		buf.Write(e)
		if v.Origin == "" {
			own.Write(e)
		}
	}
	buf.WriteByte(']')
	c.at, c.data, c.ver, c.own = at, buf.Bytes(), digest(buf.Bytes()), hex.EncodeToString(own.Sum(nil))
	return c.data, c.ver
}

// noteListing 在扫描、改名、归版本以后调用：自己的文件列表变了就告诉同事。
// 只看自己的文件：备份的名称和版本跟着原主人变，每个存着备份的人都嚷一遍的话，大家会互相多取很多次。
func (pj *Project) noteListing() {
	if pj.scanning() {
		return // 还没查完，查完再说
	}
	pj.catalogNow(0)
	c := &pj.catalog
	c.mu.Lock()
	changed := c.own != c.told
	c.told = c.own
	c.mu.Unlock()
	if changed {
		pj.news()
	}
}
