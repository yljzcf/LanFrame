package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lanreview/internal/platform"
)

// 第一次打开时只在本机监听、什么都不看；点"开始"后换成对局域网开放的监听，按顺序触发，之后不再问。
func TestAskPerms(t *testing.T) {
	if len(platform.PermKinds) == 0 {
		t.Skip("这个系统没有要问的权限")
	}
	old := lanHost
	lanHost = "127.0.0.1" // 测试里不真的对局域网开放，免得系统弹出询问
	defer func() { lanHost = old }()
	if got := listenAddr(Config{}, 28380); got != "127.0.0.1:28380" {
		t.Fatalf("没问过权限时应该只在本机监听：%s", got)
	}
	lanHost = ""
	if got := listenAddr(Config{Nickname: "A"}, 28380); got != ":28380" {
		t.Fatalf("用着的程序应该对局域网开放：%s", got)
	}
	lanHost = "127.0.0.1"

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dir, port := t.TempDir(), ln.Addr().(*net.TCPAddr).Port
	a, err := newApp(dir, port)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	checked := map[string]int{}
	a.perms.check = func(id string) platform.PermState {
		mu.Lock()
		defer mu.Unlock()
		checked[id]++
		if id == platform.PermNetwork {
			return platform.PermDenied
		}
		return platform.PermOK
	}
	go a.serve(ln)

	if v := a.permsView(); v["need"] != true || v["asking"] != false {
		t.Fatalf("还没点“允许”，不应该显示正在询问：%v", v)
	}
	a.checkPerms()
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	if len(checked) != 0 {
		t.Fatalf("用户点“允许”之前不应该碰这些权限：%v", checked)
	}
	mu.Unlock()

	post := func(action string) (v struct {
		Need, Asking bool
		Items        []permItem
	}) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+"/api/perms/"+action, strings.NewReader("{}"))
		req.Header.Set("X-LanFrame", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := post("ask"); !v.Need {
		t.Fatal("还没问完，应该停在引导页上")
	}
	select {
	case <-a.perms.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("问完权限后应该开始找同事")
	}
	http.DefaultClient.CloseIdleConnections()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v := post("check") // 换了监听，照样能用
		want := map[string]platform.PermState{platform.PermFolder: platform.PermOK, platform.PermFirewall: platform.PermOK, platform.PermNetwork: platform.PermDenied}
		good := !v.Need && !v.Asking && len(v.Items) == len(platform.PermKinds)
		for _, it := range v.Items {
			good = good && it.State == want[it.ID]
		}
		if good {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("结果不对：%+v", v)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if c, _, err := loadConfig(dir); err != nil || !c.PermsAsked || c.needPerms() {
		t.Fatalf("应该记下问过了：%+v %v", c, err)
	}
}

// 别的电脑连进来过，就说明防火墙是通的；本机自己的请求不算。
func TestInboundMeansFirewallOpen(t *testing.T) {
	a := newTestApp(t, "A")
	h := a.routes()
	visit := func(from string) bool {
		r := httptest.NewRequest(http.MethodGet, "/peer/info", nil)
		r.RemoteAddr = from
		h.ServeHTTP(httptest.NewRecorder(), r)
		a.perms.mu.Lock()
		defer a.perms.mu.Unlock()
		return a.perms.inbound
	}
	own := append(a.lanAddrs(), "127.0.0.1")
	for _, ip := range own {
		if visit(net.JoinHostPort(ip, "50000")) {
			t.Fatalf("%s 是本机，不算", ip)
		}
	}
	if !visit("203.0.113.7:50000") {
		t.Fatal("别的电脑连进来了，应该记下")
	}
	for _, it := range a.permItems() {
		if it.ID == platform.PermFirewall && it.State != platform.PermOK {
			t.Fatalf("防火墙应该算开着：%+v", it)
		}
	}
}

func TestRetryPermsSave(t *testing.T) {
	if len(platform.PermKinds) == 0 {
		t.Skip("当前平台没有权限引导")
	}
	a, err := newApp(t.TempDir(), 0)
	regressionCheck(t, err)
	a.perms.check = func(string) platform.PermState { return platform.PermOK }
	ask := func() map[string]any {
		t.Helper()
		a.askPerms()
		for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
			if state := a.permsView(); state["asking"] == false {
				return state
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("权限检查没有结束")
		return nil
	}
	dir := a.dataDir
	a.dataDir = filepath.Join(t.TempDir(), "blocked")
	regressionCheck(t, os.WriteFile(a.dataDir, []byte("temporary"), 0o644))
	if state := ask(); state["saveFailed"] != true || state["need"] != true {
		t.Fatalf("应允许重试保存：%v", state)
	}
	select {
	case <-a.perms.asked:
	default:
		t.Fatal("已询问系统，应允许后台任务继续")
	}
	a.dataDir = dir
	if state := ask(); state["saveFailed"] != false || state["need"] != false {
		t.Fatalf("重试后仍卡在权限流程：%v", state)
	}
}
