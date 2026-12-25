package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// mcastAddr 是互相发现用的组播地址。开发时用 -ldflags "-X main.mcastAddr=…" 换一个，
// 测试实例就不会被同一个局域网里正在用的程序发现。
var mcastAddr = "239.255.53.81:28381"

const (
	onlineTimeout = 12 * time.Second
	// 校验不通过的记录（比如更新的版本才有的记录类型）隔这么久才再从同一台电脑下载一次，
	// 免得每轮同步都下载、拒绝、写一行日志
	rejectRetry = 10 * time.Minute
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
}

// Peers 是发现到的电脑，和同它们握手的结果（见 auth.go）。每个项目的成员见 members.go。
type Peers struct {
	mu      sync.Mutex
	byID    map[string]*Device
	links   map[string]*link
	syncing map[string]bool
}

func newPeers() *Peers {
	return &Peers{byID: map[string]*Device{}, links: map[string]*link{}, syncing: map[string]bool{}}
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

func (ps *Peers) seen(id, name, addr string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.byID[id]
	if p == nil {
		p = &Device{ID: id, Code: store.DeviceCode(id)}
		ps.byID[id] = p
		log.Printf("发现 %s（%s）", name, addr)
	}
	p.Name, p.Addr, p.LastSeen = name, addr, time.Now().UnixMilli()
}

func (ps *Peers) update(id string, fn func(p *Device)) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if p := ps.byID[id]; p != nil {
		fn(p)
	}
}

// Snapshot 返回所有见过的电脑，按在线、昵称排序。
func (ps *Peers) Snapshot() []Device {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	out := make([]Device, 0, len(ps.byID))
	for _, p := range ps.byID {
		c := *p
		c.Online = time.Since(time.UnixMilli(p.LastSeen)) < onlineTimeout
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (ps *Peers) anyOnline() bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.byID {
		if time.Since(time.UnixMilli(p.LastSeen)) < onlineTimeout {
			return true
		}
	}
	return false
}

func (ps *Peers) knownAddr(addr string) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.byID {
		if p.Addr == addr && time.Since(time.UnixMilli(p.LastSeen)) < onlineTimeout {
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
		host, port, err := net.SplitHostPort(p.Addr)
		if err == nil && host == ip && time.Since(time.UnixMilli(p.LastSeen)) < onlineTimeout {
			n, _ := strconv.Atoi(port)
			return n
		}
	}
	return 0
}

// lanInterfaces 是能在局域网里组播的网卡。排除回环、点对点网卡（VPN 和代理软件的虚拟网卡）
// 和没有内网地址的网卡，否则开着代理时广播可能只发进了虚拟网卡。
func lanInterfaces() []net.Interface {
	var out []net.Interface
	ifaces, _ := net.Interfaces()
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 ||
			ifi.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || len(lanIPv4(ifi)) == 0 {
			continue
		}
		out = append(out, ifi)
	}
	return out
}

func lanIPv4(ifi net.Interface) []net.IP {
	var out []net.IP
	addrs, _ := ifi.Addrs()
	for _, ad := range addrs {
		if ipn, ok := ad.(*net.IPNet); ok && ipn.IP.To4() != nil && ipn.IP.IsPrivate() {
			out = append(out, ipn.IP.To4())
		}
	}
	return out
}

