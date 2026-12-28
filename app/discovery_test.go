package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lanreview/internal/store"
)

// onAir 把 a 广播的话接下来，不真的发到网络上。返回的函数取走到现在为止说过的。
func onAir(t *testing.T, a *App) func() []announce {
	t.Helper()
	said := make(chan announce, 100)
	a.radio.send = func(msg []byte) {
		var m announce
		if err := json.Unmarshal(msg, &m); err != nil {
			t.Errorf("广播的内容不对：%s", msg)
		}
		said <- m
	}
	return func() (out []announce) {
		for {
			select {
			case m := <-said:
				out = append(out, m)
			case <-time.After(30 * time.Millisecond):
				return out
			}
		}
	}
}

// 没填用户名也广播、也能被找到；退出时说一声 bye，之后不再冒出"我在这里"。
func TestAnnounce(t *testing.T) {
	a, err := newApp(t.TempDir(), 28380)
	regressionCheck(t, err)
	a.perms.asked = closedChan()
	a.live.Store(true)
	defer a.live.Store(false)
	heard := onAir(t, a)
	a.announce(false, false)
	if m := heard(); len(m) != 1 || m[0].ID != a.me().ID || m[0].Name != "" || m[0].Port != 28380 || m[0].Ask || m[0].Bye {
		t.Fatalf("还没填用户名也应该广播：%+v", m)
	}
	send := a.radio.send
	a.radio.send = func(msg []byte) {
		if !a.radio.left {
			t.Error("要先停下别的广播再说再见，不然可能紧接着又冒出一句“我在这里”")
		}
		send(msg)
	}
	a.goodbye()
	a.announce(true, false)
	if m := heard(); len(m) != 1 || !m[0].Bye {
		t.Fatalf("退出前应该说一声，之后不再广播：%+v", m)
	}
}

func closedChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// 平时 10 秒看一眼网卡；刚启动、睡醒、时间被往回调过，都要看，并且请大家马上回应。
func TestSinceTuned(t *testing.T) {
	now := time.Now().Round(0)
	for _, c := range []struct {
		last      time.Time
		due, long bool
	}{
		{time.Time{}, true, true}, {now.Add(-5 * time.Second), false, false}, {now.Add(-announceEvery), true, false},
		{now.Add(-time.Hour), true, true}, {now.Add(24 * time.Hour), true, true},
	} {
		if due, long := sinceTuned(c.last, now); due != c.due || long != c.long {
			t.Errorf("上次是 %v：%v %v，应该是 %v %v", now.Sub(c.last), due, long, c.due, c.long)
		}
	}
}

// 听到 ask 马上回应；听到 bye 马上显示离线，但只认从他自己的地址发来的；乱七八糟的不理。
func TestHear(t *testing.T) {
	a := newTestApp(t, "A")
	id := fakeID()
	msg := announce{App: appName, ID: id, Name: "小王\n<b>" + strings.Repeat("长", 50), Port: 28380}
	a.hear(msg, "192.168.1.20")
	d := a.peers.Snapshot()
	if len(d) != 1 || !d[0].Online || d[0].Addr != "192.168.1.20:28380" || len([]rune(d[0].Name)) != 20 || strings.Contains(d[0].Name, "\n") {
		t.Fatalf("应该记下，名字去掉换行、截到 20 个字：%+v", d)
	}
	rung := func() bool {
		select {
		case <-a.radio.ring:
			return true
		default:
			return false
		}
	}
	if rung() {
		t.Error("没有问的不用回应")
	}
	msg.Ask = true
	a.hear(msg, "192.168.1.20")
	a.hear(msg, "192.168.1.20")
	if !rung() || rung() {
		t.Error("有人问的应该回应一次")
	}
	msg.Ask, msg.Bye = false, true
	a.hear(msg, "192.168.1.66")
	if !a.peers.anyOnline() {
		t.Error("别的地址冒充他说再见，不应该算")
	}
	a.hear(msg, "192.168.1.20")
	if a.peers.anyOnline() {
		t.Error("说了再见应该马上显示离线")
	}
	msg.Bye = false
	for _, bad := range []announce{
		{App: "别的程序", ID: fakeID(), Port: 1}, {App: appName, ID: "peer-b", Port: 1}, {App: appName, ID: fakeID(), Port: 0},
		{App: appName, ID: fakeID(), Port: 70000}, {App: appName, ID: a.me().ID, Port: 1}, {App: appName, ID: id + "\n", Port: 1},
	} {
		a.hear(bad, "192.168.1.30")
	}
	if n := len(a.peers.Snapshot()); n != 1 {
		t.Errorf("不对的不应该登记，现在有 %d 台", n)
	}
}

