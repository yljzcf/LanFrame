package main

import (
	"log"

	"lanreview/internal/platform"
	"lanreview/internal/update"
)

// 程序没有安装步骤，双击就用。该在安装时做的两件事，由它打开时自己做：
// Mac 上装进“应用程序”，第一次运行时打开开机启动和静默运行。

// 测试里换掉
var (
	strayApp       = platform.Stray
	settleApp      = update.Settle
	autostartOn    = platform.AutostartEnabled
	writeAutostart = platform.SetAutostart
)

// installSelf：Mac 上从“下载”、桌面、文稿里直接打开时，先把自己装进“应用程序”，再从那里打开。返回 true 时这个进程该退出了。
// 不装进去的话，系统会把它放在只读的临时位置运行：不能自动更新，重启后开机启动也找不到它。
// 原来那份由装好的那份移到废纸篓，见 cleanCopies。装不了就照常从现在的位置运行。
func installSelf(args []string) bool {
	if !update.Valid(version) || !strayApp() {
		return false
	}
	if err := settleApp(version, args); err != nil {
		log.Printf("没能装进“应用程序”，从现在的位置运行：%v", err)
		return false
	}
	return true
}

// setupStartup 在第一次运行时打开开机启动和静默运行，只做这一次，以后听用户的。
// 已经开着开机启动的，更新启动项里记着的程序路径：程序可能换过位置。
func (a *App) setupStartup() {
	first := !a.config().StartupSet
	if autostartOn() {
		if err := a.setAutostart(true); err != nil {
			log.Printf("更新开机启动项失败：%v", err)
		}
		if first { // 他自己开的，静默运行也由他自己定；记下来，免得以后关了又被打开
			if err := a.editConfig(func(c *Config) { c.StartupSet = true }); err != nil {
				log.Printf("保存设置失败：%v", err)
			}
		}
		return
	}
	if !first || !update.Valid(version) || !platform.AutostartSupported() {
		return
	}
	if err := a.setAutostart(true); err != nil {
		log.Printf("没能打开开机启动，下次再试：%v", err)
		return
	}
	if err := a.editConfig(func(c *Config) { c.SilentStart, c.StartupSet = true, true }); err != nil {
		log.Printf("保存设置失败：%v", err)
		return
	}
	log.Printf("第一次运行，打开了开机启动和静默运行")
	a.notice.add("已经打开“开机启动”和“静默运行”：登录电脑时程序自动在后台运行，不弹出网页。不需要的话，到“设置”里关掉。")
}