type announce struct {
	App  string `json:"app"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Port int    `json:"port"`
}

// discoveryLoop 每 5 秒在每张局域网网卡上组播一次"我在这里"，同时收听别人的广播。
func (a *App) discoveryLoop() {
	gaddr, err := net.ResolveUDPAddr("udp4", mcastAddr)
	if err != nil {
		log.Fatal(err)
	}
	listen := func(conn *net.UDPConn) {
		buf := make([]byte, 2048)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			var m announce
			if a.paused() || json.Unmarshal(buf[:n], &m) != nil || m.App != appName || m.ID == a.me().ID || m.Port <= 0 {
				continue
			}
			a.peers.seen(m.ID, m.Name, net.JoinHostPort(src.IP.String(), strconv.Itoa(m.Port)))
		}
	}
	// 默认网卡上的监听，同一台电脑上的多个实例也靠它互相看到
	if conn, err := net.ListenMulticastUDP("udp4", nil, gaddr); err == nil {
		go listen(conn)
	} else {
		log.Printf("组播监听失败，自动发现不可用，可以手动添加 IP：%v", err)
	}
	conns := map[int]*net.UDPConn{} // 网卡序号 -> 绑定在这张网卡上的组播连接
	for i := 0; ; i++ {
		if i%6 == 0 { // 每 30 秒重新看一次网卡，换 WiFi、插网线后能自动用上
			for _, ifi := range lanInterfaces() {
				if conns[ifi.Index] != nil {
					continue
				}
				conn, err := net.ListenMulticastUDP("udp4", &ifi, gaddr)
				if err != nil {
					continue
				}
				log.Printf("在网卡 %s 上收发组播", ifi.Name)
				conns[ifi.Index] = conn
				go listen(conn)
			}
		}
		if c := a.config(); c.Nickname != "" && !c.Paused {
			msg, _ := json.Marshal(announce{appName, a.me().ID, c.Nickname, a.port})
			if conn, err := net.DialUDP("udp4", nil, gaddr); err == nil {
				conn.Write(msg)
				conn.Close()
			}
			for idx, conn := range conns {
				if _, err := conn.WriteToUDP(msg, gaddr); err != nil {
					conn.Close()
					delete(conns, idx)
				}
			}
		}
		time.Sleep(5 * time.Second)
	}
}

// peerInfo 是谁都能看的本机信息（/peer/info），里面没有项目的任何信息。
type peerInfo struct {
	App     string `json:"app"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Version string `json:"version,omitempty"`
	Update  string `json:"update,omitempty"` // 缓存里安装包都下载好、可以给别人的版本，见 update.go
	Rev     string `json:"rev,omitempty"`    // 项目版本号，变了说明加了或者归档了项目，要重新握手
}

func (a *App) fetchInfo(ctx context.Context, addr string) (*peerInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/peer/info", nil)
	if err != nil {
		return nil, err
	}
	var info peerInfo
	if err := a.fetchJSON(req, &info); err != nil {
		return nil, err
	}
	if info.App != appName || info.ID == "" {
		return nil, fmt.Errorf("%s 不是审片程序", addr)
	}
	return &info, nil
}

// addManual 手动添加一台电脑，地址可以省略端口。
func (a *App) addManual(addr string) (*peerInfo, error) {
	addr = strings.TrimSpace(addr)
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, strconv.Itoa(a.port))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	info, err := a.fetchInfo(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("连不上 %s：请确认对方程序已打开、在同一个局域网，并且防火墙已允许", addr)
	}
	if info.ID == a.me().ID {
		return nil, fmt.Errorf("%s 是本机", addr)
	}
	a.peers.seen(info.ID, info.Name, addr)
	if slices.Contains(a.config().ManualPeers, addr) {
		return info, nil
	}
	return info, a.editConfig(func(c *Config) { c.ManualPeers = append(slices.Clone(c.ManualPeers), addr) })
}

