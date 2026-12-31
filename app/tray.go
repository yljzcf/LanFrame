package main

import (
	"cmp"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"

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
		mNotes := systray.AddMenuItem("", "看看资产库的通知：有人请你让名字，下载过的资产被删除了")
		mNotes.Hide()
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
			// 新提醒：Mac 菜单栏图标旁边显示两边加起来的数字，Windows 托盘不能显示文字，写在悬停提示里
			n := newsFor(a.unreadTotal(), a.libraryUnread(), a.libraryOn())
			systray.SetTitle(n.count)
			systray.SetTooltip(strings.Join(append([]string{"资产与审片"}, slices.DeleteFunc([]string{n.review, n.library}, func(s string) bool { return s == "" })...), " · "))
			show := func(m *systray.MenuItem, text string) {
				if text == "" {
					m.Hide()
					return
				}
				m.SetTitle(text)
				m.Show()
			}
			show(mInbox, n.review)
			show(mNotes, n.library)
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
				case <-mNotes.ClickedCh:
					openBrowser(url + noteLink(libraryNote))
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

// trayNews 是图标上的数字，和菜单里两边各一行，没有新的是空的。
type trayNews struct{ count, review, library string }

// newsFor：还没有资产库时，不用说是审片的。
func newsFor(review, library int, both bool) (n trayNews) {
	if review+library > 0 {
		n.count = fmt.Sprint(review + library)
	}
	if review > 0 {
		n.review = fmt.Sprintf("%d 条新提醒", review)
		if both {
			n.review = "审片 " + n.review
		}
	}
	if library > 0 {
		n.library = fmt.Sprintf("资产库 %d 条新通知", library)
	}
	return n
}
