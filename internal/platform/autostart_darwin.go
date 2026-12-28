package platform

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Mac 的开机启动：在 ~/Library/LaunchAgents 里放一个启动项，登录时由系统启动程序。

// launchAgentLabel 和 .app 的 CFBundleIdentifier 一样。启动项里写明属于这个 .app，开机启动的和双击打开的
// 在系统看来是同一个程序，"本地网络"等权限只用允许一次。开发测试时用 -ldflags "-X" 换掉，不和正在用的程序混在一起。
var launchAgentLabel = "local.lan-video-review"

func autostartPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist")
}

func AutostartSupported() bool { return true }

func AutostartEnabled() bool {
	_, err := os.Stat(autostartPath())
	return err == nil
}

func SetAutostart(on bool, args []string) error {
	path := autostartPath()
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if macMoved(exe) {
		return errors.New("程序还没放进“应用程序”，开机时找不到它。请退出程序，把“局域网审片”拖进“应用程序”，再从那里打开")
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchAgentLabel + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, s := range append([]string{exe}, args...) {
		b.WriteString("\t\t<string>")
		xml.EscapeText(&b, []byte(s))
		b.WriteString("</string>\n")
	}
	b.WriteString(`	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>AssociatedBundleIdentifiers</key>
	<string>` + launchAgentLabel + `</string>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b.Bytes()) {
		return nil // 没有变就不写，免得系统又提示一次“已添加后台项目”
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}