// 有人在局域网里乱发一堆假的：最多记 500 台，真同事挤不掉。
func TestDeviceLimit(t *testing.T) {
	a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
	serve(t, b, a)
	serve(t, c, a)
	syncFrom(a, b)
	syncFrom(a, c)
	regressionCheck(t, c.removeProject(c.pj().id)) // C 退出了项目，很久没开程序
	syncFrom(a, c)
	a.peers.update(c.me().ID, func(p *Device) { p.LastSeen = time.Now().Add(-time.Hour).UnixMilli() })
	stale := fakeID()
	a.peers.seen(stale, "早就走了的", "192.168.1.20:1")
	a.peers.update(stale, func(p *Device) { p.LastSeen = time.Now().Add(-time.Hour).UnixMilli() })
	for i := range 5000 {
		a.peers.seen(fakeID(), strings.Repeat("假", 500), fmt.Sprintf("192.168.1.%d:%d", i%250+1, i+1))
	}
	list := a.peers.Snapshot()
	if len(list) > maxDevices {
		t.Errorf("最多记 %d 台，现在有 %d", maxDevices, len(list))
	}
	if !slices.ContainsFunc(list, func(d Device) bool { return d.ID == b.me().ID }) {
		t.Error("同事不应该被挤掉")
	}
	if slices.ContainsFunc(list, func(d Device) bool { return d.ID == stale }) {
		t.Error("离线很久、不在项目里的应该先清掉")
	}
	if people := a.pj().people(a.pj().peers()); !slices.ContainsFunc(people, func(p Person) bool { return p.ID == c.me().ID && p.Name == "C" }) {
		t.Errorf("以前的成员就算清掉了，成员列表里也要说得出名字：%+v", people)
	}
	if n := localDo(a, "GET", "/api/state", "").Body.Len(); n > 500<<10 {
		t.Errorf("网页拿到的状态有 %d 字节", n)
	}
	// 基本信息最多读 64 KB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, peerInfo{App: appName, ID: fakeID(), Name: strings.Repeat("大", 1<<20), Proto: protocol})
	}))
	defer srv.Close()
	if _, err := a.fetchInfo(context.Background(), strings.TrimPrefix(srv.URL, "http://")); err == nil {
		t.Error("一大段的基本信息不应该收")
	}
}

// 对方有几张网卡，几个地址轮着听到：连得通的不换，连不上了马上换另一个。
func TestSeveralAddresses(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	good := serve(t, b, a)
	syncFrom(a, b)
	id, other := b.me().ID, "127.0.0.1:1"
	if !a.peers.seen(id, "B", other) {
		t.Error("第一次听到另一个地址，应该马上试一次")
	}
	if a.peers.seen(id, "B", other) || a.peers.seen(id, "B", good) || a.peers.Snapshot()[0].Addr != good {
		t.Error("现在的地址好好的，之后轮着听到不应该来回换")
	}
	// 他换了网络：旧地址连不上，换成听到过的那个
	a.peers.update(id, func(p *Device) { p.Addr, p.spare = other, good })
	if more := a.syncPeer(a.peers.Snapshot()[0]); !more || a.peers.Snapshot()[0].Addr != good {
		t.Error("连不上应该换到另一个地址，马上再试")
	}
	if more := a.syncPeer(a.peers.Snapshot()[0]); more || !a.peers.Snapshot()[0].working() {
		t.Error("换过去应该就通了")
	}
	// 两个地址都不通时不会没完没了地来回换
	a.peers.update(id, func(p *Device) { p.Addr, p.spare = other, "127.0.0.1:2" })
	for n := 0; a.syncPeer(a.peers.Snapshot()[0]); n++ {
		if n > 3 {
			t.Fatal("两个都不通时应该停下")
		}
	}
}

