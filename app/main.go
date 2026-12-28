package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"lanreview/internal/platform"
	"lanreview/internal/store"
	"time"
)

const defaultPort = 28380
const appName = "lan-video-review"

// version 是程序的版本号，打包时由 build.sh 用 -ldflags "-X main.version=..." 写进来。
var version = "dev"

func main() {
	// 端口不能放在 49152 以上：Mac 和 Windows 会从那一段随机挑端口给对外连接用，随时可能被占
	port := flag.Int("port", defaultPort, "HTTP 端口")
	dataDir := flag.String("data", "", "配置目录，默认在系统的用户配置目录下")
	noBrowser := flag.Bool("no-browser", false, "启动后不自动打开浏览器")
	noTray := flag.Bool("no-tray", false, "不显示托盘图标（开发测试用）")
	child := flag.Bool("child", false, "内部使用：不转到后台，直接运行")
	autostart := flag.Bool("autostart", false, "内部使用：开机启动时由系统带上")
	restart := flag.Bool("restart", false, "内部使用：自动更新后重启，等旧版本让出端口")
	flag.Parse()

	base, err := os.UserConfigDir()
	defaultData := *dataDir == ""
	if defaultData {
		if err != nil {
			fatal(startupText("", err), err)
		}
		*dataDir = filepath.Join(base, appName)
	}
	inUse := err == nil && filepath.Clean(*dataDir) == filepath.Join(base, appName) // 用户平时用的，不是开发测试另开的
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		fatal(startupText(*dataDir, err), err)
	}
	logs := openLog(*dataDir)
	if !*child && platform.DetachFromApp() {
		return
	}

	// 先占住端口，再动配置文件夹里的东西：程序可能已经在运行，这只是又双击了一次
	var cfg Config
	store.PeekJSON(filepath.Join(*dataDir, "config.json"), &cfg) // 读不出来的话，下面 newApp 会说
	url := fmt.Sprintf("http://localhost:%d/", *port)
	ln, err := claimPort(launch{addr: listenAddr(cfg, *port), port: *port, restart: *restart, quiet: *noBrowser || *autostart, open: func() { openBrowser(url) }})
	if err != nil {
		fatal(err.Error(), err)
	}
	if ln == nil {
		return
	}
	logs.own()

	app, err := newApp(*dataDir, *port)
	if err != nil {
		fatal(startupText(*dataDir, err), err)
	}
	// 页面先出来，共享文件夹在后台打开、检查，再多的文件也不用等
	go app.serve(ln)
	app.start()
	log.Printf("已启动 %s：%s（开机启动：%v，自动更新后重启：%v）", version, url, *autostart, *restart)
	switch {
	case *autostart && app.config().SilentStart:
		log.Printf("开机后静默运行，不打开浏览器")
	case !*noBrowser:
		openBrowser(url)
	}
	platform.KeepAwake()
	// 开机启动项里记着程序路径，程序被挪过位置的话这里顺便更新。
	// 只在双击打开（用默认配置目录）时更新：用 -data 另开的开发测试实例不能把启动项改成指向自己；
	// 开机启动本身带着 -data，路径一定是对的，也不用更新
	if defaultData && platform.AutostartEnabled() {
		if err := platform.SetAutostart(true, app.autostartArgs()); err != nil {
			log.Printf("更新开机启动项失败：%v", err)
		}
	}
	if inUse {
		time.AfterFunc(copiesAfter, app.cleanCopies)
	}
	if *noTray {
		select {}
	}
	app.runTray(url)
}

// fatal 写日志、弹出错误提示框后退出。程序没有窗口，不弹框的话用户只会觉得"双击没反应"。
func fatal(msg string, err error) {
	log.Printf("%s（%v）", msg, err)
	platform.ShowError("局域网审片无法启动", msg)
	os.Exit(1)
}

// startupText 说明启动不了的原因和怎么办，写在弹框里。
func startupText(dataDir string, err error) string {
	why := "读写设置时出错，请重启电脑再试。"
	switch {
	case diskFull(err):
		why = "磁盘满了，腾出空间后再打开。"
	case errors.Is(err, fs.ErrPermission):
		why = "没有权限读写放设置的文件夹。请在系统里放开它的权限，或者重启电脑再试。"
	}
	if dataDir == "" {
		return "局域网审片无法启动：" + why
	}
	return fmt.Sprintf("局域网审片无法启动：%s\n\n设置放在：%s\n具体原因记在里面的 log.txt 里。", why, dataDir)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("无法自动打开浏览器，请手动访问 %s", url)
	}
}
