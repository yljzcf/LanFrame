package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

// 怎么发现局域网里的其他电脑。几条路一起走，哪条通就用哪条：
//
//   - 组播"我在这里"，每 10 秒一次。刚启动、睡醒、换了网络、有人在找项目时带上 ask，请大家马上回应；
//     退出时说一声 bye，别人那边立刻显示离线。
//   - 组播被屏蔽、一台都没找到时，挨个询问本网段的地址。
//   - 用户按 IP 添加过的，和以前见过的成员上次的地址，不在线就每 30 秒试一次。
//   - 有人从那边先连过来的，顺着他的 IP 回去找：同事按 IP 添加了这台（见 visited），
//     或者用浏览器打开了这台电脑的分享页（见 guide.go）。
//
// 没填用户名也照样广播、照样能找：新同事装好打开，还没填名字，邀请他的人就该看得到。

// mcastAddr 是互相发现用的组播地址。开发时用 -ldflags "-X main.mcastAddr=…" 换一个，
// 测试实例就不会被同一个局域网里正在用的程序发现。
var mcastAddr = "239.255.53.81:28381"

const (
	announceEvery = 10 * time.Second
	lookAgain     = 2 * time.Second  // 有人在找时，隔这么久才再问一次"谁在"
	lookPatience  = 3 * time.Second  // 问了这么久还一台都没有，就扫网段
	lookFirst     = 5 * time.Second  // 刚开始找的这段时间，网页上写"正在查找"
	lookSync      = 3 * time.Second  // 有人在找时，多久看一次别人有哪些项目
	scanGap       = 30 * time.Second // 有人在找时，隔这么久才再扫一遍网段
	scanIdleGap   = 2 * time.Minute  // 平时一台都没有时，多久扫一遍
	scanDeafGap   = 10 * time.Minute // 有人在线、却从没听到过组播时，多久扫一遍
	scanTimeout   = 600 * time.Millisecond
)

// ---- 本机的网卡和地址 ----

// lanNet 是本机在局域网里的一个地址。
type lanNet struct {
	ifi     net.Interface
	net     *net.IPNet // 地址和网段
	virtual bool       // 虚拟机、容器、VPN 的网卡，同事多半连不到
}

func (n lanNet) ip() string { return n.net.IP.String() }

// lanNets 列出本机在局域网里的地址。排除回环、点对点网卡（VPN 和代理软件的虚拟网卡），否则开着代理时
// 广播可能只发进了虚拟网卡。一个内网地址都没有时，才用系统自动分配的 169.254（两台电脑用网线直连就是这样）。
func lanNets() []lanNet {
	var out, auto []lanNet
	ifaces, _ := net.Interfaces()
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, ad := range addrs {
			ipn, ok := ad.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			n := lanNet{ifi, &net.IPNet{IP: ipn.IP.To4(), Mask: ipn.Mask}, virtualNIC(ifi.Name)}
			switch {
			case ipn.IP.IsPrivate():
				out = append(out, n)
			case ipn.IP.IsLinkLocalUnicast():
				auto = append(auto, n)
			}
		}
	}
	if len(out) == 0 {
		return auto
	}
	return out
}

// virtualNIC 按网卡的名字认出虚拟机、容器和组网软件建的网卡。
func virtualNIC(name string) bool {
	name = strings.ToLower(name)
	for _, s := range []string{
		"vethernet", "hyper-v", "wsl", "docker", "vmware", "vmnet", "virtualbox", "vbox", "virbr", "parallels", "vnic",
		"tailscale", "zerotier", "wireguard", "openvpn", "tap-", "wintun", "hamachi",
	} {
		if strings.Contains(name, s) {
			return true
		}
	}
	// Mac 上虚拟机共享网络用的是 bridge100 起，bridge0 是雷雳网桥，两台 Mac 用雷雳线直连时要用它
	return strings.HasPrefix(name, "bridge1") && len(name) > len("bridge1")
}

