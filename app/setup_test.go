package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"lanreview/internal/platform"
)

// 第一次运行时打开开机启动和静默运行，只有这一次：用户关掉以后，不能又被打开。
func TestSetupStartup(t *testing.T) {
	if !platform.AutostartSupported() {
		t.Skip("这个系统没有开机启动")
	}
	setVar(t, &version, "0.8.4")
	on, broken := false, false
	setVar(t, &autostartOn, func() bool { return on })
	setVar(t, &writeAutostart, func(want bool, args []string) error {
		if broken {
			return errors.New("写不了")
		}
		if want && !slices.Contains(args, "-autostart") {
			t.Errorf("参数不对：%v", args)
		}
		on = want
		return nil
	})

	// 没写成的不算，下次再试
	a := newTestApp(t, "A")
	broken = true
	a.setupStartup()
	if on || a.config().SilentStart || a.config().StartupSet || a.notice.text() != "" {
		t.Fatalf("没打开成，不能说打开了：%+v %s", a.config(), a.notice.text())
	}
	broken = false
	a = restart(t, a)
	a.setupStartup()
	if !on || !a.config().SilentStart || !strings.Contains(a.notice.text(), "静默运行") {
		t.Fatalf("应该都打开，并告诉用户：%v %+v %s", on, a.config(), a.notice.text())
	}

	// 用户关掉了，重启以后还是关着
	a.setAutostart(false)
	a.setSilentStart(false)
	a = restart(t, a)
	a.setupStartup()
	if on || a.config().SilentStart || a.notice.text() != "" {
		t.Fatalf("用户关掉的，不能又打开：%v %+v", on, a.config())
	}

	// 自己开过开机启动、没开静默运行的，不替他改；以后关掉也不再打开
	b := newTestApp(t, "B")
	on = true
	b.setupStartup()
	if !on || b.config().SilentStart || b.notice.text() != "" {
		t.Fatalf("不该改他的设置：%+v", b.config())
	}
	b.setAutostart(false)
	b = restart(t, b)
	b.setupStartup()
	if on {
		t.Fatal("用户关掉的，不能又打开")
	}

	// 开发版不写开机启动项
	version = "dev"
	c := newTestApp(t, "C")
	c.setupStartup()
	if on || c.config().StartupSet {
		t.Fatal("开发版不该打开开机启动")
	}
}

// 不在“应用程序”里的先装进去；装不了就照常运行。开发版、已经装好的不动。
func TestInstallSelf(t *testing.T) {
	for _, c := range []struct {
		name, version string
		stray         bool
		err           error
		tried, quit   bool
	}{
		{"在下载里", "0.8.4", true, nil, true, true},
		{"装不了", "0.8.4", true, errors.New("没有权限"), true, false},
		{"已经装好", "0.8.4", false, nil, false, false},
		{"开发版", "dev", true, nil, false, false},
	} {
		tried := false
		setVar(t, &version, c.version)
		setVar(t, &strayApp, func() bool { return c.stray })
		setVar(t, &settleApp, func(string, []string) error { tried = true; return c.err })
		if quit := installSelf(nil); quit != c.quit || tried != c.tried {
			t.Errorf("%s：退出 %v，装过 %v", c.name, quit, tried)
		}
	}
}
