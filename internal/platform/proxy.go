package platform

import (
	"net"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

// Proxy 是系统设置里的代理，从 GitHub 检查和下载新版本时用。双击打开、开机启动的程序拿不到命令行里设的代理，
// 只能看系统设置。自动配置脚本（PAC）不支持，当成没有代理。
type Proxy struct {
	HTTP, HTTPS, SOCKS string   // 主机:端口，没开的是空的
	Bypass             []string // 不走代理的主机，写法见 bypassed
}

// For 返回访问 u 要走的代理，不用代理时返回 nil。
func (p Proxy) For(u *url.URL) *url.URL {
	server, scheme := p.HTTPS, "http" // 给 https 网站用的代理，连它本身用的也是 http
	if u.Scheme == "http" {
		server = p.HTTP
	}
	if server == "" {
		server, scheme = p.SOCKS, "socks5"
	}
	if server == "" || slices.ContainsFunc(p.Bypass, func(rule string) bool { return bypassed(rule, u.Hostname()) }) {
		return nil
	}
	return &url.URL{Scheme: scheme, Host: server}
}

// bypassed 判断例外列表里的一条管不管 host。两个系统的写法差不多：example.com、*.local、192.168.*、
// 169.254/16 这样的网段；<local> 是名字里没有点的主机。
func bypassed(rule, host string) bool {
	rule, host = strings.ToLower(rule), strings.ToLower(host)
	if rule == "<local>" {
		return !strings.ContainsAny(host, ".:")
	}
	if _, rest, ok := strings.Cut(rule, "://"); ok {
		rule = rest
	}
	if h, _, err := net.SplitHostPort(rule); err == nil {
		rule = h
	}
	if ip, bits, ok := strings.Cut(rule, "/"); ok {
		for !strings.Contains(ip, ":") && strings.Count(ip, ".") < 3 {
			ip += ".0" // Mac 允许省掉后面的 0
		}
		block, err := netip.ParsePrefix(ip + "/" + bits)
		addr, aerr := netip.ParseAddr(host)
		return err == nil && aerr == nil && block.Contains(addr)
	}
	if strings.HasPrefix(rule, ".") {
		return strings.HasSuffix(host, rule)
	}
	ok, _ := path.Match(rule, host)
	return ok
}

// parseScutil 解析 Mac 上 scutil --proxy 的输出：一行一个"名字 : 值"，例外列表是里面的一个数组。
func parseScutil(out string) Proxy {
	var p Proxy
	v := map[string]string{}
	depth, exceptions := 0, false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		key, val, ok := strings.Cut(line, " : ")
		switch {
		case strings.HasSuffix(line, "{"):
			depth++
			exceptions = depth == 2 && key == "ExceptionsList"
		case line == "}":
			depth--
			exceptions = false
		case ok && exceptions:
			p.Bypass = append(p.Bypass, val)
		case ok && depth == 1: // 更里面的是某一张网卡单独的设置
			v[key] = val
		}
	}
	server := func(kind string) string {
		if v[kind+"Enable"] != "1" || v[kind+"Proxy"] == "" {
			return ""
		}
		return net.JoinHostPort(v[kind+"Proxy"], v[kind+"Port"])
	}
	p.HTTP, p.HTTPS, p.SOCKS = server("HTTP"), server("HTTPS"), server("SOCKS")
	if v["ExcludeSimpleHostnames"] == "1" {
		p.Bypass = append(p.Bypass, "<local>")
	}
	return p
}

// parseWinProxy 解析 Windows 的代理设置。server 是"主机:端口"（都走它），或者分开写的"http=…;https=…;socks=…"，
// 前面还可能带着 http://、socks5://；bypass 用分号隔开。
func parseWinProxy(server, bypass string) Proxy {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ';' || unicode.IsSpace(r) })
	}
	p := Proxy{Bypass: split(bypass)}
	for _, s := range split(server) {
		kind, addr, ok := strings.Cut(s, "=")
		if !ok {
			kind, addr = "", s
		}
		if scheme, rest, ok := strings.Cut(addr, "://"); ok {
			addr = strings.TrimRight(rest, "/")
			if strings.HasPrefix(strings.ToLower(scheme), "socks") {
				kind = "socks"
			}
		}
		switch strings.ToLower(kind) {
		case "":
			p.HTTP, p.HTTPS = addr, addr
		case "http":
			p.HTTP = addr
		case "https":
			p.HTTPS = addr
		case "socks":
			p.SOCKS = addr
		}
	}
	return p
}
