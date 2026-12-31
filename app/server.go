package main

import (
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"lanreview/internal/library"
	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
	"lanreview/web"
)

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()

	// 给局域网里其他电脑用的接口。除了基本信息、握手和安装包，都要带着项目的通行证（见 auth.go），
	// 只能拿到这个项目的批注和共享文件夹里的文件
	peer := http.NewServeMux()
	peer.HandleFunc("GET /peer/info", a.peerInfo)
	peer.HandleFunc("POST /peer/hello", a.peerHello)
	peer.HandleFunc("GET /peer/project", a.forPeer((*Project).peerProject))
	peer.HandleFunc("POST /peer/poke", a.forPeer((*Project).peerPoke))
	peer.HandleFunc("GET /peer/videos", a.forPeer((*Project).peerVideos))
	peer.HandleFunc("GET /peer/video/{fp}", a.forPeer((*Project).peerVideo))
	peer.HandleFunc("GET /peer/records", a.forPeer((*Project).peerRecords))
	peer.HandleFunc("GET /peer/record/{id}", a.forPeer((*Project).peerRecord))
	peer.HandleFunc("GET /peer/image/{name}", a.forPeer((*Project).peerImage))
	// 同事送来这台电脑缺的批注和图片，见 pushTo
	peer.HandleFunc("POST /peer/record", a.forPeer((*Project).peerAddRecord))
	peer.HandleFunc("GET /peer/missing-images", a.forPeer((*Project).peerMissingImages))
	peer.HandleFunc("POST /peer/image/{name}", a.forPeer((*Project).peerAddImage))
	// 共享文件夹里的文件，给同事浏览和下载（只读），见 share_files.go
	peer.HandleFunc("GET /peer/files", a.forPeer((*Project).peerFiles))
	peer.HandleFunc("GET /peer/file", a.forPeer((*Project).peerFile))
	peer.HandleFunc("GET /peer/check/file", a.forPeer((*Project).peerFile))
	peer.HandleFunc("GET /peer/check/video/{fp}", a.forPeer((*Project).peerVideo))
	// 新版本的安装包本来就是公开的，靠签名防伪，不需要验证码
	peer.HandleFunc("GET /peer/update", a.peerUpdate)
	peer.HandleFunc("GET /peer/update/{name}", a.peerUpdateFile)
	a.libraryRoutes(peer)
	a.ratingRoutes(peer)
	peer.HandleFunc("POST /peer/describe/{kind}", a.peerDescribe) // 替同事看图写标签，见 describe.go
	peer.HandleFunc("POST /peer/about", a.peerAbout)              // 同事的系统版本，见 about.go
	peer.HandleFunc("POST /peer/link", a.peerLink)                // 同事要短链接，见 links.go
	peer.HandleFunc("POST /peer/bug", a.peerBug)                  // 同事提的 bug，见 bug.go
	mux.Handle("/peer/", onlyPrograms(peer))
	mux.HandleFunc("GET /download/{name}", a.download)
	mux.HandleFunc("GET /guide/status", a.guideStatus)

	// 只给本机网页用的接口
	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", a.apiState)
	api.HandleFunc("GET /api/here", a.apiHere)
	api.HandleFunc("POST /api/setup", a.apiSetup)
	api.HandleFunc("POST /api/short-link", a.apiShortLink) // 分享用的短链接，见 links.go
	api.HandleFunc("POST /api/bug", a.apiBug)              // 提个 bug，见 bug.go
	a.libraryAPI(api)                                      // 资产库，见 library_api.go
	a.ratingAPI(api)                                       // 评分，见 rating.go、rating_admin.go
	api.HandleFunc("GET /api/fs", a.apiFS)
	api.HandleFunc("POST /api/peers", a.apiAddPeer)
	api.HandleFunc("POST /api/toggle", a.apiToggle)
	api.HandleFunc("POST /api/notice/ok", a.apiNoticeOK)   // 提示看过了，见 notice.go
	api.HandleFunc("POST /api/perms/{action}", a.apiPerms) // 系统权限，见 perms.go
	api.HandleFunc("POST /api/update/check", a.apiUpdateCheck)
	api.HandleFunc("POST /api/update/apply", a.apiUpdateApply)
	api.HandleFunc("POST /api/update/later", a.apiUpdateLater)
	// 从同事电脑上拿文件：所有项目共用一个下载列表，见 backup_jobs.go
	api.HandleFunc("POST /api/downloads/{id}/{action}", a.apiDownloadAction)
	api.HandleFunc("POST /api/downloads/clear", a.apiClearDownloads)
	api.HandleFunc("GET /api/leftovers", a.apiLeftovers) // 原主人那边已经没有的备份，见 backup_clean.go
	api.HandleFunc("POST /api/leftovers/clean", a.apiCleanLeftovers)
	// 项目，见 project.go
	api.HandleFunc("GET /api/nearby", a.apiNearby) // 附近的人在用哪些项目，见 discovery.go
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
	inProject("POST", "/rescan", (*Project).apiRescan)
	inProject("POST", "/notice/ok", (*Project).apiNoticeOK)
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
	inProject("POST", "/opened", (*Project).apiOpened) // 打开过一个文件，见 unopened.go
	inProject("GET", "/peer-files", (*Project).apiPeerFiles)
	inProject("POST", "/downloads", (*Project).apiStartDownloads)
	inProject("POST", "/backup", (*Project).apiBackupVideo)
	inProject("POST", "/backup/remove", (*Project).apiRemoveBackup)
	inProject("POST", "/upload", (*Project).apiUpload)      // 存进“分享”，见 share_upload.go
	inProject("POST", "/gone/{action}", (*Project).apiGone) // 原主人删掉的文件，见 backup_gone.go
	inProject("POST", "/open-share", (*Project).apiOpenShare)
	inProject("POST", "/open-backup", (*Project).apiOpenBackup)
	mux.Handle("/api/", localOnly(ownPageOnly(api)))

	mux.Handle("GET /static/", safePage(http.StripPrefix("/static/", http.FileServerFS(web.FS))))
	mux.HandleFunc("GET /favicon.png", favicon)
	mux.Handle("GET /{$}", safePage(http.HandlerFunc(a.index)))                  // 资产库
	mux.Handle("GET /review", safePage(localOnly(http.HandlerFunc(reviewPage)))) // 内部审片
	return a.noteInbound(mux)
}

