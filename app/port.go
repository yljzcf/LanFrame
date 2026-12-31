package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime"
	"time"

	"lanreview/internal/platform"
	"lanreview/internal/update"
)

// 占端口。程序只能开一个，端口被占着时，要分清是谁：
//   - 自己已经在运行，又双击了一次：打开它的界面；
//   - 旧版本在运行，下载了新版直接打开：请旧版本退出，接替它；
//   - 真的被别的程序占了：告诉用户。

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
	quitRunning = platform.QuitListener
)

// claimPort 占住端口。返回的都是 nil 表示这里不用启动了：已经有一个在运行。错误是给用户看的话。
func claimPort(l launch) (net.Listener, error) {
	var old string      // 正在接替的旧版本
	var asked time.Time // 什么时候请它退出的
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
		who, ver := whoHas(l.port)
		older := who == portOurs && update.Newer(version, ver)
		switch {
		case older && l.quiet:
			log.Printf("旧版本 %s 正在运行，这次启动的是 %s", ver, version)
			return nil, nil
		case older && old == "": // 用户双击打开了新版，就是要换成它，和点“更新”一样
			log.Printf("旧版本 %s 正在运行，请它退出，换成 %s", ver, version)
			old, asked = ver, time.Now()
			if err := quitRunning(l.port, appName); err != nil {
				log.Printf("没能请旧版本退出：%v", err)
				return nil, errOldRunning(ver)
			}
		case old != "" && (older || who != portOurs): // 正在退出，这期间可能没有回应
			if time.Since(asked) >= waitRestart {
				log.Printf("等了 %v 旧版本还没退出：%v", waitRestart, err)
				return nil, errOldRunning(old)
			}
		case who == portOurs:
			if l.quiet {
				log.Printf("程序已经在运行")
				return nil, nil
			}
			log.Printf("程序已经在运行，直接打开它的界面")
			l.open()
			return nil, nil
		case who == portSilent && spent >= waitSilent:
			return nil, fmt.Errorf("“资产与审片”可能已经在运行，但一直没有回应（端口 %d）。请重启电脑再试。", l.port)
		case who == portOther && spent >= waitOther:
			log.Printf("端口 %d 被占着：%v", l.port, err)
			return nil, fmt.Errorf("端口 %d 被其他程序占用，“资产与审片”无法启动。\n请关闭占用这个端口的程序后再试，或者重启电脑。", l.port)
		}
	}
}

// errOldRunning：旧版本没能自动退出，要用户自己动手。
func errOldRunning(old string) error {
	return fmt.Errorf("旧版本 %s 还在运行，没能自动退出。请点%s的图标，选“退出”，再打开一次，就会换成 %s。", old, trayPlace(), version)
}

// 端口上是谁
const (
	portOther  = iota // 别的程序，或者没有人在听（只是被别的连接临时占着）
	portOurs          // 资产与审片
	portSilent        // 连得上，但没有回应：多半是资产与审片正忙着，0.7.6 以前刚打开时要先查完所有文件
)

// trayPlace 是程序的图标在哪里，写在提示里。
func trayPlace() string {
	if runtime.GOOS == "darwin" {
		return "屏幕顶部菜单栏里"
	}
	return "屏幕右下角"
}

// whoHas 看看端口上是谁，是资产与审片的话是哪个版本。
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
