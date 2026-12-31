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

// devTrash：开发时用 -ldflags "-X main.devTrash=…" 指定一个文件夹，清理的东西挪到那里，不进系统的废纸篓。
var devTrash string

func main() {
	if devTrash != "" {
		trashPath = func(p string) error {
			return os.Rename(p, filepath.Join(devTrash, store.RandomHex(4)+" "+filepath.Base(p)))
		}
	}
	// 端口不能放在 49152 以上：Mac 和 Windows 会从那一段随机挑端口给对外连接用，随时可能被占
	port := flag.Int("port", defaultPort, "HTTP 端口")
	dataDir := flag.String("data", "", "配置目录，默认在系统的用户配置目录下")
	noBrowser := flag.Bool("no-browser", false, "启动后不自动打开浏览器")
	noTray := flag.Bool("no-tray", false, "不显示托盘图标（开发测试用）")
	libraryDir := flag.String("library", "", "「资产库」文件夹放在哪，只在还没有时有用")
	site := flag.String("site", "", "只读网页的端口，几个用逗号分开。平时用的程序是 80,8787")
	importDir := flag.String("import", "", "只用一次：把以前单独运行的资产库搬过来，搬完退出，见 library_import.go")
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
	if *importDir != "" {
		runImport(*dataDir, *port, *importDir, *libraryDir)
		return
	}
	logs := openLog(*dataDir)
	if !*child && installSelf(os.Args[1:]) {
		return
	}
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
	app.homeAt = *libraryDir
	if inUse { // 开发、测试时另开的不能碰用户的
		app.oldLib = oldLibrary()
	}
	if ports, err := parsePorts(*site); *site != "" && err == nil {
		go app.siteLoop(ports, false) // 开发测试另开的，不广播名字
	} else if inUse {
		go app.siteLoop(sitePorts, true)
	}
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
	if inUse { // 用 -data 另开的开发测试实例，不能把开机启动项改成指向自己，也不清理
		app.setupStartup()
		go func() {
			<-app.perms.asked // 清理“下载”里的，系统会询问；第一次打开时先让引导页说清楚
			time.Sleep(copiesAfter)
			app.cleanCopies()
		}()
	}
	if *noTray {
		select {}
	}
	app.runTray(url)
}

// fatal 写日志、弹出错误提示框后退出。程序没有窗口，不弹框的话用户只会觉得"双击没反应"。
func fatal(msg string, err error) {
	log.Printf("%s（%v）", msg, err)
	platform.ShowError("“资产与审片”无法启动", msg)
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
		return "“资产与审片”无法启动：" + why
	}
	return fmt.Sprintf("“资产与审片”无法启动：%s\n\n设置放在：%s\n具体原因记在里面的 log.txt 里。", why, dataDir)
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
