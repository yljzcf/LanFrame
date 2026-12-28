package platform

import (
	"errors"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/windows/registry"
)

// PermKinds 是这个系统上要用户允许的权限。Windows 只有防火墙会问。
var PermKinds = []string{PermFirewall}

// LocalNetwork：Windows 不限制程序往外连。
func LocalNetwork(host string, wait time.Duration) PermState { return PermOK }

const firewallKey = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\`

// Firewall 看 Windows 防火墙让不让同事连进来。规则在注册表里，普通用户能读。
func Firewall() PermState {
	off := true
	for _, profile := range []string{"StandardProfile", "PublicProfile"} { // 专用网络、公用网络
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, firewallKey+profile, registry.QUERY_VALUE)
		if err != nil {
			return PermUnknown
		}
		on, _, err := k.GetIntegerValue("EnableFirewall")
		k.Close()
		off = off && err == nil && on == 0
	}
	if off {
		return PermOK
	}
	exe, err := os.Executable()
	if err != nil {
		return PermUnknown
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, firewallKey+"FirewallRules", registry.QUERY_VALUE)
	if err != nil {
		return PermUnknown
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return PermUnknown
	}
	var rules []string
	for _, n := range names {
		if s, _, err := k.GetStringValue(n); err == nil {
			if x, err := registry.ExpandString(s); err == nil {
				s = x
			}
			rules = append(rules, s)
		}
	}
	return winFirewallRules(rules, exe)
}

// OpenPermSettings 打开"允许应用通过 Windows 防火墙"，或者系统的通知设置。
func OpenPermSettings(kind string) error {
	switch kind {
	case PermNotify:
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", "ms-settings:notifications").Start()
	case PermFirewall:
	default:
		return errors.New("没有这一项设置")
	}
	return exec.Command("control.exe", "/name", "Microsoft.WindowsFirewall", "/page", "pageConfigureApps").Start()
}
