package main

import (
	"cmp"
	"fmt"
	"log"
	"runtime"

	"fyne.io/systray"
	"lanreview/internal/platform"
)

// runTray 显示托盘图标（Mac 在菜单栏，Windows 在右下角通知区域），会一直阻塞到退出。
// 必须在主线程调用。
func (a *App) runTray(url string) {
	systray.Run(func() {
		systray.SetTooltip("资产与审片")
		mStatus := systray.AddMenuItem("", "")
		mStatus.Disable()
		mOpen := systray.AddMenuItem("打开界面", "在浏览器里打开审片界面")
		mInbox := systray.AddMenuItem("", "看看谁批注了你分享的文件、@ 了你、回复了你")
		mInbox.Hide()
		mUpdate := systray.AddMenuItem("", "换上已经下载好的新版本，程序会重启几秒钟")
		mUpdate.Hide()
		systray.AddSeparator()
		mAuto := systray.AddMenuItemCheckbox("开机启动", "登录电脑时自动打开程序", false)
		mSilent := systray.AddMenuItemCheckbox("静默运行", "开机启动时不弹出浏览器", false)
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("退出", "退出后同事就看不了你的视频了")

		check := func(m *systray.MenuItem, on bool) {
			if on {
				m.Check()
			} else {
				m.Uncheck()
			}
		}
		refresh := func() {
			c := a.config()
			mStatus.SetTitle("资产与审片 · " + cmp.Or(c.Nickname, "还没填用户名"))
			auto := platform.AutostartEnabled()
			check(mAuto, auto)
			check(mSilent, c.SilentStart)
			if auto {
				mSilent.Enable()
			} else {
				mSilent.Disable()
			}
			if !platform.AutostartSupported() {
				mAuto.Disable()
			}
			// 新提醒：Mac 菜单栏图标旁边显示数字，Windows 托盘不能显示文字，写在悬停提示里
			if n := a.unreadTotal(); n > 0 {
				mInbox.SetTitle(fmt.Sprintf("%d 条新提醒", n))
				mInbox.Show()
				systray.SetTitle(fmt.Sprint(n))
				systray.SetTooltip(fmt.Sprintf("资产与审片 · %d 条新提醒", n))
			} else {
				mInbox.Hide()
				systray.SetTitle("")
				systray.SetTooltip("资产与审片")
			}
			if u := a.updateState(); u.Ready && u.Blocked == "" {
				mUpdate.SetTitle("更新到 " + u.Latest)
				mUpdate.Show()
			} else {
				mUpdate.Hide()
			}
		}
		if runtime.GOOS == "darwin" {
			systray.SetTemplateIcon(platform.TrayTemplateIcon(), platform.TrayTemplateIcon())
		} else {
			systray.SetIcon(platform.TrayWindowsIcon())
		}
		refresh()
		a.setOnChange(refresh)
		go a.startPush(url)

		go func() {
			for {
				var err error
				select {
				case <-mOpen.ClickedCh:
					openBrowser(url)
				case <-mInbox.ClickedCh:
					openBrowser(url + "#inbox")
				case <-mUpdate.ClickedCh:
					go a.applyUpdateFromTray()
				case <-mAuto.ClickedCh:
					err = a.setAutostart(!platform.AutostartEnabled())
				case <-mSilent.ClickedCh:
					err = a.setSilentStart(!a.config().SilentStart)
				case <-mQuit.ClickedCh:
					systray.Quit()
					return
				}
				if err != nil {
					log.Printf("托盘操作失败：%v", err)
				}
			}
		}()
	}, a.beforeExit) // 从菜单退出、关机注销时也会走到
}