// 几张网卡时，同事最可能打得开的地址排第一；虚拟网卡的排最后。
func TestRankNets(t *testing.T) {
	n := func(name, cidr string) lanNet {
		ip, ipn, err := net.ParseCIDR(cidr)
		regressionCheck(t, err)
		return lanNet{net.Interface{Name: name}, &net.IPNet{IP: ip.To4(), Mask: ipn.Mask}, virtualNIC(name)}
	}
	nets := []lanNet{
		n("vEthernet (WSL)", "172.28.112.1/20"), n("VirtualBox Host-Only Network", "192.168.56.1/24"),
		n("以太网 2", "10.10.10.5/24"), n("WLAN", "192.168.1.50/24"),
	}
	for _, c := range []struct {
		egress string
		online []string
		want   string
	}{
		{"192.168.1.50", nil, "192.168.1.50 10.10.10.5 172.28.112.1 192.168.56.1"},
		{"198.18.0.1", nil, "10.10.10.5 192.168.1.50 172.28.112.1 192.168.56.1"}, // 开着代理，默认出口是虚拟网卡
		{"192.168.1.50", []string{"10.10.10.7"}, "10.10.10.5 192.168.1.50 172.28.112.1 192.168.56.1"},
		{"10.10.10.5", []string{"192.168.1.7", "192.168.1.8", "10.10.10.7"}, "192.168.1.50 10.10.10.5 172.28.112.1 192.168.56.1"},
	} {
		var got []string
		for _, x := range rankNets(nets, c.egress, c.online) {
			got = append(got, x.ip())
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("默认出口 %s、在线同事 %v：%s，应该是 %s", c.egress, c.online, s, c.want)
		}
	}
	for name, want := range map[string]bool{
		"en0": false, "bridge0": false, "bridge100": true, "vmnet8": true, "VMware Network Adapter VMnet1": true,
		"docker0": true, "以太网": false, "Wi-Fi": false, "vEthernet (Default Switch)": true,
	} {
		if virtualNIC(name) != want {
			t.Errorf("%s 是不是虚拟网卡：应该是 %v", name, want)
		}
	}
}

// 用户填的地址：IP、带端口、整个链接、中文标点都认。
func TestSplitAddr(t *testing.T) {
	for in, want := range map[string][2]string{
		"":                                      {"", ""},
		"  ":                                    {"", ""},
		"192.168.1.20":                          {"192.168.1.20", ""},
		" 192.168.1.20:28381 ":                  {"192.168.1.20", "28381"},
		"192。168。1。20：28381":                    {"192.168.1.20", "28381"},
		"１９２．１６８．１．２０":                          {"192.168.1.20", ""},
		"http://192.168.1.20:28380/#c=abc&n=LA": {"192.168.1.20", "28380"},
		"192.168.1.20/":                         {"192.168.1.20", ""},
		"mac-studio.local":                      {"mac-studio.local", ""},
		"[fe80::1]:28380":                       {"fe80::1", "28380"},
		"fe80::1":                               {"fe80::1", ""},
	} {
		if h, p := splitAddr(in); h != want[0] || p != want[1] {
			t.Errorf("splitAddr(%q) = %q %q，应该是 %q", in, h, p, want)
		}
	}
}

// 按 IP 添加：没填、填了自己、对方是拷贝过去的同一份身份，都说得清楚；填电脑名先查成 IP。
func TestAddManual(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	sa, sb := httptest.NewServer(a.routes()), httptest.NewServer(b.routes())
	defer sa.Close()
	defer sb.Close()
	port := func(s *httptest.Server) string { return s.URL[strings.LastIndex(s.URL, ":")+1:] }
	a.port, _ = strconv.Atoi(port(sa))
	add := func(addr string) string {
		w := localDo(a, "POST", "/api/peers", fmt.Sprintf(`{"addr":%q}`, addr))
		if w.Code == 200 {
			return "ok"
		}
		return strings.TrimSpace(w.Body.String())
	}
	if s := add(" "); s != "先填对方电脑的 IP" {
		t.Errorf("没填时：%s", s)
	}
	if s := add("127.0.0.1"); !strings.Contains(s, "你自己这台电脑") {
		t.Errorf("填了自己：%s", s)
	}
	if s := add("127.0.0.1:1"); !strings.HasPrefix(s, "连不上 127.0.0.1：请确认") {
		t.Errorf("连不上时：%s", s)
	}
	setVar(t, &lookupIP, func(_ context.Context, _, host string) ([]netip.Addr, error) {
		switch host {
		case "xiaowang-mac": // 有几个地址，其中一个是局域网的
			return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("127.0.0.1")}, nil
		case "fake": // 开着代理时，不存在的名字也能查出地址
			return []netip.Addr{netip.MustParseAddr("198.18.0.120")}, nil
		}
		return nil, errors.New("no such host")
	})
	for _, name := range []string{"没有这台电脑的名字", "fake"} {
		if s := add(name); s != "找不到叫“"+name+"”的电脑，请改填它的 IP，比如 192.168.1.20" {
			t.Errorf("查不到名字时：%s", s)
		}
	}
	if s := add("xiaowang-mac:" + port(sb)); s != "ok" || !slices.Equal(a.config().ManualPeers, []string{"127.0.0.1:" + port(sb)}) {
		t.Errorf("填电脑名应该先查成 IP 再记下：%s %v", s, a.config().ManualPeers)
	}
	if d := a.peers.Snapshot(); len(d) != 1 || d[0].Name != "B" || !d[0].Online {
		t.Errorf("加好以后应该马上看得到：%+v", d)
	}
	b.id = a.id // 换电脑时把程序的数据一起拷过去了
	if s := add("127.0.0.1:" + port(sb)); !strings.HasPrefix(s, "对方和这台电脑用着同一个身份，不能添加") {
		t.Errorf("同一份身份时：%s", s)
	}
}

