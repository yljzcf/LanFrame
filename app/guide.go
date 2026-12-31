package main

import (
	"context"
	"html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"lanreview/internal/update"
	"lanreview/web"
)

// downloadDir 是放安装包的文件夹：程序所在的文件夹；Mac 上是 .app 所在的文件夹。
func downloadDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	if strings.HasSuffix(dir, ".app/Contents/MacOS") {
		dir = filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	}
	return dir
}

type downloadFile struct{ Name, Path string }

// downloadFiles 列出安装包给同事下载：自动更新缓存里的（最新，验过签名）优先，再加上放在程序旁边的。
// Mac 版要用 zip，浏览器下载的 .app 或裸程序会丢掉可执行权限。
func (a *App) downloadFiles() []downloadFile {
	var out []downloadFile
	cached := a.upd.cache.Files()
	if a.early() {
		cached = nil // 还没对大家发布的
	}
	for name, path := range cached {
		out = append(out, downloadFile{name, path})
	}
	if dir := downloadDir(); dir != "" {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			n := e.Name()
			if _, dup := cached[n]; !dup && e.Type().IsRegular() && strings.HasPrefix(n, appName) && (strings.HasSuffix(n, ".exe") || strings.HasSuffix(n, ".zip")) {
				out = append(out, downloadFile{n, filepath.Join(dir, n)})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (a *App) download(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	for _, f := range a.downloadFiles() {
		if f.Name == name {
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
			http.ServeFile(w, r, f.Path)
			return
		}
	}
	http.NotFound(w, r)
}

type guidePackage struct{ Name, Version string }

// 同一系统只推荐一个安装包。优先采用更新清单中的文件，手动放置的包按数字版本选择。
func selectPackage(files []downloadFile, suffix string) guidePackage {
	var best guidePackage
	for _, file := range files {
		base, ok := strings.CutPrefix(file.Name, appName+"-")
		if !ok {
			continue
		}
		v, ok := strings.CutSuffix(base, "-"+suffix)
		if ok && update.Valid(v) && (best.Version == "" || update.Newer(v, best.Version)) {
			best = guidePackage{file.Name, v}
		}
	}
	return best
}

func (a *App) guidePackage(files []downloadFile, goos, suffix string) guidePackage {
	if path, f, ok := a.upd.cache.Path(goos); ok && !a.early() {
		return guidePackage{f.Name, filepath.Base(filepath.Dir(path))}
	}
	return selectPackage(files, suffix)
}

// 只报告发起请求的电脑是否已被发件端发现，不接收或返回项目、地址和验证码。
func (a *App) guideStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]int{"port": a.visitorAppPort(r)})
}

var guideTmpl = template.Must(template.ParseFS(web.FS, "guide.html"))

// servePage 给出程序自带的一个网页。
func servePage(w http.ResponseWriter, name string) {
	data, _ := web.FS.ReadFile(name)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache") // 程序更新后马上换成新的
	w.Write(data)
}

func reviewPage(w http.ResponseWriter, r *http.Request) { servePage(w, "index.html") }

func (a *App) index(w http.ResponseWriter, r *http.Request) {
	if isLocal(r) {
		if a.libraryOn() {
			servePage(w, "home.html")
		} else {
			reviewPage(w, r) // 资产库还没开放，首页就是审片
		}
		return
	}
	// 同事用浏览器打开这台电脑的地址时（包括点分享链接），看到的是下载和加入引导。
	// 分享链接由网页转到对方自己电脑上的程序打开，AppPort 是那个程序的端口，不知道对方开着程序时是 0。
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	files := a.downloadFiles()
	guideTmpl.Execute(w, map[string]any{
		"Name":    a.config().Nickname,
		"Mac":     a.guidePackage(files, "darwin", "mac.zip"),
		"Windows": a.guidePackage(files, "windows", "windows.exe"),
		"AppPort": a.visitorAppPort(r),
		"Port":    defaultPort,
	})
}

// visitorAppPort：用浏览器打开这台电脑地址的人，他的电脑上开着审片程序的话，返回程序的端口，否则返回 0。
// 自己用局域网地址打开自己时，来源地址也是本机的局域网地址。
func (a *App) visitorAppPort(r *http.Request) int {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return 0
	}
	if slices.Contains(a.lanAddrs(), host) {
		return a.port
	}
	if port := a.peers.appPortAt(host); port != 0 {
		return port
	}
	// 还没发现他。组播可能到不了，但他正开着这个页面，说明两边连得通：直接到他的地址上问一句程序开了没有，
	// 这样新同事装好打开以后，页面能自动跳过去
	addr := invitedAddr(net.JoinHostPort(host, strconv.Itoa(a.port)))
	if !a.live.Load() || addr == "" {
		return 0
	}
	ctx, cancel := context.WithTimeout(r.Context(), scanTimeout)
	defer cancel()
	if _, err := a.reach(ctx, addr); err != nil {
		return 0
	}
	return a.port
}
