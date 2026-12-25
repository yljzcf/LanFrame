package main

import (
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()

	// 给局域网里其他电脑用的接口。除了基本信息、握手和安装包，都要带着项目的通行证（见 auth.go），
	// 只能拿到这个项目共享文件夹里扫描到的视频和批注
	peer := http.NewServeMux()
	peer.HandleFunc("GET /peer/info", a.peerInfo)
	peer.HandleFunc("POST /peer/hello", a.peerHello)
	peer.HandleFunc("GET /peer/project", a.forPeer((*Project).peerProject))
	peer.HandleFunc("GET /peer/videos", a.forPeer((*Project).peerVideos))
	peer.HandleFunc("GET /peer/video/{fp}", a.forPeer((*Project).peerVideo))
	peer.HandleFunc("GET /peer/records", a.forPeer((*Project).peerRecords))
	peer.HandleFunc("GET /peer/record/{id}", a.forPeer((*Project).peerRecord))
	peer.HandleFunc("GET /peer/image/{name}", a.forPeer((*Project).peerImage))
	// 同事送来这台电脑缺的批注和图片，见 pushTo
	peer.HandleFunc("POST /peer/record", a.forPeer((*Project).peerAddRecord))
	peer.HandleFunc("GET /peer/missing-images", a.forPeer((*Project).peerMissingImages))
	peer.HandleFunc("POST /peer/image/{name}", a.forPeer((*Project).peerAddImage))
	// 共享文件夹里的文件，给同事浏览和下载（只读），见 files.go
	peer.HandleFunc("GET /peer/files", a.forPeer((*Project).peerFiles))
	peer.HandleFunc("GET /peer/file", a.forPeer((*Project).peerFile))
	peer.HandleFunc("GET /peer/check/file", a.forPeer((*Project).peerFile))
	peer.HandleFunc("GET /peer/check/video/{fp}", a.forPeer((*Project).peerVideo))
	// 新版本的安装包本来就是公开的，靠签名防伪，不需要验证码
	peer.HandleFunc("GET /peer/update", a.peerUpdate)
	peer.HandleFunc("GET /peer/update/{name}", a.peerUpdateFile)
	mux.Handle("/peer/", notFromBrowser(peer))
	mux.HandleFunc("GET /download/{name}", a.download)

	// 只给本机网页用的接口
	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", a.apiState)
	api.HandleFunc("POST /api/setup", a.apiSetup)
	api.HandleFunc("GET /api/fs", a.apiFS)
	api.HandleFunc("POST /api/peers", a.apiAddPeer)
	api.HandleFunc("POST /api/toggle", a.apiToggle)
	api.HandleFunc("POST /api/perms/{action}", a.apiPerms) // 系统权限，见 perms.go
	api.HandleFunc("POST /api/update/check", a.apiUpdateCheck)
	api.HandleFunc("POST /api/update/apply", a.apiUpdateApply)
	api.HandleFunc("POST /api/update/later", a.apiUpdateLater)
	// 从同事电脑上拿文件：所有项目共用一个下载列表，见 downloads.go
	api.HandleFunc("POST /api/downloads/{id}/{action}", a.apiDownloadAction)
	api.HandleFunc("POST /api/downloads/clear", a.apiClearDownloads)
	// 项目，见 project.go
	api.HandleFunc("POST /api/projects/find", a.apiFindProject)
	api.HandleFunc("POST /api/projects", a.apiAddProject)
	api.HandleFunc("POST /api/projects/{id}/remove", func(w http.ResponseWriter, r *http.Request) { reply(w, a.removeProject(r.PathValue("id"))) })
	api.HandleFunc("GET /api/find", a.apiFindVideo)
	// 一个项目里的接口，都是 /api/p/项目标记/…
	inProject := func(method, path string, h func(*Project, http.ResponseWriter, *http.Request)) {
		api.HandleFunc(method+" /api/p/{pid}"+path, func(w http.ResponseWriter, r *http.Request) {
			pj := a.project(r.PathValue("pid"))
			if pj == nil {
				httpErr(w, errors.New("这个项目已经退出了"), http.StatusNotFound)
				return
			}
			h(pj, w, r)
		})
	}
	inProject("POST", "/info", (*Project).apiEditInfo)
	inProject("POST", "/folder", (*Project).apiChangeFolder)
	inProject("POST", "/autobackup", (*Project).apiAutoBackup)
	inProject("POST", "/people/remove", (*Project).apiRemovePerson)
	inProject("POST", "/rescan", (*Project).apiRescan)
	inProject("GET", "/stream/{fp}", (*Project).apiStream)
	inProject("GET", "/annotations", (*Project).apiAnnotations)
	inProject("POST", "/annotations", (*Project).apiCreate)
	inProject("POST", "/annotations/{ann}/{action}", (*Project).apiAction)
	inProject("POST", "/images", (*Project).apiUploadImage)
	inProject("GET", "/images/{name}", (*Project).peerImage)
	inProject("POST", "/versions/answer", (*Project).apiVersionAnswer)
	inProject("POST", "/versions/move", (*Project).apiVersionMove)
	inProject("POST", "/versions/rename", (*Project).apiVersionRename)
	inProject("POST", "/versions/fixname", (*Project).apiVersionFixName)
	inProject("GET", "/inbox", (*Project).apiInbox) // 提醒，见 notify.go
	inProject("POST", "/inbox/read", (*Project).apiInboxRead)
	inProject("GET", "/peer-files", (*Project).apiPeerFiles)
	inProject("POST", "/downloads", (*Project).apiStartDownloads)
	inProject("POST", "/backup", (*Project).apiBackupVideo)
	inProject("POST", "/open-share", (*Project).apiOpenShare)
	inProject("POST", "/open-backup", (*Project).apiOpenBackup)
	// 只看来源地址挡不住跨站请求：用户浏览的任何网页都能让浏览器往 localhost 发 POST，
	// 所以再拒绝其他网站发来的修改请求
	mux.Handle("/api/", localOnly(http.NewCrossOriginProtection().Handler(api)))

	web, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(web)))
	mux.HandleFunc("GET /favicon.png", favicon)
	mux.HandleFunc("GET /{$}", a.index)
	return a.noteInbound(a.pausedGate(mux))
}