func (a *App) manualLoop() {
	for {
		for _, addr := range a.config().ManualPeers {
			if a.paused() || a.peers.knownAddr(addr) {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if info, err := a.fetchInfo(ctx, addr); err == nil && info.ID != a.me().ID {
				a.peers.seen(info.ID, info.Name, addr)
			}
			cancel()
		}
		time.Sleep(10 * time.Second)
	}
}

// subnetScanLoop 是组播被屏蔽时的兜底：一台在线的都没有时，挨个询问本网段的地址。
// 见过但已经离线的不算，对方换了 IP 也能重新找到。
func (a *App) subnetScanLoop() {
	time.Sleep(10 * time.Second)
	for {
		if c := a.config(); !a.peers.anyOnline() && c.Nickname != "" && !c.Paused {
			a.scanSubnets()
		}
		time.Sleep(2 * time.Minute)
	}
}

func (a *App) scanSubnets() {
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	for _, ip := range a.lanAddrs() {
		base := net.ParseIP(ip).To4()
		for i := 1; i < 255; i++ {
			target := net.IPv4(base[0], base[1], base[2], byte(i)).String()
			if target == ip {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(addr string) {
				defer func() { <-sem; wg.Done() }()
				ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
				defer cancel()
				if info, err := a.fetchInfo(ctx, addr); err == nil && info.ID != a.me().ID {
					a.peers.seen(info.ID, info.Name, addr)
				}
			}(net.JoinHostPort(target, strconv.Itoa(a.port)))
		}
	}
	wg.Wait()
}

func (a *App) syncLoop() {
	for {
		if a.paused() {
			time.Sleep(3 * time.Second)
			continue
		}
		for _, p := range a.peers.Snapshot() {
			a.peers.mu.Lock()
			busy := a.peers.syncing[p.ID]
			a.peers.syncing[p.ID] = true
			a.peers.mu.Unlock()
			if busy {
				continue
			}
			go func(p Device) {
				a.syncPeer(p)
				a.peers.mu.Lock()
				delete(a.peers.syncing, p.ID)
				a.peers.mu.Unlock()
			}(p)
		}
		time.Sleep(3 * time.Second)
	}
}

// syncPeer 看看对方的情况，需要时握手，再逐个同步共同的项目。
func (a *App) syncPeer(p Device) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	info, err := a.fetchInfo(ctx, p.Addr)
	if err != nil || info.ID != p.ID || info.ID == a.me().ID {
		return
	}
	a.peers.seen(info.ID, info.Name, p.Addr)
	a.peers.update(p.ID, func(p *Device) { p.Version, p.Update = info.Version, info.Update })
	if a.upd.wanted(info.Update) {
		a.upd.kick(updateKick{}) // 对方有更新的版本（或者自己缓存里还没有的当前版本），去要一份
	}
	l := a.peers.link(p.ID)
	if l == nil || l.rev != info.Rev || l.mine != a.rev() {
		if l, err = a.connect(ctx, p.ID, p.Addr, info.Rev); err != nil {
			return
		}
	}
	p.Name, p.Version = info.Name, info.Version
	for _, pj := range a.active() {
		if l.tokens[pj.id] == "" {
			pj.members.left(p.ID)
			continue
		}
		pj.syncPeer(p)
	}
}

// syncPeer 同步一个项目：对方的视频列表、项目信息，再互相补齐批注记录和图片，自己缺的拉过来，对方缺的送过去。
func (pj *Project) syncPeer(p Device) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var view projectView
	if err := pj.peerJSON(ctx, p.ID, p.Addr, "/peer/project", &view); err != nil {
		if errors.Is(err, errNotMember) {
			pj.members.left(p.ID)
		}
		return
	}
	pj.members.seen(p, view)
	st := pj.getStore()
	if st != nil && view.Info != nil {
		if changed, err := st.SetInfo(view.Info); err != nil {
			log.Printf("没有采用 %s 的项目信息：%v", p.Name, err)
		} else if changed {
			pj.noteName(st)
		}
	}
	var videos []*media.VideoEntry
	if pj.peerJSON(ctx, p.ID, p.Addr, "/peer/videos", &videos) != nil {
		return
	}
	pj.members.setVideos(p.ID, videos)
	// 对方的视频有备份在本机的，名称和版本跟着对方最新的走（比如对方改了名、多了版本）
	if bk := pj.getBackups(); bk != nil {
		bk.Refresh(p.ID, p.Name, videos)
	}
	if st == nil {
		return
	}
	var stubs []store.RecordStub
	if pj.peerJSON(ctx, p.ID, p.Addr, "/peer/records", &stubs) != nil {
		return
	}
	// 先拿删除记录，被删的批注就不用再下载了
	sort.SliceStable(stubs, func(i, j int) bool { return stubs[i].Type == "delete" && stubs[j].Type != "delete" })
	for _, s := range stubs {
		if !store.ValidRecordID(s.ID) || st.Has(s.ID) || (s.Type != "delete" && st.IsDeleted(s.Ann)) || pj.members.rejectedRecently(p.ID, s.ID) {
			continue
		}
		var r store.Record
		if err := pj.peerJSON(ctx, p.ID, p.Addr, "/peer/record/"+s.ID, &r); err != nil {
			continue
		}
		if r.ID != s.ID {
			pj.members.reject(p.ID, s.ID)
			continue
		}
		if _, err := st.Add(&r); err != nil {
			pj.members.reject(p.ID, s.ID)
			log.Printf("拒绝来自 %s 的记录 %s：%v", p.Name, s.ID, err)
		}
	}
	for _, name := range st.MissingImages() {
		data, err := pj.peerBytes(ctx, p.ID, p.Addr, "/peer/image/"+name)
		if err != nil {
			continue
		}
		if err := st.AddImage(name, data); err != nil {
			log.Printf("没有收下 %s 的图片 %s：%v", p.Name, name, err)
		}
	}
	pj.pushTo(ctx, p, st, stubs)
}