// 程序重启以后，组播到不了的同事靠上次的地址找回来。
func TestFindMembersAfterRestart(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, b, a)
	syncFrom(a, b)
	a.beforeExit()
	a2 := restart(t, a)
	a2.tryKnown()
	if d := a2.peers.Snapshot(); len(d) != 1 || d[0].ID != b.me().ID || !d[0].Online {
		t.Fatalf("应该按上次的地址找到 B：%+v", d)
	}
}

// 选项目窗口：附近的人在用哪些项目，哪些已经加入了，有没有版本不能互通的。
func TestNearby(t *testing.T) {
	a, b, c := newTestApp(t, "小王"), newTestApp(t, "小李"), newTestApp(t, "我")
	addTestProject(t, a, "品牌商单 88", "品牌商单")
	addTestProject(t, b, "品牌商单88", "品牌商单")
	c.perms.asked = closedChan()
	serve(t, a, c)
	serve(t, b, c)
	syncFrom(c, a)
	syncFrom(c, b)
	c.peers.met(&peerInfo{ID: fakeID(), Name: "老张", Version: "0.7.6"}, "192.168.1.30:28380")
	type view struct {
		Searching bool
		Devices   int
		Projects  []nearbyProject
		Mismatch  []otherVersion
	}
	ask := func() (v view) {
		t.Helper()
		w := localDo(c, "GET", "/api/nearby", "")
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return v
	}
	v := ask()
	if !v.Searching || v.Devices != 3 || len(v.Projects) != 2 || len(v.Mismatch) != 1 || v.Mismatch[0].Name != "老张" {
		t.Fatalf("附近的情况不对：%+v", v)
	}
	brand, mine := v.Projects[0], v.Projects[1]
	if brand.Name != "品牌商单" || brand.Joined || brand.ID != "" || strings.Join(brand.Online, " ") != "小李 小王" || brand.Ref != a.active()[1].linkRef() {
		t.Errorf("没加入的项目不对：%+v", brand)
	}
	if mine.Name != "测试项目" || !mine.Joined || mine.ID != c.pj().id {
		t.Errorf("加入了的项目要带上项目标记：%+v", mine)
	}
	c.perms.asked = make(chan struct{})
	if v := ask(); v.Searching || len(v.Projects) != 0 {
		t.Errorf("还没问过系统权限时不能碰网络：%+v", v)
	}
}