// egressIP 是系统默认从哪个地址出去。UDP 的"连接"只查路由，不发任何数据；对方地址是专门写在文档里用的。
func egressIP() string {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

// rankNets 把同事最可能打得开的地址排在前面：和在线同事同网段的，其次是系统默认用的，虚拟网卡的放最后。
func rankNets(nets []lanNet, egress string, online []string) []lanNet {
	near := func(n lanNet) (count int) {
		for _, ip := range online {
			if n.net.Contains(net.ParseIP(ip)) {
				count++
			}
		}
		return count
	}
	class := func(n lanNet) int {
		switch {
		case n.virtual:
			return 2
		case n.ip() != egress:
			return 1
		}
		return 0
	}
	out := slices.Clone(nets)
	slices.SortStableFunc(out, func(x, y lanNet) int {
		return cmp.Or(cmp.Compare(near(y), near(x)), cmp.Compare(class(x), class(y)))
	})
	return out
}

// netCache 是上次看到的网卡。网页每 2 秒就要问一次本机地址，Windows 上列一遍网卡不算快。
type netCache struct {
	mu     sync.Mutex
	at     time.Time
	nets   []lanNet
	egress string
}

func (c *netCache) get() ([]lanNet, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) > 5*time.Second {
		c.nets, c.egress, c.at = lanNets(), egressIP(), time.Now()
	}
	return c.nets, c.egress
}

// lanAddrs 是本机在局域网里的地址，告诉同事用，最可能打得开的在前。
func (a *App) lanAddrs() []string {
	nets, egress := a.nets.get()
	var online []string
	if len(nets) > 1 {
		for _, p := range a.peers.Snapshot() {
			if host, _, err := net.SplitHostPort(p.Addr); err == nil && p.Online {
				online = append(online, host)
			}
		}
	}
	out := []string{}
	for _, n := range rankNets(nets, egress, online) {
		if ip := n.ip(); !slices.Contains(out, ip) {
			out = append(out, ip)
		}
	}
	return out
}

// ---- 组播 ----

