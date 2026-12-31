package main

import (
	"archive/zip"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/platform"
	"lanreview/web"
)

// 给只用浏览器的人看的网页，地址是 http://moreandmo.local ，由管理员的电脑提供：它存着全部原图。
//
//   - 没装程序的人（包括手机）只能看和下载，这里没有任何能改东西的接口；
//   - 装了的人打开它，转到自己电脑上的程序，什么都能做。
//
// 用的还是首页那一套网页，资料里写着 readonly，网页就不显示能改的地方。

const (
	siteName  = "moreandmo"
	siteLabel = "MOREnMO 资产库"
	siteCheck = 10 * time.Second
)

var sitePorts = []int{80, 8787} // 前一个地址里不用写端口，后一个是以前发出去的链接用的

// siteLoop 占住端口、广播名字。端口被占着、换了网络时隔一会儿再试。
func (a *App) siteLoop(ports []int, announce bool) {
	open := map[int]bool{}
	said := map[int]string{}
	var stop func()
	var gone <-chan struct{}
	ip := ""
	for wait := time.Duration(0); ; {
		time.Sleep(wait)
		if lib, _ := a.lib.now(); lib == nil || !a.isLibraryAdmin() || !a.opened() {
			wait = time.Second // 刚启动，资产库马上就会打开；还没对大家开放时也不开
			continue
		}
		wait = siteCheck
		for _, port := range ports {
			if open[port] {
				continue
			}
			ln, err := net.Listen("tcp", net.JoinHostPort(lanHost, strconv.Itoa(port)))
			if err != nil {
				if said[port] != err.Error() {
					said[port] = err.Error()
					log.Printf("只读网页的端口 %d 用不了，过一会儿再试：%v", port, err)
				}
				continue
			}
			open[port] = true
			a.sitePort.CompareAndSwap(0, int32(port))
			log.Printf("只读网页在端口 %d", port)
			go (&http.Server{Handler: a.siteRoutes(), ReadHeaderTimeout: 10 * time.Second}).Serve(ln)
		}
		if !announce || !open[ports[0]] {
			continue
		}
		now := ""
		if addrs := a.lanAddrs(); len(addrs) > 0 {
			now = addrs[0]
		}
		select {
		case <-gone:
			stop, gone, ip = nil, nil, "" // 自己停了，重新来
		default:
		}
		if now == ip {
			continue
		}
		if stop != nil {
			stop()
			stop, gone = nil, nil
		}
		if ip = now; ip == "" {
			continue
		}
		var err error
		if stop, gone, err = platform.Announce(siteName, siteLabel, ip, ports[0]); err != nil {
			log.Printf("没能广播 %s.local：%v", siteName, err)
			stop, gone = nil, nil
			continue
		}
		log.Printf("只读网页的地址：http://%s.local（%s）", siteName, ip)
	}
}

func (a *App) siteRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if port := a.libraryPortOf(r); port != 0 && r.URL.Query().Get("view") == "" {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, fmt.Sprintf("http://localhost:%d/", port), http.StatusFound) // # 后面的浏览器会带过去
			return
		}
		servePage(w, "home.html")
	})
	// 装程序的引导页在程序自己的端口上，见 guide.go
	mux.HandleFunc("GET /install", func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		http.Redirect(w, r, "http://"+net.JoinHostPort(host, strconv.Itoa(a.port))+"/", http.StatusFound)
	})
	mux.Handle("GET /review", http.RedirectHandler("/install", http.StatusFound)) // 审片要装程序
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(web.FS)))
	mux.HandleFunc("GET /favicon.png", favicon)
	mux.HandleFunc("GET /api/library", func(w http.ResponseWriter, r *http.Request) { writeTagged(w, r, a.visitorView()) })
	mux.HandleFunc("GET /api/library/thumb/{hash}", a.apiLibraryThumb)
	mux.HandleFunc("GET /api/library/file/{hash}", a.apiLibraryFile)
	mux.HandleFunc("GET /api/library/download/{id}", a.siteDownload)
	a.ratePhoneRoutes(mux)
	return safePage(mux)
}

