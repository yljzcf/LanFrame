package platform

import "golang.org/x/sys/windows/registry"

// SystemProxy 读"设置 → 网络和 Internet → 代理"里手动设的代理，没开就当没有。
func SystemProxy() Proxy {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return Proxy{}
	}
	defer k.Close()
	if on, _, err := k.GetIntegerValue("ProxyEnable"); err != nil || on == 0 {
		return Proxy{}
	}
	server, _, _ := k.GetStringValue("ProxyServer")
	bypass, _, _ := k.GetStringValue("ProxyOverride")
	return parseWinProxy(server, bypass)
}