// notFromBrowser：/peer/ 只给其他电脑上的审片程序用。浏览器发的请求都带 Sec-Fetch-Site，程序之间的请求不带，
// 这样恶意网页即使用 DNS 重绑定把自己的域名指向这台电脑，也读不到视频和批注。
func notFromBrowser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "只给审片程序之间使用", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var faviconPNG = sync.OnceValue(func() []byte { return platform.AppIcon(64, false) })

func favicon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=86400")
	w.Write(faviconPNG())
}

// pausedGate：暂停服务时只给本机网页用，局域网里的请求一律拒绝，同事那边看到的就是离线。
func (a *App) pausedGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.paused() && !isLocal(r) {
			http.Error(w, "服务已暂停", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLocal 判断请求是否来自本机浏览器。同时检查 Host，防止其他网站借道访问本机接口。
func isLocal(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return false
	}
	h, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		h = r.Host
	}
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r) {
			http.Error(w, "只能在本机访问", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

func httpErr(w http.ResponseWriter, err error, code int) {
	http.Error(w, err.Error(), code)
}

// reply 是没有别的内容要返回的接口的回应。
func reply(w http.ResponseWriter, err error) {
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// ---- 局域网接口 ----

func (a *App) peerInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, peerInfo{
		App: appName, ID: a.me().ID, Name: a.config().Nickname, Port: a.port,
		Version: version, Update: a.upd.cache.Complete(), Rev: a.rev(),
	})
}

func (pj *Project) peerVideos(w http.ResponseWriter, r *http.Request) {
	list := pj.listing()
	for _, v := range list {
		v.Suggest = ""
	}
	writeJSON(w, list)
}

func (pj *Project) peerVideo(w http.ResponseWriter, r *http.Request) {
	if !pj.fileShareOn() {
		http.NotFound(w, r)
		return
	}
	v := pj.videos.Get(r.PathValue("fp"))
	if v == nil {
		http.NotFound(w, r)
		return
	}
	serveVideoFile(w, r, v)
}

func serveVideoFile(w http.ResponseWriter, r *http.Request, v *media.VideoInfo) {
	f, err := os.Open(v.Path())
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if serveChecksum(w, r, f) {
		return
	}
	// 类型按扩展名给，不让浏览器自己猜：共享文件夹里的东西不能被当成网页打开
	w.Header().Set("Content-Type", media.ContentType(v.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, v.Name, time.UnixMilli(v.ModTime), f)
}

func (pj *Project) peerRecords(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		writeJSON(w, []store.RecordStub{})
		return
	}
	writeJSON(w, st.List())
}

func (pj *Project) peerRecord(w http.ResponseWriter, r *http.Request) {
	st, id := pj.getStore(), r.PathValue("id")
	if st == nil || !store.ValidRecordID(id) || !st.Has(id) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	http.ServeFile(w, r, st.RecordPath(id))
}

func (pj *Project) peerImage(w http.ResponseWriter, r *http.Request) {
	st, name := pj.getStore(), r.PathValue("name")
	if st == nil || !store.ValidImageName(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "max-age=31536000, immutable")
	http.ServeFile(w, r, st.ImagePath(name))
}

// peerAddRecord 收下同事送来的一条批注记录，校验和自己去拉的一样（项目、作者、签名）。
func (pj *Project) peerAddRecord(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		httpErr(w, errors.New("共享文件夹打不开"), http.StatusServiceUnavailable)
		return
	}
	var rec store.Record
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&rec); err != nil {
		httpErr(w, errors.New("记录不对"), http.StatusBadRequest)
		return
	}
	if err := rec.Validate(pj.id); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	if _, err := st.Add(&rec); err != nil { // 校验过了，剩下的是写不进硬盘
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	reply(w, nil)
}