// 每次被问就组播一次"谁在"，2 秒内不重复；3 秒还一台都没有才扫网段，30 秒内不重复扫。
func TestLookAround(t *testing.T) {
	a, err := newApp(t.TempDir(), 0)
	regressionCheck(t, err)
	a.perms.asked = closedChan()
	setVar(t, &lanHost, "127.0.0.1") // 扫网段时不真的扫
	a.live.Store(true)
	defer a.live.Store(false)
	heard := onAir(t, a)
	shift := func(d time.Duration) { // 假装过了一阵
		a.look.mu.Lock()
		defer a.look.mu.Unlock()
		for _, x := range []*time.Time{&a.look.since, &a.look.polled, &a.look.called, &a.look.scanned} {
			if !x.IsZero() {
				*x = x.Add(-d)
			}
		}
	}
	scanned := func() bool {
		a.look.mu.Lock()
		defer a.look.mu.Unlock()
		return a.look.scanning || !a.look.scanned.IsZero()
	}
	for range 3 {
		if !a.lookAround() {
			t.Error("刚开始找，应该写着正在查找")
		}
	}
	if m := heard(); len(m) != 1 || !m[0].Ask {
		t.Fatalf("应该问一次谁在：%+v", m)
	}
	if !a.look.active() || scanned() {
		t.Error("应该算有人在找，还不用扫网段")
	}
	shift(2 * time.Second)
	a.lookAround()
	if m := heard(); len(m) != 1 {
		t.Errorf("过了 2 秒应该再问一次：%+v", m)
	}
	shift(1500 * time.Millisecond)
	a.lookAround()
	if !scanned() {
		t.Error("3 秒还一台都没有，应该扫网段")
	}
	waitFor(t, "扫完", func() bool { a.look.mu.Lock(); defer a.look.mu.Unlock(); return !a.look.scanning })
	shift(2 * time.Second)
	a.lookAround()
	shift(2 * time.Second)
	if a.lookAround() {
		t.Error("找了 5 秒以上、也没在扫网段，不应该还写着正在查找")
	}
	var scans atomic.Int32
	for _, c := range []struct {
		ago  time.Duration
		want int32
	}{{10 * time.Second, 0}, {31 * time.Second, 1}, {0, 1}} {
		a.look.mu.Lock()
		a.look.scanned = time.Now().Add(-c.ago)
		a.look.mu.Unlock()
		a.look.scanOnce(scanGap, func() { scans.Add(1) })
		waitFor(t, "扫完", func() bool { a.look.mu.Lock(); defer a.look.mu.Unlock(); return !a.look.scanning })
		if scans.Load() != c.want {
			t.Errorf("离上次 %v：一共扫了 %d 次，应该是 %d", c.ago, scans.Load(), c.want)
		}
	}
	shift(time.Minute)
	if a.look.active() {
		t.Error("网页不问了，就是窗口关了")
	}
}