type announce struct {
	App  string `json:"app"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Port int    `json:"port"`
	Ask  bool   `json:"ask,omitempty"` // 请大家马上回应
	Bye  bool   `json:"bye,omitempty"` // 要退出了
}

// radio 收发组播。
type radio struct {
	ring chan struct{} // 有人问"谁在"，马上回应

	mu    sync.Mutex
	conns map[string]*net.UDPConn // 网卡和它的地址 -> 绑定在这张网卡上的组播连接
	base  *net.UDPConn            // 系统默认网卡上的监听，同一台电脑上的多个实例也靠它互相看到
	sent  time.Time
	heard bool // 听到过别人的组播，说明这个网络没有屏蔽它
	left  bool // 正在退出，除了 bye 什么都不再说

	send func(msg []byte) // 真正发出去，测试里换掉
}

func newRadio() *radio {
	r := &radio{ring: make(chan struct{}, 1), conns: map[string]*net.UDPConn{}}
	r.send = r.multicast
	return r
}

func groupAddr() *net.UDPAddr {
	ap, err := netip.ParseAddrPort(mcastAddr)
	if err != nil {
		log.Fatal(err)
	}
	return net.UDPAddrFromAddrPort(ap)
}

// multicast 在每张局域网网卡上各发一遍。调用时要持有 mu。
func (r *radio) multicast(msg []byte) {
	group := groupAddr()
	if conn, err := net.DialUDP("udp4", nil, group); err == nil {
		conn.Write(msg)
		conn.Close()
	}
	for key, conn := range r.conns {
		if _, err := conn.WriteToUDP(msg, group); err != nil {
			conn.Close()
			delete(r.conns, key) // 下次看网卡时重新打开
		}
	}
}

// tune 对着现在的网卡重新开一遍组播连接，换 WiFi、插网线以后能自动用上。返回 true 表示有新的。
func (r *radio) tune(listen func(*net.UDPConn)) (fresh bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	group := groupAddr()
	if r.base == nil {
		if conn, err := net.ListenMulticastUDP("udp4", nil, group); err == nil {
			r.base, fresh = conn, true
			go listen(conn)
		}
	}
	now := map[string]bool{}
	for _, n := range lanNets() {
		key := fmt.Sprintf("%d %s %s", n.ifi.Index, n.ifi.Name, n.net)
		now[key] = true
		if r.conns[key] != nil {
			continue
		}
		conn, err := net.ListenMulticastUDP("udp4", &n.ifi, group)
		if err != nil {
			continue
		}
		log.Printf("在网卡 %s（%s）上收发组播", n.ifi.Name, n.ip())
		r.conns[key], fresh = conn, true
		go listen(conn)
	}
	for key, conn := range r.conns {
		if !now[key] { // 网卡拔了，或者换了地址
			conn.Close()
			delete(r.conns, key)
		}
	}
	return fresh
}

// announce 告诉局域网里的人"我在这里"。ask 请大家马上回应，bye 是要走了。
func (a *App) announce(ask, bye bool) {
	r := a.radio
	r.mu.Lock()
	defer r.mu.Unlock()
	// 在锁里看：说过 bye 以后不能再冒出一句"我在这里"，不然同事那边又会显示在线
	if r.left && !bye {
		return
	}
	msg, _ := json.Marshal(announce{appName, a.me().ID, a.config().Nickname, a.port, ask, bye})
	r.send(msg)
	r.sent = time.Now()
}

// goodbye 在退出程序之前说一声要走了，之后不再广播。
func (a *App) goodbye() {
	if !a.live.Load() || !a.permsAsked() {
		return
	}
	a.radio.mu.Lock()
	a.radio.left = true
	a.radio.mu.Unlock()
	a.announce(false, true)
}

// discoveryLoop 每 10 秒广播一次"我在这里"，同时收听别人的。
func (a *App) discoveryLoop() {
	r := a.radio
	if !r.tune(a.listen) {
		log.Printf("组播监听失败，自动发现不可用，可以按 IP 添加")
	}
	tuned := time.Time{}
	for {
		// 每次顺便看一眼网卡有没有变
		now, fresh := time.Now().Round(0), false
		if due, long := sinceTuned(tuned, now); due {
			fresh = r.tune(a.listen) || long
			tuned = now
		}
		a.announce(fresh, false)
		select {
		case <-time.After(announceEvery):
		case <-r.ring:
			r.mu.Lock()
			wait := time.Second - time.Since(r.sent) // 好几个人同时在问，一秒回应一次就够了
			r.mu.Unlock()
			time.Sleep(wait)
		}
	}
}

// sinceTuned 看离上次看网卡（last）隔了多久：due 是该再看一眼了；long 是隔得比预想的久很多，
// 说明刚启动，或者电脑刚睡醒。单调时钟在睡眠时不走，所以按墙上的时间比；有人把时间往回调过时差是负的，也算很久。
func sinceTuned(last, now time.Time) (due, long bool) {
	gap := now.Sub(last).Abs()
	return gap >= announceEvery, gap > 3*announceEvery
}

func (a *App) listen(conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		n, src, err := conn.ReadFromUDP(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // 比如 Windows 上收到一个太大的包也算错误，不能就此不听了
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var m announce
		if json.Unmarshal(buf[:n], &m) == nil {
			a.hear(m, src.IP.String())
		}
	}
}

// hear 处理听到的一句广播，ip 是它从哪来的。
func (a *App) hear(m announce, ip string) {
	if m.App != appName || m.ID == a.me().ID || m.Port <= 0 || m.Port > 65535 {
		return
	}
	if lanHost != "" { // 开发时的实例都只在本机监听，广播却是从局域网地址发出来的
		ip = lanHost
	}
	a.radio.mu.Lock()
	a.radio.heard = true
	a.radio.mu.Unlock()
	addr := net.JoinHostPort(ip, strconv.Itoa(m.Port))
	if m.Bye {
		a.peers.bye(m.ID, addr)
		return
	}
	if a.peers.seen(m.ID, m.Name, addr) {
		a.syncNow(m.ID)
	}
	if m.Ask {
		select {
		case a.radio.ring <- struct{}{}:
		default:
		}
	}
}

// ---- 按地址找 ----

// errSelf 表示那个地址上的程序用的是和这台一样的身份，一般就是本机。
var errSelf = errors.New("这是本机")

// reach 按地址找一台电脑，找到了就记下，新发现的马上同步。
func (a *App) reach(ctx context.Context, addr string) (*peerInfo, error) {
	info, err := a.fetchInfo(ctx, addr)
	if err != nil {
		return nil, err
	}
	if info.ID == a.me().ID {
		return nil, errSelf
	}
	if a.peers.met(info, addr) {
		a.syncNow(info.ID)
	}
	return info, nil
}

// knownLoop 按记着的地址去找：用户按 IP 添加的，和以前见过的成员。
// 组播到不了的同事（不在一个网段、WiFi 屏蔽了组播），程序重启以后靠它重新连上。
func (a *App) knownLoop() {
	for {
		a.tryKnown()
		time.Sleep(offlineEvery)
	}
}

// tryKnown 试一遍记着的、还没找到是谁的地址。找到过的由平时的同步去试。
func (a *App) tryKnown() {
	addrs := slices.Clone(a.config().ManualPeers)
	for _, pj := range a.active() {
		addrs = append(addrs, pj.members.addrs()...)
	}
	slices.Sort(addrs)
	var wg sync.WaitGroup
	for _, addr := range slices.Compact(addrs) {
		if !a.peers.hasAddr(addr) {
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
				defer cancel()
				a.reach(ctx, addr)
			})
		}
	}
	wg.Wait()
}

const maxManual = 50 // 按 IP 添加的最多记这么多个，再加就忘掉最早的

// addManual 按用户填的 IP 添加一台电脑。也认电脑名、带端口的地址，和整个粘贴过来的链接。
func (a *App) addManual(input string) (*peerInfo, error) {
	host, port := splitAddr(input)
	if host == "" {
		return nil, errors.New("先填对方电脑的 IP")
	}
	if port == "" {
		port = strconv.Itoa(a.port)
	}
	ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
	defer cancel()
	ip, err := a.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(ip, port)
	info, err := a.reach(ctx, addr)
	switch {
	case errors.Is(err, errSelf) && port == strconv.Itoa(a.port) && a.ownIP(ip):
		return nil, errors.New("这是你自己这台电脑的地址，要填对方电脑的 IP")
	case errors.Is(err, errSelf):
		return nil, errors.New("对方和这台电脑用着同一个身份，不能添加。多半是换电脑时把程序的数据一起拷过去了")
	case err != nil:
		return nil, fmt.Errorf("连不上 %s：请确认对方程序已打开、在同一个局域网，并且防火墙已允许", ip)
	}
	if slices.Contains(a.config().ManualPeers, addr) {
		return info, nil
	}
	return info, a.editConfig(func(c *Config) {
		list := append(slices.Clone(c.ManualPeers), addr)
		c.ManualPeers = list[max(len(list)-maxManual, 0):]
	})
}

// splitAddr 从用户填的内容里认出地址和端口（没写端口时是空的）。全角字符、中文输入法打出来的句号也认。
func splitAddr(input string) (host, port string) {
	s := strings.Map(func(r rune) rune {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			return r - 0xFEE0
		case r == '。':
			return '.'
		case r == '\u3000':
			return ' '
		}
		return r
	}, input)
	s = strings.TrimSpace(s)
	if _, rest, ok := strings.Cut(s, "://"); ok {
		s = rest
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		return strings.TrimSpace(h), strings.TrimSpace(p)
	}
	return strings.Trim(s, "[]"), ""
}

// lookupIP 查电脑名对应的 IP，测试里换掉。
var lookupIP = net.DefaultResolver.LookupNetIP

// lookup 把用户填的变成 IP。填的是电脑名时先查出 IP：同事之间只按 IP 访问，用名字访问的会被当成别的网站挡掉，见 directHost。
func (a *App) lookup(ctx context.Context, host string) (string, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.String(), nil
	}
	nets, _ := a.nets.get()
	// 对方有几个地址时，先用和本机同网段的。只要局域网里的：开着代理时，随便什么名字都能查出一个假的地址
	far := func(ip netip.Addr) int {
		switch {
		case slices.ContainsFunc(nets, func(n lanNet) bool { return n.net.Contains(ip.AsSlice()) }):
			return 0
		case ip.IsPrivate():
			return 1
		case ip.IsLinkLocalUnicast() || ip.IsLoopback():
			return 2
		}
		return 3
	}
	ips, err := lookupIP(ctx, "ip4", host)
	for i := range ips {
		ips[i] = ips[i].Unmap()
	}
	ips = slices.DeleteFunc(ips, func(ip netip.Addr) bool { return far(ip) == 3 })
	if len(ips) == 0 {
		log.Printf("查不到电脑 %q 的局域网地址：%v", host, err)
		return "", fmt.Errorf("找不到叫“%s”的电脑，请改填它的 IP，比如 192.168.1.20", store.CleanName(host, 40))
	}
	return slices.MinFunc(ips, func(x, y netip.Addr) int { return cmp.Compare(far(x), far(y)) }).String(), nil
}

// ownIP 判断一个地址是不是本机的。
func (a *App) ownIP(ip string) bool {
	x := net.ParseIP(ip)
	return x != nil && x.IsLoopback() || slices.Contains(a.lanAddrs(), ip)
}

// invitedAddr 检查邀请链接里带来的地址（IP:端口）。随便哪个网页都能拼一个这样的链接让程序去连，
// 所以只认内网的 IPv4；开发时的实例都在本机，才接受回环地址。不合格的当成没有。
func invitedAddr(s string) string {
	ap, err := netip.ParseAddrPort(s)
	if err != nil || ap.Port() == 0 {
		return ""
	}
	if ip := ap.Addr(); ip.Is4() && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || (lanHost != "" && ip.IsLoopback())) {
		return ap.String()
	}
	return ""
}

// ---- 扫网段 ----

// subnetScanLoop 是组播被屏蔽时的兜底：隔一阵挨个询问本网段的地址。
func (a *App) subnetScanLoop() {
	for {
		time.Sleep(announceEvery)
		if gap := a.scanEvery(); gap > 0 {
			a.look.scanOnce(gap, a.scanSubnets)
		}
	}
}

// scanEvery 是现在该隔多久扫一遍网段，0 是不用扫。一台在线的都没有时常扫（见过但已经离线的不算，对方换了 IP 也能重新找到）；
// 有人在线、却从没听到过谁的组播，多半是被屏蔽了，别的同事只能靠扫的，偶尔扫一遍。
func (a *App) scanEvery() time.Duration {
	a.radio.mu.Lock()
	heard := a.radio.heard
	a.radio.mu.Unlock()
	switch {
	case !a.peers.anyOnline():
		return scanIdleGap
	case !heard:
		return scanDeafGap
	}
	return 0
}

func (a *App) scanSubnets() {
	if lanHost != "" {
		return // 开发时的实例都只在本机监听，扫不到
	}
	nets, _ := a.nets.get()
	if real := slices.DeleteFunc(slices.Clone(nets), func(n lanNet) bool { return n.virtual }); len(real) > 0 {
		nets = real
	}
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	for _, n := range nets {
		base := n.net.IP
		for i := byte(1); i < 255; i++ {
			if i == base[3] {
				continue
			}
			addr := net.JoinHostPort(net.IPv4(base[0], base[1], base[2], i).String(), strconv.Itoa(a.port))
			sem <- struct{}{}
			wg.Go(func() {
				defer func() { <-sem }()
				ctx, cancel := context.WithTimeout(context.Background(), scanTimeout)
				defer cancel()
				a.reach(ctx, addr)
			})
		}
	}
	wg.Wait()
}

// ---- 选项目时看附近有什么 ----

// lookout 是"选择项目"窗口开着时找附近电脑的情况。窗口开着时网页每秒问一次，不问了就是关了。
type lookout struct {
	mu       sync.Mutex
	since    time.Time // 这一次从什么时候开始找的
	polled   time.Time // 网页上次来问
	called   time.Time // 上次组播"谁在"
	scanned  time.Time // 上次扫完网段
	scanning bool
}

// active 判断是不是有人正在找。
func (l *lookout) active() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Since(l.polled) < lookPatience
}

// scanOnce 在后台扫一遍网段。正在扫，或者离上次还不到 gap 时不扫。
func (l *lookout) scanOnce(gap time.Duration, scan func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.scanning || (!l.scanned.IsZero() && time.Since(l.scanned) < gap) {
		return
	}
	l.scanning = true
	go func() {
		scan()
		l.mu.Lock()
		l.scanning, l.scanned = false, time.Now()
		l.mu.Unlock()
	}()
}

// lookAround：网页在找项目。马上问一声"谁在"，顺便试一遍记着的地址；过几秒还一台都没有就扫网段。
// 返回是不是还在找。
func (a *App) lookAround() (searching bool) {
	l := &a.look
	l.mu.Lock()
	now := time.Now()
	first := now.Sub(l.polled) > lookFirst // 窗口刚打开
	if l.polled = now; first {
		l.since = now
	}
	call := now.Sub(l.called) >= lookAgain
	if call {
		l.called = now
	}
	waited := now.Sub(l.since)
	l.mu.Unlock()

	if a.live.Load() {
		if call {
			go a.announce(true, false)
		}
		if first {
			go a.tryKnown()
			a.syncAll()
		}
		if waited >= lookPatience && !a.peers.anyOnline() {
			a.look.scanOnce(scanGap, a.scanSubnets)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return waited < lookFirst || l.scanning
}

// permsAsked 判断问没问过系统权限。没问过时不碰局域网，一碰系统就会弹出询问。
func (a *App) permsAsked() bool {
	select {
	case <-a.perms.asked:
		return true
	default:
		return false
	}
}

// nearbyProject 是附近的一个项目，列给用户选。
type nearbyProject struct {
	Ref    string   `json:"ref"`
	Name   string   `json:"name"`
	Online []string `json:"online"` // 开着程序、在这个项目里的人
	Joined bool     `json:"joined"`
	ID     string   `json:"id,omitempty"` // 项目标记，加入了的才有
}

// otherVersion 是附近开着程序、但版本不能互通的电脑。
type otherVersion struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Newer   bool   `json:"newer"` // 对方更新，该更新的是这台
}

func (a *App) mismatch() []otherVersion {
	out := []otherVersion{}
	for _, d := range a.peers.Snapshot() {
		if d.Online && d.checked && d.Proto != protocol {
			out = append(out, otherVersion{d.Name, d.Version, d.Proto > protocol})
		}
	}
	return out
}

// nearbyProjects 是附近的人正在用的项目。同一个项目几个人都在用，只列一次。
func (a *App) nearbyProjects() (projects []nearbyProject, devices int) {
	mine := map[string]*Project{}
	for _, pj := range a.active() {
		mine[pj.linkRef()] = pj
	}
	at := map[string]int{}
	projects = []nearbyProject{}
	for _, d := range a.peers.Snapshot() {
		if !d.Online {
			continue
		}
		devices++
		if d.Proto != protocol {
			continue
		}
		for _, p := range d.projects {
			i, ok := at[p.Ref]
			if !ok {
				i = len(projects)
				at[p.Ref] = i
				x := nearbyProject{Ref: p.Ref, Name: p.Name, Online: []string{}}
				if pj := mine[p.Ref]; pj != nil {
					x.Joined, x.ID, x.Name = true, pj.id, pj.config().Name
				}
				projects = append(projects, x)
			}
			if x := &projects[i]; d.Name != "" && !slices.Contains(x.Online, d.Name) {
				x.Online = append(x.Online, d.Name)
			}
		}
	}
	slices.SortStableFunc(projects, func(x, y nearbyProject) int { return cmp.Or(cmp.Compare(x.Name, y.Name), cmp.Compare(x.Ref, y.Ref)) })
	return projects, devices
}

// nearbyName 是这次运行里听说过的一个项目的名称，说起它的人已经下线了也算。
func (a *App) nearbyName(ref string) string {
	for _, d := range a.peers.Snapshot() {
		for _, p := range d.projects {
			if p.Ref == ref {
				return p.Name
			}
		}
	}
	return ""
}

// apiNearby 给"选择项目"窗口：附近的人在用哪些项目。被问到就表示有人在找，会马上去找一遍。
func (a *App) apiNearby(w http.ResponseWriter, r *http.Request) {
	if !a.permsAsked() {
		writeJSON(w, map[string]any{"searching": false, "devices": 0, "projects": []nearbyProject{}, "mismatch": []otherVersion{}})
		return
	}
	searching := a.lookAround()
	projects, devices := a.nearbyProjects()
	writeJSON(w, map[string]any{"searching": searching, "devices": devices, "projects": projects, "mismatch": a.mismatch()})
}

// directHost 判断请求是不是直接用 IP（或者 localhost、局域网里的 .local 名字）访问的。
// 恶意网站能把自己的域名指到这台电脑（DNS 重绑定），让浏览器替它来读东西，那时 Host 一定是它的域名。
func directHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	_, err := netip.ParseAddr(host)
	return err == nil || host == "localhost" || strings.HasSuffix(host, ".local")
}
