package platform

import (
	"path/filepath"
	"strings"
)

// 程序要用的系统权限。询问框都由系统弹，程序不能合并，也不能替人点，只能触发、看结果、打开对应的设置。
const (
	PermFolder   = "folder"   // Mac：访问桌面这类受保护的文件夹
	PermNetwork  = "network"  // Mac：本地网络。没有的话连不上任何同事，但同事还能连进来
	PermFirewall = "firewall" // 防火墙允许同事连进来
	PermNotify   = "notify"   // 弹系统通知。不允许也能用，所以不在 PermKinds 里，见 notify.go
)

// PermState 是一项权限现在的情况。
type PermState string

const (
	PermOK      PermState = "ok"
	PermDenied  PermState = "denied"
	PermUnknown PermState = "unknown" // 系统没给结论，比如还没回答询问
)

// macFirewallApp 从 socketfilterfw --listapps 的输出里找 app 的设置，格式是一行"序号 : 路径"，下一行"(Allow …)"或"(Block …)"。
// 不用 --getappblocked：路径不在列表里、甚至不存在时，它也说"permitted"。
func macFirewallApp(out, app string) PermState {
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		_, path, ok := strings.Cut(l, " : ")
		if !ok || strings.TrimSpace(path) != app || i+1 == len(lines) {
			continue
		}
		switch next := lines[i+1]; {
		case strings.Contains(next, "Allow"):
			return PermOK
		case strings.Contains(next, "Block"):
			return PermDenied
		}
	}
	return PermUnknown
}

// winFirewallRules 从 Windows 防火墙的规则里找 exe 的入站设置，每条规则是
// "v2.30|Action=Allow|Active=TRUE|Dir=In|…|App=C:\…\x.exe|Name=…|"。
// 询问时点了取消，系统会建一条阻止规则；只勾了一种网络时，可能同时有允许和阻止，算允许。
func winFirewallRules(rules []string, exe string) PermState {
	state := PermUnknown
	for _, r := range rules {
		f := map[string]string{}
		for _, kv := range strings.Split(r, "|") {
			if k, v, ok := strings.Cut(kv, "="); ok {
				f[k] = v
			}
		}
		if f["Dir"] != "In" || f["Active"] != "TRUE" || !strings.EqualFold(filepath.Clean(f["App"]), filepath.Clean(exe)) {
			continue
		}
		switch f["Action"] {
		case "Allow":
			return PermOK
		case "Block":
			state = PermDenied
		}
	}
	return state
}