// 从附近的项目里选：验证码对不上就地提示，什么都不留下；对得上就加入，成员刚好都下线了也行，名称用那个项目的。
func TestJoinFromNearby(t *testing.T) {
	a := newTestApp(t, "A")
	b, err := newApp(t.TempDir(), 0)
	regressionCheck(t, err)
	regressionCheck(t, b.setNickname("B"))
	serve(t, a, b)
	syncFrom(b, a)
	parent := t.TempDir()
	ref := a.pj().linkRef()
	join := func(code, ref string) (int, string) {
		w := localDo(b, "POST", "/api/projects", fmt.Sprintf(`{"code":%q,"ref":%q,"name":"随便","dir":%q,"newFolder":true}`, code, ref, parent))
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	for _, bad := range []string{"别的验证码 9", "太短", ""} {
		if code, msg := join(bad, ref); code != 400 || msg != "验证码不对，请核对后再试" {
			t.Errorf("验证码 %q 对不上：%d %s", bad, code, msg)
		}
	}
	if entries, _ := filepath.Glob(filepath.Join(parent, "*")); len(entries) != 0 || len(b.config().Projects) != 0 {
		t.Fatalf("验证码不对时不应该留下东西：%v", entries)
	}
	// 成员在线时也不用再确认一遍：选的就是它
	c, err := newApp(t.TempDir(), 0)
	regressionCheck(t, err)
	regressionCheck(t, c.setNickname("C"))
	serve(t, a, c)
	syncFrom(c, a)
	if w := localDo(c, "POST", "/api/projects", fmt.Sprintf(`{"code":%q,"ref":%q,"dir":%q,"newFolder":true}`, testCode, ref, t.TempDir())); w.Code != 200 || c.pj().config().Name != "测试项目" {
		t.Errorf("A 在线时应该直接加入：%d %s", w.Code, w.Body.String())
	}
	a.peers = newPeers()
	b.peers.update(a.me().ID, func(p *Device) { p.LastSeen = 0 }) // A 刚好下线了
	if code, msg := join(testCode, ref); code != 200 {
		t.Fatalf("对得上就应该能加入：%d %s", code, msg)
	}
	if c := b.pj().config(); c.Name != "测试项目" || filepath.Base(c.ShareDir) != "测试项目" {
		t.Errorf("名称应该用那个项目的：%+v", c)
	}
}

// 有的电脑听得到、却连不上：查验证码、加入、新建项目时都不能等它。
func TestFindDoesNotWaitForDeadPeer(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	syncFrom(b, a)
	ln, err := net.Listen("tcp", "127.0.0.1:0") // 从来不回应
	regressionCheck(t, err)
	defer ln.Close()
	dead := fakeID()
	b.peers.seen(dead, "连不上的", ln.Addr().String())
	find := func(code string) foundProject {
		t.Helper()
		key, err := projectKey(code)
		regressionCheck(t, err)
		start := time.Now()
		out := b.findProject(context.Background(), key)
		if d := time.Since(start); d > time.Second {
			t.Errorf("查“%s”用了 %v", code, d)
		}
		return out
	}
	if out := find(testCode); out.Name != "测试项目" || !slices.Equal(out.Members, []string{"A"}) {
		t.Errorf("知道 A 在用，应该马上问到：%+v", out)
	}
	b.peers.update(dead, func(p *Device) { p.since = time.Now().Add(-time.Minute) })
	if out := find("没有人用的 001"); out.Name != "" || len(out.Members) != 0 {
		t.Errorf("没人在用这个码：%+v", out)
	}
}

// 邀请链接里带着邀请人的地址：发现不了他时靠它连上，查得到项目。只认内网地址。
func TestFindByInvitedAddr(t *testing.T) {
	a := newTestApp(t, "A")
	b, err := newApp(t.TempDir(), 0)
	regressionCheck(t, err)
	srv := httptest.NewServer(a.routes())
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	find := func() string {
		return localDo(b, "POST", "/api/projects/find", fmt.Sprintf(`{"code":%q,"addr":%q}`, testCode, addr)).Body.String()
	}
	if s := find(); strings.Contains(s, "测试项目") || len(b.peers.Snapshot()) != 0 {
		t.Fatalf("正式的程序不接受回环地址：%s", s)
	}
	setVar(t, &lanHost, "127.0.0.1")
	if s := find(); !strings.Contains(s, `"name":"测试项目"`) || !strings.Contains(s, `"members":["A"]`) {
		t.Fatalf("应该按地址连上、查到项目：%s", s)
	}
	lanHost = ""
	for s, want := range map[string]string{
		"192.168.1.10:28380": "192.168.1.10:28380", "10.0.0.8:80": "10.0.0.8:80", "169.254.3.4:28380": "169.254.3.4:28380",
		"8.8.8.8:28380": "", "127.0.0.1:28380": "", "192.168.1.10": "", "evil.example:80": "", "192.168.1.10:0": "", "[fe80::1]:80": "", "": "",
	} {
		if got := invitedAddr(s); got != want {
			t.Errorf("invitedAddr(%q) = %q，应该是 %q", s, got, want)
		}
	}
}

// 新同事装好打开了程序，但组播到不了：他正开着分享页，直接到他的地址上问一句就知道了。
func TestVisitorProbe(t *testing.T) {
	a := newTestApp(t, "邀请人")
	b, err := newApp(t.TempDir(), 0)
	regressionCheck(t, err)
	setVar(t, &lanHost, "127.0.0.1")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	regressionCheck(t, err)
	a.port = ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	onAir(t, a)
	goLive(t, a)
	r := httptest.NewRequest("GET", "http://192.168.1.10:28380/guide/status", nil)
	r.RemoteAddr = "127.0.0.1:50000"
	if got := a.visitorAppPort(r); got != 0 {
		t.Errorf("程序没开时应该是 0：%d", got)
	}
	ln, err = net.Listen("tcp", ln.Addr().String())
	regressionCheck(t, err)
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: b.routes()}}
	srv.Start()
	defer srv.Close()
	if got := a.visitorAppPort(r); got != a.port {
		t.Fatalf("应该发现他的程序开着：%d", got)
	}
	if d := a.peers.Snapshot(); len(d) != 1 || d[0].Name != "" {
		t.Fatalf("还没起名的也应该记下：%+v", d)
	}
	if out := a.pj().outsiders(a.pj().peers()); len(out) != 1 {
		t.Errorf("成员窗口“附近的电脑”里应该有他：%+v", out)
	}
}