// onlyPrograms：/peer/ 只给其他电脑上的审片程序用，不给网页用。防的是恶意网站把自己的域名指到这台电脑
// （DNS 重绑定），让浏览器替它来读：这时 Host 是它的域名，而程序之间都按 IP 访问，所以只认 IP、localhost 和 .local。
// 浏览器在 localhost 上还会带 Sec-Fetch-Site，程序之间的请求不带，一起挡掉。
func onlyPrograms(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !directHost(r.Host) || r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "只给审片程序之间使用", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ownPageOnly：本机接口只给程序自己的网页用。只看来源地址挡不住跨站请求：用户浏览的任何网站，
// 都能让浏览器往 localhost 发请求，回应它虽然读不到，动作已经做了（读文件夹、开始更新、删批注）。
//
//   - 浏览器在 localhost 上一定会带 Sec-Fetch-Site，说是别的网站发来的一律拒绝，读取的也算；
//   - 修改的请求还必须带 X-LanFrame，网页的 api() 会带。别的网站加不上这个头，程序自己也不会带着它去访问
//     （所以就算被人骗着访问了本机，也按不动自己的按钮）。
func ownPageOnly(next http.Handler) http.Handler {
	next = http.NewCrossOriginProtection().Handler(next) // 不带 Sec-Fetch-Site 的老浏览器，看 Origin
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site := r.Header.Get("Sec-Fetch-Site")
		if (site != "" && site != "same-origin" && site != "none") || (r.Method != http.MethodGet && r.Header.Get("X-LanFrame") != "1") {
			http.Error(w, "只接受本机的审片网页发来的请求", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// safePage 给网页加上安全响应头：只运行程序自带的脚本，就算哪里漏了转义，插进来的脚本也跑不起来；
// 也不许别的网站把页面嵌进去骗人点。
func safePage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; "+
			"media-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

var faviconPNG = sync.OnceValue(func() []byte { return platform.AppIcon(64, false) })

func favicon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=86400")
	w.Write(faviconPNG())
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

// httpErr 回应一个错误。系统返回的英文错误换成中文，见 errors.go。
func httpErr(w http.ResponseWriter, err error, code int) {
	http.Error(w, logged(err).Error(), code)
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
	info := peerInfo{
		App: appName, ID: a.me().ID, Name: a.config().Nickname, Port: a.port,
		Version: version, Update: a.offered(), Rev: a.rev(), Proto: protocol, Lib: a.lib.info(), Scores: a.scoresAt(),
	}
	for _, pj := range a.active() {
		if len(info.Projects) < maxInfoProjects {
			info.Projects = append(info.Projects, infoProject{pj.linkRef(), pj.config().Name})
		}
	}
	writeJSON(w, info)
}

func (pj *Project) peerVideos(w http.ResponseWriter, r *http.Request) {
	data, _ := pj.catalogNow(catalogAge)
	writeList(w, r, data)
}

// writeList 回应一份清单。清单都是重复的字段名，压缩以后只有几分之一，WiFi 上差别不小。
func writeList(w http.ResponseWriter, r *http.Request, data []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if len(data) < 4<<10 || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Write(data)
		return
	}
	w.Header().Set("Content-Encoding", "gzip")
	z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	z.Write(data)
	z.Close()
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

// peerRecords 是批注记录的清单。带着 boot 和 since 来问的，只给那之后新增的；boot 对不上（这边重新打开过）就给全部。
func (pj *Project) peerRecords(w http.ResponseWriter, r *http.Request) {
	out := recordList{List: []store.RecordStub{}}
	if st := pj.getStore(); st != nil {
		q := r.URL.Query()
		since, err := strconv.ParseInt(q.Get("since"), 10, 64)
		if err != nil || q.Get("boot") != st.Boot() || since < 0 || since > st.Version() {
			since = 0
		}
		out.Boot = st.Boot()
		out.List, out.Ver = st.Since(since)
	}
	data, err := json.Marshal(out)
	if err != nil {
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	writeList(w, r, data)
}

func (pj *Project) peerRecord(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		httpErr(w, pj.closed(), http.StatusServiceUnavailable)
		return
	}
	rec := st.Get(r.PathValue("id"))
	if rec == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, rec)
}

// peerImage 给一张图片，同事和本机网页都用它。给之前先核对内容，坏的不给，见 store.CheckImage。
func (pj *Project) peerImage(w http.ResponseWriter, r *http.Request) {
	st, name := pj.getStore(), r.PathValue("name")
	if st == nil || st.CheckImage(name) != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", media.ContentType(name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "max-age=31536000, immutable")
	http.ServeFile(w, r, st.ImagePath(name))
}

// peerAddRecord 收下同事送来的一条批注记录，校验和自己去拉的一样（项目、作者、签名）。
func (pj *Project) peerAddRecord(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		httpErr(w, pj.closed(), http.StatusServiceUnavailable)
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

// peerAddImage 收下同事送来的一张图片。只收批注里用到、还缺着的，别的不收；正在从别人那里拿的也不收。
func (pj *Project) peerAddImage(w http.ResponseWriter, r *http.Request) {
	st, name := pj.getStore(), r.PathValue("name")
	if st == nil || !st.NeedsImage(name) {
		http.NotFound(w, r)
		return
	}
	done, _ := pj.flights.begin(name)
	if done == nil {
		http.NotFound(w, r)
		return
	}
	defer done()
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bigReply))
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	switch err := st.AddImage(name, data); {
	case err == nil:
		reply(w, nil)
	case errors.Is(err, store.ErrBadImage):
		httpErr(w, err, http.StatusBadRequest)
	default: // 写不进硬盘，别的图片也一样，同事看到这个就先不送了
		pj.cannotSave("图片", err)
		httpErr(w, err, http.StatusInternalServerError)
	}
}

// ---- 本机接口 ----

// apiState 是网页轮询的状态：本机的、所有项目的概况，和正在看的项目（p）的详细情况。网页看得见时带着 v。
// here 是这台电脑的情况，资产库和审片的“设置”都要：版本和更新、用户、地址、启动选项，见 web/setup.js。
func (a *App) here() map[string]any {
	c, me := a.config(), a.me()
	return map[string]any{
		"me": map[string]string{"id": me.ID, "code": store.DeviceCode(me.ID), "name": c.Nickname},
		"toggles": map[string]bool{
			"autostart":          platform.AutostartEnabled(),
			"autostartSupported": platform.AutostartSupported(),
			"silentStart":        c.SilentStart,
		},
		"home":     c.LibraryDir, // 「资产库」文件夹
		"addrs":    a.lanAddrs(),
		"os":       runtime.GOOS,
		"version":  version,
		"update":   a.updateState(),
		"mismatch": a.mismatch(), // 在线但版本不能互通的电脑
	}
}

// apiHere 给资产库网页用。不走 /api/state：那边会顺便记下正在看哪个项目，影响先同步谁。
func (a *App) apiHere(w http.ResponseWriter, r *http.Request) { writeJSON(w, a.here()) }

func (a *App) apiState(w http.ResponseWriter, r *http.Request) {
	active := a.active()
	if r.URL.Query().Get("v") != "" { // 网页看得见，不是在后台的标签页里
		a.upd.pageVisible()
	}
	if r.URL.Query().Get("f") != "" { // 而且有人正在用它
		a.push.pageWatched(r.URL.Query().Get("p"))
	}
	type brief struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		ShareDir     string   `json:"shareDir"`
		InboxVersion int64    `json:"inboxVersion"`
		Unread       int      `json:"unread"`
		Newest       string   `json:"newest,omitempty"`  // 最新一条提醒，变了说明有新的
		Opening      bool     `json:"opening,omitempty"` // 程序刚打开，共享文件夹还没打开完
		Error        bool     `json:"error,omitempty"`   // 共享文件夹打不开
		Online       []string `json:"online"`            // 在线的同事
		// 下面是“设置”里要的，所有项目一起列。占了多少、还有多少没备份，设置开着（brief 不是 1）时才算
		Code     string     `json:"code"`
		Lead     string     `json:"lead,omitempty"`
		LeadName string     `json:"leadName,omitempty"`
		Auto     autoView   `json:"auto"`
		Usage    *usageView `json:"usage,omitempty"`
	}
	short := r.URL.Query().Get("brief") == "1"
	projects := []brief{}
	var cur *Project
	for _, pj := range active {
		pc := pj.config()
		b := brief{ID: pj.id, Name: pc.Name, ShareDir: pc.ShareDir, Opening: pj.opening(), Error: pj.shareError() != "", Online: pj.onlineNames()}
		b.Unread, b.Newest = pj.inboxSummary()
		if st := pj.getStore(); st != nil {
			b.InboxVersion = st.Version()
			if info := st.Info(); info != nil {
				b.Lead, b.LeadName = info.Lead, info.LeadName
			}
		}
		b.Code, b.Auto = pc.Code, pj.autoSummary()
		if !short {
			b.Auto, b.Usage = pj.autoView(), pj.usageNow()
		}
		projects = append(projects, b)
		if cur == nil || pj.id == r.URL.Query().Get("p") {
			cur = pj
		}
	}
	resp := a.here()
	resp["formats"] = media.Formats()
	resp["port"] = a.port
	resp["perms"] = a.permsView()
	resp["notify"] = a.push.now() // 程序自己能不能弹系统通知，见 notify_push.go
	resp["downloads"] = a.downloadsView()
	resp["projects"] = projects
	if s := a.notice.text(); s != "" {
		resp["notice"] = s
	}
	if cur != nil {
		a.mu.Lock()
		a.viewing = cur.id
		a.mu.Unlock()
		q := r.URL.Query()
		folded := make(map[string]int)
		if q.Get("p") == cur.id {
			for id := range strings.SplitSeq(q.Get("fold"), ",") {
				if id != "" {
					folded[id] = 0
				}
			}
		}
		resp["project"] = cur.state(folded, q.Get("keep"))
	}
	writeJSON(w, resp)
}

func (pj *Project) state(folded map[string]int, keep string) map[string]any {
	c := pj.config()
	mine, peers := pj.visibleVideos(folded, keep)
	disowned := pj.disowned()
	disownedFPs := []string{}
	for _, v := range disowned {
		disownedFPs = append(disownedFPs, v.FP)
	}
	resp := map[string]any{
		"id":         pj.id,
		"name":       c.Name,
		"code":       c.Code,
		"shareDir":   c.ShareDir,
		"shareError": pj.shareError(),
		"linkRef":    pj.linkRef(),
		"folded":     folded,
		"mine":       mine,
		"peers":      peers,
		"people":     pj.people(peers), // 成员列表：见过的同事和批注里出现过的人
		"outsiders":  pj.outsiders(peers),
		"lost":       pj.lost(),               // 自己的文件没了，同事还有备份：问要不要恢复
		"dropped":    pj.droppedList(),        // 自己确认不要了、已经通知同事清理，还有人存着的
		"unwanted":   pj.unanswered(disowned), // 原主人确认不要了，自己还有备份：问要不要清理
		"disowned":   disownedFPs,             // 上面这些，加上回答过要留着的：取消备份时说明原主人已经不要了
		"unopened":   pj.unopened(),           // 同事新放的、还没打开过的文件，列表里加粗
	}
	if pj.opening() {
		resp["opening"] = true
	}
	if s := pj.notice.text(); s != "" {
		resp["notice"] = s
	}
	resp["autoBackup"] = pj.autoSummary()
	if st := pj.getStore(); st != nil {
		p := pj.videos.Now()
		if !p.Complete() || !pj.scannedOnce() {
			resp["scan"] = p // 正在检查自己的文件，查到哪了。第一片还没出来时是 0 / 0
		}
		if p.Skipped != (media.Skipped{}) {
			resp["skipped"] = p.Skipped // 没有列出来的，为什么
		}
		resp["annVersion"] = st.Version()
		counts := st.AnnCounts()
		if len(folded) > 0 {
			visible := make(map[string]int)
			add := func(list []*media.VideoEntry) {
				for _, v := range list {
					if n := counts[v.FP]; n > 0 {
						visible[v.FP] = n
					}
				}
			}
			add(mine)
			for _, p := range peers {
				add(p.Videos)
			}
			counts = visible
		}
		resp["counts"] = counts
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

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// apiFS 给网页里的文件夹选择器用：浏览器拿不到本地路径，所以由程序列出目录。
// apiFS 列出一个文件夹里的文件夹，给网页上选位置用。for=project 是给审片项目选的：有资产库的只能在「资产库」里面选。
func (a *App) apiFS(w http.ResponseWriter, r *http.Request) {
	home, _ := os.UserHomeDir()
	p := r.URL.Query().Get("path")
	within := ""
	if r.URL.Query().Get("for") == "project" {
		if within = a.projectRoot(); within != "" && !isDir(within) {
			httpErr(w, errors.New("找不到「资产库」文件夹（"+within+"），请先到资产库里重新指定它的位置"), http.StatusBadRequest)
			return
		}
	}
	review := ""
	if root := a.config().LibraryDir; root != "" {
		if d := filepath.Join(root, library.ReviewDir); isDir(d) {
			review = d
		}
	}
	if p == "" || within != "" && !inside(realPath(within), realPath(p)) {
		p = cmp.Or(review, within, home)
	}
	p = filepath.Clean(p)
	if isWindows && strings.HasPrefix(p, `\\`) {
		// 一读 \\某台电脑\共享 这样的网络路径，系统就会带着当前用户的登录信息去连那台电脑
		httpErr(w, errors.New("请选这台电脑上的文件夹，网络位置不能用"), http.StatusBadRequest)
		return
	}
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
	top := within != "" && inside(realPath(p), realPath(within)) // 已经在最上面
	for _, e := range entries {
		if top && e.Name() == library.SavedDir {
			continue // 资产存在这里，不能给项目用
		}
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "$") && !store.IsSyncDir(e.Name()) {
			dirs = append(dirs, item{Name: e.Name(), Path: filepath.Join(p, e.Name())})
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name < dirs[j].Name })
	parent := filepath.Dir(p)
	if parent == p || top {
		parent = ""
	}
	roots := []item{{Label: "个人文件夹", Path: home}, {Label: "桌面", Path: store.DesktopDir()}}
	if review != "" {
		roots = append([]item{{Label: library.ReviewDir, Path: review}}, roots...) // 新项目一般放这里
	}
	for _, v := range platform.Volumes() {
		roots = append(roots, item{Label: v.Name, Path: v.Path})
	}
	if within != "" {
		roots = []item{{Label: homeName, Path: within}}
		if review != "" {
			roots = append(roots, item{Label: library.ReviewDir, Path: review})
		}
	}
	// system：桌面这类系统文件夹不能用；movable：选它做共享文件夹时，有多少项会挪进"分享"，网页上先让用户确认
	system, movable := systemFolder(p), 0
	if top || review != "" && within != "" && realPath(p) == realPath(review) {
		system = "「" + library.ReviewDir + "」" // 里面放着各个项目，要另外建一个
	}
	if system == "" {
		movable = store.MovableCount(p)
	}
	writeJSON(w, map[string]any{"path": p, "parent": parent, "dirs": dirs, "roots": roots, "movable": movable, "system": system, "within": within})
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

func (pj *Project) apiRescan(w http.ResponseWriter, r *http.Request) {
	// 共享文件夹没打开时先重新打开（用户点“重试”会走这里，macOS 也会在这时弹出访问询问）
	if pj.getStore() == nil && pj.tryOpen() != nil {
		httpErr(w, errors.New(pj.shareError()), http.StatusBadRequest)
		return
	}
	pj.rescanNow()
	writeJSON(w, map[string]bool{"ok": true})
}

func (pj *Project) apiVersionAnswer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FP  string
		Yes bool
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	vs := pj.getVersions()
	if vs == nil {
		httpErr(w, pj.closed(), http.StatusBadRequest)
		return
	}
	if err := vs.Answer(body.FP, body.Yes); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	pj.noteListing()
	writeJSON(w, map[string]bool{"ok": true})
}

func (pj *Project) apiVersionMove(w http.ResponseWriter, r *http.Request) {
	var body struct{ FP, Group string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	vs := pj.getVersions()
	if vs == nil {
		httpErr(w, pj.closed(), http.StatusBadRequest)
		return
	}
	if err := vs.Move(body.FP, body.Group); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	pj.noteListing()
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

// apiToggle 改托盘里也有的两个开关：开机启动、静默运行。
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
	owner := r.URL.Query().Get("owner")
	type source struct {
		peer Peer
		name string // 对方列表里的文件名
	}
	var sources []source
	for _, p := range pj.peers() {
		if !p.Online {
			continue
		}
		for _, v := range p.Videos {
			if v.FP == fp && !v.Missing {
				if x := (source{p, v.Name}); p.ID == owner {
					sources = append([]source{x}, sources...)
				} else {
					sources = append(sources, x)
				}
				break
			}
		}
	}
	header := http.Header{}
	for _, h := range []string{"Range", "If-Range"} {
		if v := r.Header.Get(h); v != "" {
			header.Set(h, v)
		}
	}
	for _, x := range sources {
		resp, err := pj.peerDo(r.Context(), pj.app.stream, x.peer.ID, x.peer.Addr, "/peer/video/"+fp, header)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			resp.Body.Close() // 包括跳转：同事之间用不到，见 peerClient
			continue
		}
		defer resp.Body.Close()
		for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "Etag"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		// 类型按文件名给，不听对方的：对方说是网页的话，浏览器会照办，这个地址在 localhost 下，等于能调用本机接口
		w.Header().Set("Content-Type", cmp.Or(media.ContentType(x.name), "application/octet-stream"))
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
		httpErr(w, pj.closed(), http.StatusBadRequest)
		return
	}
	version := st.Version() // 先取版本，读取期间有新批注时下次轮询会再取，不能给旧内容标上新版本
	items, deleted := st.Annotations(r.URL.Query().Get("fp"), pj.app.me().ID)
	writeJSON(w, map[string]any{"items": items, "deleted": deleted, "version": version})
}

// checkContent 检查网页发来的批注内容。@ 的人去掉重复的和自己。
func checkContent(st *store.Store, c *store.Content, me string) error {
	if c.Frame < 0 || utf8.RuneCountInString(c.Text) > 5000 || len(c.Strokes) > 500 || len(c.Attachments) > 20 || len(c.Mentions) > 20 {
		return errors.New("一条批注最多 5000 字、画 500 笔、20 张图片、@ 20 个人，请删减一些")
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
			return errors.New("这张图片已经过期，请移除后重新添加")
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
	pj.news()
	writeJSON(w, map[string]string{"id": rec.ID})
}

func (pj *Project) apiCreate(w http.ResponseWriter, r *http.Request) {
	st := pj.getStore()
	if st == nil {
		httpErr(w, pj.closed(), http.StatusBadRequest)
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
		httpErr(w, pj.closed(), http.StatusBadRequest)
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
