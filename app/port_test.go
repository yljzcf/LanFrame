package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 端口被占着时，分清是谁：自己已经在运行就打开它的界面，旧版本在运行就接替它，别的程序占着才说被占用。
func TestClaimPort(t *testing.T) {
	setVar(t, &portRetry, 20*time.Millisecond)
	setVar(t, &waitOther, 100*time.Millisecond)
	setVar(t, &waitSilent, 1500*time.Millisecond)
	setVar(t, &waitRestart, 150*time.Millisecond)
	setVar(t, &version, "0.8.0")
	asked := 0
	setVar(t, &quitRunning, func(int, string) error { asked++; return nil })
	info := func(ver string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"app":%q,"version":%q}`, appName, ver) }
	}
	silent := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	for _, c := range []struct {
		name           string
		h              http.HandlerFunc
		restart, quiet bool
		opened         int32
		asks           int    // 请旧版本退出几次
		says           string // 弹框里的话，空的是不弹框
	}{
		{name: "同一个版本", h: info("0.8.0"), opened: 1},
		{name: "正在运行的更新", h: info("0.9.0"), opened: 1},
		{name: "开发版", h: info("dev"), opened: 1},
		{name: "旧版本一直不退出", h: info("0.7.6"), asks: 1, says: "旧版本 0.7.6 还在运行，没能自动退出。请点"},
		{name: "开机启动时已经在运行", h: info("0.8.0"), quiet: true},
		{name: "开机启动时旧版本在运行", h: info("0.7.6"), quiet: true},
		{name: "别的程序", h: func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>") }, says: "被其他程序占用"},
		{name: "别的程序，不认这个地址", h: http.NotFound, says: "被其他程序占用"},
		{name: "一直没有回应", h: silent, says: "一直没有回应"},
		{name: "更新后旧版本一直不退出", h: info("0.7.9"), restart: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(c.h)
			defer srv.Close()
			var opened atomic.Int32
			asked = 0
			port := srv.Listener.Addr().(*net.TCPAddr).Port
			ln, err := claimPort(launch{addr: srv.Listener.Addr().String(), port: port, restart: c.restart, quiet: c.quiet, open: func() { opened.Add(1) }})
			if ln != nil || opened.Load() != c.opened || (err != nil) != (c.says != "") || err != nil && !strings.Contains(err.Error(), c.says) {
				t.Errorf("打开界面 %d 次，提示：%v", opened.Load(), err)
			}
			if asked != c.asks {
				t.Errorf("请旧版本退出了 %d 次，应该是 %d 次", asked, c.asks)
			}
		})
	}
}

// 连得上、暂时没有回应的（正在启动），等它好了就打开它的界面，不说端口被占用。更新后重启的，等旧版本让出来就接着启动。
func TestClaimPortWaits(t *testing.T) {
	setVar(t, &portRetry, 20*time.Millisecond)
	setVar(t, &waitOther, 100*time.Millisecond)
	ready := time.Now().Add(1300 * time.Millisecond)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(time.Until(ready)):
			fmt.Fprintf(w, `{"app":%q,"version":"0.7.6"}`, appName)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	opened := false
	ln, err := claimPort(launch{addr: srv.Listener.Addr().String(), port: srv.Listener.Addr().(*net.TCPAddr).Port, open: func() { opened = true }})
	if ln != nil || err != nil || !opened {
		t.Errorf("应该等它好了打开界面：%v %v", opened, err)
	}

	old, err := net.Listen("tcp", "127.0.0.1:0")
	regressionCheck(t, err)
	time.AfterFunc(200*time.Millisecond, func() { old.Close() })
	ln, err = claimPort(launch{addr: old.Addr().String(), port: old.Addr().(*net.TCPAddr).Port, restart: true, open: func() { t.Error("不应该打开界面") }})
	if err != nil || ln == nil {
		t.Fatalf("旧版本退出以后应该占得住：%v", err)
	}
	ln.Close()
}

// 双击打开新版时旧版本在运行：请它退出，等它让出端口就接着启动，不弹框。退出得慢、中间没有回应，也不能说成端口被占用。
func TestClaimPortReplacesOld(t *testing.T) {
	setVar(t, &portRetry, 20*time.Millisecond)
	setVar(t, &waitOther, 60*time.Millisecond)
	setVar(t, &waitSilent, 60*time.Millisecond)
	setVar(t, &version, "0.8.2")
	var leaving atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if leaving.Load() {
			http.Error(w, "正在退出", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"app":%q,"version":"0.8.0"}`, appName)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	l := launch{addr: srv.Listener.Addr().String(), port: port, open: func() { t.Error("不应该打开旧版本的界面") }}

	setVar(t, &quitRunning, func(int, string) error { return errors.New("没有权限") })
	if ln, err := claimPort(l); ln != nil || err == nil || !strings.Contains(err.Error(), "选“退出”") {
		t.Errorf("请不动它时，要告诉用户怎么做：%v", err)
	}
	asked := 0
	quitRunning = func(p int, name string) error {
		asked++
		if p != port || name != appName {
			t.Errorf("要退出的是 %d 上的 %s", p, name)
		}
		leaving.Store(true)
		time.AfterFunc(300*time.Millisecond, srv.Close)
		return nil
	}
	ln, err := claimPort(l)
	if err != nil || ln == nil || asked != 1 {
		t.Fatalf("旧版本退出以后应该接着启动：%v，请了 %d 次", err, asked)
	}
	ln.Close()
}
