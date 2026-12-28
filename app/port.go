package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime"
	"time"

	"lanreview/internal/update"
)

// 占端口。程序只能开一个，端口被占着时，要分清是自己已经在运行（又双击了一次、下载了新版直接打开），
// 还是真的被别的程序占了，给用户的话完全不同。

// launch 是这次启动的情况。
type launch struct {
	addr    string
	port    int
	restart bool   // 自动更新后重启
	quiet   bool   // 开机启动、开发测试时，不替用户打开界面
	open    func() // 打开界面
}

// 测试里换掉
var (
	portRetry   = 500 * time.Millisecond
	waitRestart = 20 * time.Second // 自动更新后，等旧版本让出端口
	waitSilent  = 2 * time.Minute  // 连得上、但还没有回应的
	waitOther   = 4 * time.Second  // 别的程序占着的，可能只是临时占一下
)

// claimPort 占住端口。返回的都是 nil 表示这里不用启动了：已经有一个在运行。错误是给用户看的话。
func claimPort(l launch) (net.Listener, error) {
	for begin := time.Now(); ; time.Sleep(portRetry) {
		ln, err := net.Listen("tcp", l.addr)
		if err == nil {
			return ln, nil
		}
		spent := time.Since(begin)
		// 旧版本会看着新版本三秒，确认打得开才退出（见 applyUpdate）。这里提前退出的话，它会以为新版本打不开，又换回去。
		// 等不到就算了，旧版本还在运行，不弹框
		if l.restart {
			if spent >= waitRestart {
				log.Printf("等了 %v 旧版本还没让出端口，新版本不启动：%v", waitRestart, err)
				return nil, nil
			}
			continue
		}
		switch who, ver := whoHas(l.port); {
		case who == portOurs && update.Newer(version, ver):
			log.Printf("旧版本 %s 正在运行，这次打开的是 %s", ver, version)
			if l.quiet {
				return nil, nil
			}
			return nil, fmt.Errorf("局域网审片 %s 正在运行。要换成 %s，请先点%s的图标，选“退出”，再打开一次。", ver, version, trayPlace())
		case who == portOurs:
			if l.quiet {
				log.Printf("程序已经在运行")
				return nil, nil
			}
			log.Printf("程序已经在运行，直接打开它的界面")
			l.open()
			return nil, nil
		case who == portSilent && spent >= waitSilent:
			return nil, fmt.Errorf("局域网审片可能已经在运行，但一直没有回应（端口 %d）。请重启电脑再试。", l.port)
		case who == portOther && spent >= waitOther:
			log.Printf("端口 %d 被占着：%v", l.port, err)
			return nil, fmt.Errorf("端口 %d 被其他程序占用，局域网审片无法启动。\n请关闭占用这个端口的程序后再试，或者重启电脑。", l.port)
		}
	}
}

// 端口上是谁
const (
	portOther  = iota // 别的程序，或者没有人在听（只是被别的连接临时占着）
	portOurs          // 局域网审片
	portSilent        // 连得上，但没有回应：多半是局域网审片正忙着，0.7.6 以前刚打开时要先查完所有文件
)

// trayPlace 是程序的图标在哪里，写在提示里。
func trayPlace() string {
	if runtime.GOOS == "darwin" {
		return "屏幕顶部菜单栏里"
	}
	return "屏幕右下角"
}

// whoHas 看看端口上是谁，是局域网审片的话是哪个版本。
func whoHas(port int) (who int, ver string) {
	resp, err := peerClient(directTransport(), time.Second).Get(fmt.Sprintf("http://127.0.0.1:%d/peer/info", port))
	if err != nil {
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return portSilent, ""
		}
		return portOther, ""
	}
	var info peerInfo
	data, err := readBody(resp, "/peer/info", smallReply)
	if err != nil || json.Unmarshal(data, &info) != nil || info.App != appName {
		return portOther, ""
	}
	return portOurs, info.Version
}