// 同事重新打开程序、刚加入项目、退出项目：这边马上就看得到，不用等下一轮（测试里没有平时那一轮，不马上去看就一直看不到）。
func TestReturningPeer(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	srv, tr := watch(t, b, nil)
	introduce(b, a, srv.URL)
	syncFrom(a, b)
	syncFrom(b, a) // 两边早就认识，A 以为 B 离线了，B 却一直开着
	online := func() bool { p := peerNamed(a.pj(), "B"); return p != nil && p.Online }
	a.peers.update(b.me().ID, func(p *Device) { p.LastSeen, p.triedAt = 0, time.Now().Add(-10*time.Second) })
	goLive(t, a, b)
	tr.reset()
	b.syncAll()
	waitFor(t, "A 认出 B 回来了", online)
	settle(t, a, b)
	if n := tr.count("GET /peer/info"); n > 3 {
		t.Errorf("他连着来了几次，不用跟着去同步 %d 次", n)
	}
	// B 查了一下验证码，过一会儿加入 A 的另一个项目
	const code = "第二个项目 2"
	addTestProject(t, a, code, "二")
	key, _ := projectKey(code)
	if out := b.findProject(context.Background(), key); len(out.Members) != 1 {
		t.Fatalf("应该查到 A 在用：%+v", out)
	}
	settle(t, a, b)
	b2 := addTestProject(t, b, code, "二")
	waitFor(t, "两边在新项目里互相看到", func() bool {
		x, y := peerNamed(a.active()[1], "B"), peerNamed(b2, "A")
		return x != nil && x.Online && y != nil && y.Online
	})
	// B 退出这个项目：A 马上看得到他不在了，另一个项目不受影响
	settle(t, a, b)
	regressionCheck(t, b.removeProject(b2.id))
	waitFor(t, "A 看到 B 退出了", func() bool { return !peerNamed(a.active()[1], "B").Online })
	if !online() {
		t.Error("B 还在第一个项目里")
	}
}

// 新成员加入以后，大家马上看得到他。以前没有共同的项目，对方从来没来过，不能因此当他连不过来、不去跟他说。
func TestNewMemberSeenAtOnce(t *testing.T) {
	setVar(t, &pushWait, 25*time.Second)
	a := newTestApp(t, "A")
	b, err := newApp(t.TempDir(), 0)
	regressionCheck(t, err)
	regressionCheck(t, b.setNickname("B"))
	serve(t, a, b)
	srv, tr := watch(t, a, nil)
	introduce(a, b, srv.URL)
	serve(t, b, a)
	goLive(t, a, b)
	a.syncAll()
	b.syncAll()
	settle(t, a, b)
	b.peers.update(a.me().ID, func(p *Device) { p.since = time.Now().Add(-time.Minute) })
	key, _ := projectKey(testCode)
	if out := b.findProject(context.Background(), key); len(out.Members) != 1 { // 网页上先查一下
		t.Fatalf("应该查到 A 在用：%+v", out)
	}
	settle(t, a, b)
	addTestProject(t, b, testCode, "测试项目")
	waitFor(t, "两边互相看到", func() bool {
		x, y := peerNamed(a.pj(), "B"), peerNamed(b.pj(), "A")
		return x != nil && x.Online && y != nil && y.Online
	})
	settle(t, a, b)
	id := writeNote(t, b.pj(), "刚加入就写的")
	waitFor(t, "A 拿到", func() bool { return a.pj().getStore().Has(id) })
	if tr.count("POST /peer/record") != 0 {
		t.Errorf("A 自己会来取，不用送：%v", tr.asked())
	}
}

// 刚和对方有了共同的项目：说一声，等他自己来取，不急着送过去。他以前没来过是没有理由来，不是连不过来。
func TestNewProjectWaitsForPeer(t *testing.T) {
	setVar(t, &pushWait, 25*time.Second)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	writeNote(t, b.pj(), "以前写的")
	dir := b.pj().config().ShareDir
	regressionCheck(t, b.removeProject(b.pj().id))
	srv, tr := watch(t, a, nil) // A 的后台没跑起来，跟他说了也不会来
	introduce(a, b, srv.URL)
	goLive(t, b)
	b.syncAll()
	settle(t, b)
	b.peers.update(a.me().ID, func(p *Device) { p.since = time.Now().Add(-time.Minute) })
	_, _, err := b.addProject(context.Background(), newProject{Code: testCode, Dir: dir, Join: true})
	regressionCheck(t, err)
	waitFor(t, "B 看到 A", func() bool { p := peerNamed(b.pj(), "A"); return p != nil && p.Online })
	settle(t, b)
	waitFor(t, "跟 A 说一声", func() bool { return tr.count("POST /peer/poke") > 0 })
	if tr.count("POST /peer/record") != 0 {
		t.Errorf("应该先等他来取：%v", tr.asked())
	}
}