// pushTo 把对方缺的批注记录和图片送过去。对方平时自己会来拉，但连接可能只有一个方向是通的（比如对方的 Mac
// 没给程序"本地网络"权限，或者没发现这台电脑），这时只有连得上的一方能送。theirs 是对方已有的记录。
func (pj *Project) pushTo(ctx context.Context, p Device, st *store.Store, theirs []store.RecordStub) {
	has, deleted := map[string]bool{}, map[string]bool{}
	for _, s := range theirs {
		has[s.ID] = true
		if s.Type == "delete" {
			deleted[s.Ann] = true
		}
	}
	mine := st.List()
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].Type == "delete" && mine[j].Type != "delete" })
	for _, s := range mine {
		// 对方不收的记录也隔一阵再送，和拉的时候分开记
		if has[s.ID] || (s.Type != "delete" && deleted[s.Ann]) || pj.members.rejectedRecently("送给 "+p.ID, s.ID) {
			continue
		}
		r := st.Get(s.ID)
		if r == nil {
			continue // 刚被删了
		}
		data, err := json.Marshal(r)
		if err != nil {
			continue
		}
		switch code, err := pj.peerPost(ctx, p, "/peer/record", data); {
		case err != nil:
			return
		case code == http.StatusBadRequest:
			pj.members.reject("送给 "+p.ID, s.ID)
			log.Printf("%s 没有收下记录 %s", p.Name, s.ID)
		case code != http.StatusOK:
			return // 对方的共享文件夹打不开之类的，下一轮再送
		}
	}
	var missing []string
	if pj.peerJSON(ctx, p.ID, p.Addr, "/peer/missing-images", &missing) != nil {
		return
	}
	for _, name := range missing {
		if !store.ValidImageName(name) {
			continue
		}
		data, err := os.ReadFile(st.ImagePath(name))
		if err != nil {
			continue // 这台电脑也没有
		}
		if _, err := pj.peerPost(ctx, p, "/peer/image/"+name, data); err != nil {
			return
		}
	}
}

// peerPost 给同事送一份东西，返回对方回应的状态码。
func (pj *Project) peerPost(ctx context.Context, p Device, path string, data []byte) (int, error) {
	resp, err := pj.peerSend(ctx, pj.app.client, p.ID, p.Addr, http.MethodPost, path, nil, data)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16)) // 读完才能接着用这个连接
	return resp.StatusCode, nil
}

// fetchJSON 发一个请求，读回 JSON。
func (a *App) fetchJSON(req *http.Request, v any) error {
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	data, err := readBody(resp, req.URL.String())
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