// libraryPortOf：来访的电脑上开着带资产库的程序时，返回它的端口。自己用 moreandmo.local 打开自己时，来源是本机的局域网地址。
func (a *App) libraryPortOf(r *http.Request) int {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return 0
	}
	if ip := net.ParseIP(host); ip.IsLoopback() && lanHost == "" {
		return a.port
	}
	for _, ip := range a.lanAddrs() {
		if ip == host {
			return a.port
		}
	}
	for _, d := range a.peers.Snapshot() {
		if ip, port, err := net.SplitHostPort(d.Addr); err == nil && ip == host && d.Online && a.lib.has(d.ID) {
			n, _ := strconv.Atoi(port)
			return n
		}
	}
	return 0
}

// has 判断一台电脑上有没有资产库，旧版本没有。
func (l *assetLib) has(id string) (yes bool) {
	l.with(id, func(p *libPeer) { yes = p.seen })
	return yes
}

// visitorView 是给来访的人看的资料：去掉只和这台电脑、这个人有关的，和同事的设备 ID。
func (a *App) visitorView() *libraryView {
	v := a.libraryView()
	out := &libraryView{Readonly: true, Ready: v.Ready, OS: v.OS, Assets: v.Assets, Looks: v.Looks, Projects: v.Projects, People: []personView{}, Notes: []noteView{}}
	if !v.Ready {
		out.Error = "资产库现在打不开，请告诉管理员"
	}
	hide := func(m *library.Mark) *library.Mark {
		if m == nil {
			return nil
		}
		return &library.Mark{ByName: m.ByName, At: m.At, Reason: m.Reason, Admin: m.Admin}
	}
	for i := range out.Assets {
		x := &out.Assets[i]
		x.Owner, x.CanEdit, x.Mine, x.Holders, x.Local, x.Auto, x.Job, x.Cleaned = "", false, false, []holderView{}, "", false, nil, hide(x.Cleaned)
	}
	for i := range out.Looks {
		x := &out.Looks[i]
		x.Owner, x.CanEdit, x.Mine, x.Cleaned = "", false, false, hide(x.Cleaned)
	}
	for i := range out.Projects {
		out.Projects[i].PID, out.Projects[i].People = "", []string{}
	}
	return out
}

// siteDownload 把一项资产打包给只用浏览器的人。图片本来就压缩过，直接装进去。
func (a *App) siteDownload(w http.ResponseWriter, r *http.Request) {
	lib, files := a.lib.now()
	if lib == nil {
		httpErr(w, errNoLibrary, http.StatusServiceUnavailable)
		return
	}
	s := lib.State()
	x := shownAsset(s, r.PathValue("id"))
	if x == nil {
		httpErr(w, errNoAsset, http.StatusNotFound)
		return
	}
	list, complete := files.Saved(s, x.ID)
	if !complete {
		http.Error(w, "原图还没有收全，请过一会儿再下载", http.StatusServiceUnavailable)
		return
	}
	name := library.SafeName(x.Name)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="download.zip"; filename*=UTF-8''`+strings.ReplaceAll(url.QueryEscape(name), "+", "%20")+".zip")
	z := zip.NewWriter(w)
	for _, f := range list {
		if err := addToZip(z, name+"/"+f.Name, f.Path); err != nil {
			log.Printf("打包「%s」中断：%v", x.Name, err)
			panic(http.ErrAbortHandler) // 已经开始发了，断开连接，不能让人拿到一个看着完整的坏包
		}
	}
	if err := z.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func addToZip(z *zip.Writer, name, path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: st.ModTime()})
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return err
}

// parsePorts 读 -site 参数，比如 80,8787。
func parsePorts(s string) (out []int, err error) {
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n <= 0 || n > 65535 {
			return nil, fmt.Errorf("端口不对：%s", p)
		}
		out = append(out, n)
	}
	return out, nil
}