// peerMissingImages 是批注里用到、这台电脑还没有的图片。
func (pj *Project) peerMissingImages(w http.ResponseWriter, r *http.Request) {
	names := []string{}
	if st := pj.getStore(); st != nil {
		names = append(names, st.MissingImages()...)
	}
	writeJSON(w, names)
}

// peerAddImage 收下同事送来的一张图片。只收批注里用到、还缺着的，别的不收。
func (pj *Project) peerAddImage(w http.ResponseWriter, r *http.Request) {
	st, name := pj.getStore(), r.PathValue("name")
	if st == nil || !slices.Contains(st.MissingImages(), name) {
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
	if err == nil {
		err = st.AddImage(name, data)
	}
	reply(w, err)
}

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

var guideTmpl = template.Must(template.ParseFS(webFS, "web/guide.html"))

func (a *App) index(w http.ResponseWriter, r *http.Request) {
	if isLocal(r) {
		data, _ := webFS.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
		return
	}
	// 同事用浏览器打开这台电脑的地址时（包括点分享链接），看到的是下载和加入引导。
	// 分享链接由网页转到对方自己电脑上的程序打开，AppPort 是那个程序的端口，不知道对方开着程序时是 0。
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	guideTmpl.Execute(w, map[string]any{
		"Name":    a.config().Nickname,
		"Files":   a.downloadFiles(),
		"AppPort": a.visitorAppPort(r),
		"Port":    a.port,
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
	return a.peers.appPortAt(host)
}

// ---- 本机接口 ----

// apiState 是网页轮询的状态：本机的、所有项目的概况，和正在看的项目（p）的详细情况。网页看得见时带着 v。
func (a *App) apiState(w http.ResponseWriter, r *http.Request) {
	c, me, active := a.config(), a.me(), a.active()
	if r.URL.Query().Get("v") != "" { // 网页看得见，不是在后台的标签页里
		a.upd.pageVisible()
	}
	type brief struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		ShareDir     string `json:"shareDir"`
		InboxVersion int64  `json:"inboxVersion"`
		Unread       int    `json:"unread"`
		Newest       string `json:"newest,omitempty"` // 最新一条提醒，变了说明有新的
		Error        bool   `json:"error,omitempty"`  // 共享文件夹打不开
	}
	projects := []brief{}
	var cur *Project
	for _, pj := range active {
		pc := pj.config()
		b := brief{ID: pj.id, Name: pc.Name, ShareDir: pc.ShareDir, Error: pj.shareError() != ""}
		b.Unread, b.Newest = pj.inboxSummary()
		if st := pj.getStore(); st != nil {
			b.InboxVersion = st.Version()
		}
		projects = append(projects, b)
		if cur == nil || pj.id == r.URL.Query().Get("p") {
			cur = pj
		}
	}
	resp := map[string]any{
		"me":      map[string]string{"id": me.ID, "code": store.DeviceCode(me.ID), "name": c.Nickname},
		"paused":  c.Paused,
		"formats": media.Formats(),
		"toggles": map[string]bool{
			"autostart":          platform.AutostartEnabled(),
			"autostartSupported": platform.AutostartSupported(),
			"silentStart":        c.SilentStart,
		},
		"port":      a.port,
		"addrs":     a.lanAddrs(),
		"os":        runtime.GOOS,
		"version":   version,
		"update":    a.updateState(),
		"perms":     a.permsView(),
		"downloads": a.downloadsView(),
		"projects":  projects,
	}
	if cur != nil {
		resp["project"] = cur.state()
	}
	writeJSON(w, resp)
}

func (pj *Project) state() map[string]any {
	c := pj.config()
	mine, peers := pj.videoView()
	resp := map[string]any{
		"id":         pj.id,
		"name":       c.Name,
		"code":       c.Code,
		"shareDir":   c.ShareDir,
		"shareError": pj.shareError(),
		"linkRef":    pj.linkRef(),
		"autoBackup": pj.autoView(),
		"mine":       mine,
		"peers":      peers,
		"people":     pj.people(peers), // 成员列表：见过的同事和批注里出现过的人
		"outsiders":  pj.outsiders(peers),
	}
	if st := pj.getStore(); st != nil {
		resp["annVersion"] = st.Version()
		resp["counts"] = st.AnnCounts()
		if info := st.Info(); info != nil {
			resp["info"] = info
		}
	}
	return resp
}

func (a *App) apiSetup(w http.ResponseWriter, r *http.Request) {
	var body struct{ Nickname string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	reply(w, a.setNickname(body.Nickname))
}

// apiFS 给网页里的文件夹选择器用：浏览器拿不到本地路径，所以由程序列出目录。
func (a *App) apiFS(w http.ResponseWriter, r *http.Request) {
	home, _ := os.UserHomeDir()
	p := r.URL.Query().Get("path")
	if p == "" {
		p = home
	}
	p = filepath.Clean(p)
	entries, err := os.ReadDir(p)
	if err != nil {
		httpErr(w, errors.New("打不开这个文件夹"), http.StatusBadRequest)
		return
	}
	type item struct {
		Name  string `json:"name,omitempty"`
		Label string `json:"label,omitempty"`
		Path  string `json:"path"`
	}
	dirs := []item{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "$") && !store.IsSyncDir(e.Name()) {
			dirs = append(dirs, item{Name: e.Name(), Path: filepath.Join(p, e.Name())})
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name < dirs[j].Name })
	parent := filepath.Dir(p)
	if parent == p {
		parent = ""
	}
	roots := []item{{Label: "个人文件夹", Path: home}, {Label: "桌面", Path: filepath.Join(home, "Desktop")}}
	if runtime.GOOS == "windows" {
		for c := 'C'; c <= 'Z'; c++ {
			d := string(c) + `:\`
			if _, err := os.Stat(d); err == nil {
				roots = append(roots, item{Label: string(c) + " 盘", Path: d})
			}
		}
	} else if vols, err := os.ReadDir("/Volumes"); err == nil {
		for _, v := range vols {
			roots = append(roots, item{Label: v.Name(), Path: filepath.Join("/Volumes", v.Name())})
		}
	}
	// movable：选它做共享文件夹时，有多少项会挪进"分享"，网页上先让用户确认
	writeJSON(w, map[string]any{"path": p, "parent": parent, "dirs": dirs, "roots": roots, "movable": store.MovableCount(p), "system": store.SystemFolder(realPath(p))})
}

func (a *App) apiAddPeer(w http.ResponseWriter, r *http.Request) {
	var body struct{ Addr string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	info, err := a.addManual(body.Addr)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, info)
}

// apiRemovePerson 把离线的人从成员列表里移除（成员窗口里的"移除"）。
func (pj *Project) apiRemovePerson(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	if err := pj.removePerson(body.ID); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (pj *Project) apiRescan(w http.ResponseWriter, r *http.Request) {
	// 共享文件夹没打开时先重新打开（用户点"重试"会走这里，macOS 也会在这时弹出访问询问）
	if pj.getStore() == nil {
		if _, err := pj.openShare(pj.config().ShareDir, false, nil); err != nil {
			httpErr(w, errors.New(pj.shareError()), http.StatusBadRequest)
			return
		}
	}
	pj.rescan()
	writeJSON(w, map[string]bool{"ok": true})
}

func (pj *Project) apiVersionAnswer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FP  string
		Yes bool
	}
	vs := pj.getVersions()
	if err := readJSON(r, &body); err != nil || vs == nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	if err := vs.Answer(body.FP, body.Yes); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (pj *Project) apiVersionMove(w http.ResponseWriter, r *http.Request) {
	var body struct{ FP, Group string }
	vs := pj.getVersions()
	if err := readJSON(r, &body); err != nil || vs == nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	if err := vs.Move(body.FP, body.Group); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (pj *Project) apiVersionRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Group, Name string
		RenameFiles bool
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	failed, err := pj.renameVideo(body.Group, body.Name, body.RenameFiles)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"failed": failed})
}

// apiVersionFixName 把文件名里偏小的版本号改成程序编的号（视频上方"改正"）。
func (pj *Project) apiVersionFixName(w http.ResponseWriter, r *http.Request) {
	var body struct{ FP string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	name, err := pj.fixVersionName(body.FP)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"name": name})
}

// apiToggle 改托盘里也有的三个开关：开机启动、静默运行、启动服务。
func (a *App) apiToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string
		On   bool
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	var err error
	switch body.Name {
	case "running":
		err = a.setPaused(!body.On)
	case "autostart":
		err = a.setAutostart(body.On)
	case "silentStart":
		err = a.setSilentStart(body.On)
	default:
		err = errors.New("未知的开关")
	}
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// apiStream 把视频交给本机浏览器：本机有就直接读，没有就转发对方电脑上的原文件。
// 走本机地址可以让网页正常截取画面。
func (pj *Project) apiStream(w http.ResponseWriter, r *http.Request) {
	fp := r.PathValue("fp")
	if v := pj.videos.Get(fp); v != nil {
		serveVideoFile(w, r, v)
		return
	}
	if pj.app.paused() {
		http.Error(w, "服务已暂停", http.StatusServiceUnavailable)
		return
	}
	owner := r.URL.Query().Get("owner")
	var candidates []Peer
	for _, p := range pj.peers() {
		if !p.Online {
			continue
		}
		for _, v := range p.Videos {
			if v.FP == fp && !v.Missing {
				if p.ID == owner {
					candidates = append([]Peer{p}, candidates...)
				} else {
					candidates = append(candidates, p)
				}
				break
			}
		}
	}
	for _, p := range candidates {
		header := http.Header{}
		for _, h := range []string{"Range", "If-Range"} {
			if v := r.Header.Get(h); v != "" {
				header.Set(h, v)
			}
		}
		resp, err := pj.peerDo(r.Context(), pj.app.stream, p.ID, p.Addr, "/peer/video/"+fp, header)
		if err != nil {
			continue
		}
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			continue
		}
		defer resp.Body.Close()
		for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "Etag"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
		return
	}
	http.Error(w, "视频所在的电脑不在线", http.StatusNotFound)
}

func (pj *Project) apiAnnotations(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		httpErr(w, errors.New("共享文件夹打不开"), http.StatusBadRequest)
		return
	}
	items, deleted := st.Annotations(r.URL.Query().Get("fp"), pj.app.me().ID)
	writeJSON(w, map[string]any{"items": items, "deleted": deleted, "version": st.Version()})
}

// checkContent 检查网页发来的批注内容。@ 的人去掉重复的和自己。
func checkContent(st *store.Store, c *store.Content, me string) error {
	if c.Frame < 0 || utf8.RuneCountInString(c.Text) > 5000 || len(c.Strokes) > 500 || len(c.Attachments) > 20 || len(c.Mentions) > 20 {
		return errors.New("批注内容不合法")
	}
	var mentions []string
	for _, id := range c.Mentions {
		if !store.ValidDeviceID(id) {
			return errors.New("@ 的人不对")
		}
		if id != me && !slices.Contains(mentions, id) {
			mentions = append(mentions, id)
		}
	}
	c.Mentions = mentions
	if strings.TrimSpace(c.Text) == "" && len(c.Strokes) == 0 && len(c.Attachments) == 0 {
		return errors.New("批注是空的：写点文字、画一笔或者加一张图")
	}
	for _, name := range append([]string{c.Shot}, c.Attachments...) {
		if name == "" {
			continue
		}
		if !store.ValidImageName(name) {
			return errors.New("图片名不对")
		}
		if _, err := os.Stat(st.ImagePath(name)); err != nil {
			return errors.New("图片还没上传")
		}
	}
	return nil
}

func (pj *Project) newRecord(st *store.Store, me *store.Identity, typ, ann string) *store.Record {
	return &store.Record{
		Project: pj.id, Type: typ, Ann: ann, Clock: st.NextClock(), Time: time.Now().UnixMilli(),
		Author: me.ID, AuthorName: pj.app.config().Nickname,
	}
}

func (pj *Project) commit(w http.ResponseWriter, st *store.Store, me *store.Identity, rec *store.Record) {
	if err := me.Sign(rec); err != nil {
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	if _, err := st.Add(rec); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"id": rec.ID})
}

func (pj *Project) apiCreate(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		httpErr(w, errors.New("共享文件夹打不开"), http.StatusBadRequest)
		return
	}
	var body struct {
		Video   store.VideoRef
		Content store.Content
		ReplyTo string
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	var quote *store.Quote
	if body.ReplyTo != "" {
		// 回复：视频和时间码跟原批注一致，不带截图和画面标注，并带上原批注的内容
		parent := st.Get(body.ReplyTo)
		if parent == nil || parent.Type != "create" {
			httpErr(w, errors.New("要回复的批注不存在或已被删除"), http.StatusNotFound)
			return
		}
		if parent.ReplyTo != "" { // 回复的回复也挂在最上面那条批注下
			body.ReplyTo = parent.ReplyTo
		}
		items, _ := st.Annotations(parent.Video.FP, "")
		quote = &store.Quote{Author: parent.Author, AuthorName: parent.AuthorName, Text: parent.Content.Text}
		for _, it := range items {
			if it.ID == parent.ID {
				quote.Text = it.Content.Text // 用原批注最新修改后的内容
			}
		}
		body.Video = *parent.Video
		body.Content.Frame, body.Content.Seconds = parent.Content.Frame, parent.Content.Seconds
		body.Content.Shot, body.Content.Strokes = "", nil
	}
	if !media.ValidFP(body.Video.FP) || body.Video.Owner == "" {
		httpErr(w, errors.New("视频信息不完整"), http.StatusBadRequest)
		return
	}
	me := pj.app.me()
	if err := checkContent(st, &body.Content, me.ID); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	// 批注 ID 前半段是作者标记，后半段随机
	id := store.AuthorTag(me.ID) + store.RandomHex(8)
	rec := pj.newRecord(st, me, "create", id)
	rec.ID = id
	rec.Video = &body.Video
	rec.Content = &body.Content
	rec.ReplyTo = body.ReplyTo
	rec.Quote = quote
	pj.commit(w, st, me, rec)
}

func (pj *Project) apiAction(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	ann, action := r.PathValue("ann"), r.PathValue("action")
	if st == nil || !store.ValidRecordID(ann) {
		http.NotFound(w, r)
		return
	}
	create := st.Get(ann)
	if create == nil || create.Type != "create" {
		httpErr(w, errors.New("批注不存在或已被删除"), http.StatusNotFound)
		return
	}
	me := pj.app.me()
	isAuthor := create.Author == me.ID
	rec := pj.newRecord(st, me, action, ann)
	rec.ID = store.RandomHex(16)
	switch action {
	case "edit":
		if !isAuthor {
			httpErr(w, errors.New("只有作者本人能修改"), http.StatusForbidden)
			return
		}
		var body struct{ Content store.Content }
		if err := readJSON(r, &body); err != nil {
			httpErr(w, err, http.StatusBadRequest)
			return
		}
		body.Content.Frame, body.Content.Seconds, body.Content.Shot = create.Content.Frame, create.Content.Seconds, create.Content.Shot
		if err := checkContent(st, &body.Content, me.ID); err != nil {
			httpErr(w, err, http.StatusBadRequest)
			return
		}
		rec.Content = &body.Content
	case "delete":
		if !isAuthor {
			httpErr(w, errors.New("只有作者本人能删除"), http.StatusForbidden)
			return
		}
		rec.Video = create.Video
	default:
		http.NotFound(w, r)
		return
	}
	pj.commit(w, st, me, rec)
}

var imageTypes = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp"}

func (pj *Project) apiUploadImage(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		httpErr(w, errors.New("共享文件夹打不开"), http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 30<<20+1))
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	if len(data) > 30<<20 {
		httpErr(w, errors.New("图片不能超过 30MB"), http.StatusBadRequest)
		return
	}
	ext, ok := imageTypes[http.DetectContentType(data)]
	if !ok {
		httpErr(w, errors.New("只支持 PNG、JPG、GIF、WebP 图片"), http.StatusBadRequest)
		return
	}
	name, err := st.PutImage(data, ext)
	if err != nil {
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"name": name})
}