// 广播谁都能冒充：连通过的电脑，名字以他自己说的为准。他换了网络先来找这边时，来访的 IP 当备用地址。
func TestTrustVerifiedInfo(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, b, a)
	syncFrom(a, b)
	id := b.me().ID
	a.hear(announce{App: appName, ID: id, Name: "冒充的名字", Port: 28380}, "192.168.1.66")
	if d := a.peers.Snapshot()[0]; d.Name != "B" || strings.HasPrefix(d.Addr, "192.168.1.66") {
		t.Errorf("不应该被广播改掉：%+v", d)
	}
	a.peers.update(id, func(p *Device) { p.Addr, p.spare, p.okAt = "10.0.0.5:28380", "", time.Time{} })
	a.peers.came(id, "192.168.1.30")
	if d := a.peers.Snapshot()[0]; d.spare != "192.168.1.30:28380" {
		t.Errorf("应该记下他现在的 IP：%q", d.spare)
	}
}

func TestDirectHost(t *testing.T) {
	for h, want := range map[string]bool{
		"192.168.1.20:28380": true, "192.168.1.20": true, "localhost:28380": true, "[::1]:28380": true, "[fe80::1%25en0]:1": true,
		"mac.local": true, "Mac.LOCAL.:28380": true, "evil.example": false, "192.168.1.20.evil.example:80": false, "local": false, "": false,
	} {
		if directHost(h) != want {
			t.Errorf("directHost(%q) 应该是 %v", h, want)
		}
	}
}

// 用户名里粘贴进来的换行去掉，长度照旧限制。
func TestNicknameCleaned(t *testing.T) {
	a := newTestApp(t, "A")
	regressionCheck(t, a.setNickname(" 小\n王\u202e "))
	if n := a.config().Nickname; n != "小王" {
		t.Errorf("用户名应该是 小王：%q", n)
	}
	for _, bad := range []string{"", " \n ", strings.Repeat("长", store.MaxPersonName+1)} {
		if a.setNickname(bad) == nil {
			t.Errorf("%q 不应该能用", bad)
		}
	}
}

// 同事按 IP 连过来了，这边却没发现他（组播到不了）：顺着他的 IP 回去找，两边都看得到。
func TestCallBackVisitor(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	srv := httptest.NewServer(b.routes())
	defer srv.Close()
	// 大家的程序都用同一个端口，回去找时就试自己的端口。测试里两个都在本机，直接写成 B 的
	a.port, _ = strconv.Atoi(srv.URL[strings.LastIndex(srv.URL, ":")+1:])
	syncFrom(b, a)
	if len(a.peers.Snapshot()) != 0 {
		t.Fatal("后台没跑起来时不会去找")
	}
	goLive(t, a)
	syncFrom(b, a)
	waitFor(t, "A 也看到 B", func() bool { p := peerNamed(a.pj(), "B"); return p != nil && p.Online })
	if a.peers.callBack(b.me().ID) {
		t.Error("已经发现了的不用再回去找")
	}
	id := fakeID()
	if !a.peers.callBack(id) || a.peers.callBack(id) {
		t.Error("没发现过的去找一次，30 秒内不重复")
	}
}

// 平时多久扫一遍网段：一台都没有时常扫；有人在线却从没听到过组播，偶尔扫；听得到组播就不扫。
func TestScanEvery(t *testing.T) {
	a := newTestApp(t, "A")
	if a.scanEvery() != scanIdleGap {
		t.Error("一台都没有时应该常扫")
	}
	a.peers.met(&peerInfo{ID: fakeID(), Name: "按 IP 添加的"}, "192.168.1.20:28380")
	if a.scanEvery() != scanDeafGap {
		t.Error("有人在线、没听到过组播，应该偶尔扫一遍")
	}
	a.hear(announce{App: appName, ID: fakeID(), Name: "B", Port: 28380}, "192.168.1.21")
	if a.scanEvery() != 0 {
		t.Error("听得到组播就不用扫")
	}
}

// 对方退出了，那句 bye 没听到（组播到不了）：端口拒绝连接就说明程序没开，马上算离线，不用等 25 秒。
func TestOfflineAtOnce(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	srv, _ := watch(t, b, nil)
	introduce(b, a, srv.URL)
	online := func() bool { return peerNamed(a.pj(), "B").Online }
	syncFrom(a, b)
	if !online() {
		t.Fatal("B 应该在线")
	}
	srv.Close()
	syncFrom(a, b)
	if online() {
		t.Error("B 的程序已经退出，应该马上显示离线")
	}
}
