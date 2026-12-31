package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"lanreview/internal/platform"
	"lanreview/internal/update"
)

// 自动更新：在后台检查、下载新版本，下载好后由用户点"立即更新"（网页或托盘）换上新版本。
// 新版本先找局域网里的同事要（他们更新过的话，安装包留在自己的缓存里），也查 GitHub。
// 不管从哪里拿到的，都要用内置公钥验过签名、对过哈希，只接受比自己新的版本。

const (
	updateInterval = 6 * time.Hour    // 多久查一次 GitHub
	updateRetry    = 10 * time.Minute // 查 GitHub 失败、或者某个来源下载失败后，多久再试
	urgeAgain      = 4 * time.Hour    // 弹窗提醒更新时点了"稍后"，多久再提醒
	pageGone       = 15 * time.Second // 这么久没有看得见的网页来问状态，就算网页没开着
	updateWatch    = 3 * time.Second  // 启动新版本以后看它这么久，没有马上结束才退出自己
	maxLost        = 2                // 安装包下好又不见了这么多次，就不再下了
)

// 新版本先只给管理员的电脑：发布出来时 GitHub 上标着“预发布”，LatestURL 查不到，同事的程序不知道有它。
// 管理员的电脑另外查一遍全部版本（fetchEarly），自己先用；没对大家发布以前，不告诉同事、也不给同事安装包（early）。
// 负责人说可以了，再把“预发布”去掉，大家就照常收到。

// updateKick 是一次检查的要求。
type updateKick struct {
	github bool // 也查 GitHub（不然只看同事那里有没有新版本）
	manual bool // 用户点的：不管之前的失败
}

type updater struct {
	uploads int // 正在接收的上传，和 applying 共用 mu
	cache   *update.Cache
	lan     *http.Client // 找同事要：直接连，不跟着跳转
	github  *http.Client // 从 GitHub 下载：先走代理，不行再直接连
	signal  chan struct{}

	mu       sync.Mutex
	pending  updateKick
	busy     string               // 正在做什么，界面上显示
	err      string               // 上次检查或下载失败的原因
	blocked  string               // 新版本下载好了，但不能原地替换的原因
	broken   string               // 换上后打不开、又换回来的版本，不再提醒用户更新到它
	public   string               // 对大家发布了的最新版本，还没查过时是空的
	checked  time.Time            // 上次查 GitHub 的时间
	next     time.Time            // 下次查 GitHub 的时间
	failed   map[string]time.Time // 来源（同事地址或 github）-> 上次失败的时间
	got      map[string]int       // 安装包（按哈希）-> 这次运行里下好过几次，见 lostLocked
	applying bool
	urgeAt   time.Time     // 这之前不弹窗提醒更新
	pageAt   time.Time     // 看得见的网页上次来问状态的时间
	asking   chan struct{} // 系统弹窗开着，关上时关掉
	dismiss  func()        // 收掉开着的系统弹窗

	ask     func(ctx context.Context, title, msg, ok, later string) bool // 系统弹窗，测试里换掉
	replace func(pkg string, args []string, watch time.Duration) error   // 换上新版本并启动，测试里换掉
}

func newUpdater(dataDir string) *updater {
	return &updater{
		cache:   update.OpenCache(filepath.Join(dataDir, "updates"), version),
		lan:     update.PeerClient(),
		github:  update.GitHubClient(func(u *url.URL) *url.URL { return platform.SystemProxy().For(u) }),
		signal:  make(chan struct{}, 1),
		failed:  map[string]time.Time{},
		got:     map[string]int{},
		pageAt:  time.Now(), // 刚启动，网页可能正在打开
		ask:     platform.Ask,
		replace: update.Replace,
	}
}

// kick 要求检查一次。已经有一次在排队时合并成一次。
func (u *updater) kick(k updateKick) {
	u.mu.Lock()
	u.pending.github = u.pending.github || k.github
	u.pending.manual = u.pending.manual || k.manual
	u.mu.Unlock()
	select {
	case u.signal <- struct{}{}:
	default:
	}
}

// known 是知道的最新版本：正在运行的，或者缓存里更新的。
func (u *updater) known() string {
	if v := u.cache.Version(); update.Newer(v, version) {
		return v
	}
	return version
}

// wanted 判断某个版本的清单要不要放进缓存：比知道的版本新；或者正好是正在运行的版本、缓存里还没有，
// 这样手动装了最新版的电脑也会把安装包下载下来，提供给同事。
func (u *updater) wanted(v string) bool {
	return update.Newer(v, u.known()) || v == version && u.cache.Version() == ""
}

// unfinished 是缓存的版本里还要下载的安装包（系统名），本机系统的排在前面。
func (u *updater) unfinished() []string {
	_, m := u.cache.Manifest()
	if m == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []string
	for goos, f := range m.Files {
		if _, _, have := u.cache.Path(goos); have || u.lostLocked(f) {
			continue
		}
		if goos == runtime.GOOS {
			out = slices.Insert(out, 0, goos)
		} else {
			out = append(out, goos)
		}
	}
	return out
}

// lostLocked 判断一个现在没有的安装包，是不是下好以后又不见了两次。多半是被杀毒软件删的，不再接着下，
// 不然每分钟都要重下一遍，没完没了。
func (u *updater) lostLocked(f update.File) bool { return u.got[f.SHA256] >= maxLost }

// ready 判断新版本的安装包是否已经下载好，可以换上。
func (u *updater) ready() (string, bool) {
	v := u.cache.Version()
	_, _, ok := u.cache.Path(runtime.GOOS)
	return v, ok && update.Newer(v, version)
}

func (u *updater) setBusy(s string) {
	u.mu.Lock()
	u.busy = s
	u.mu.Unlock()
}

func (u *updater) setErr(s string) {
	u.mu.Lock()
	u.err = s
	u.mu.Unlock()
}

// skip 判断某个来源最近是否失败过。用户手动点的检查不管这个。
func (u *updater) skip(src string, manual bool) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return !manual && time.Since(u.failed[src]) < updateRetry
}

// fail 记下某个来源失败了，10 分钟内不再找它。name 是写日志用的名字。
func (u *updater) fail(src, name string, err error) {
	u.mu.Lock()
	u.failed[src] = time.Now()
	u.mu.Unlock()
	log.Printf("更新：从 %s 获取失败：%v", name, err)
}

// updateState 是给网页和托盘看的更新状态。
type updateState struct {
	Supported bool   `json:"supported"`          // 开发版不检查更新
	Latest    string `json:"latest,omitempty"`   // 比当前新的版本
	Ready     bool   `json:"ready"`              // 新版本已经下载好
	Busy      string `json:"busy,omitempty"`     // 正在做什么
	Error     string `json:"error,omitempty"`    // 上次失败的原因
	Blocked   string `json:"blocked,omitempty"`  // 不能原地替换的原因
	Download  string `json:"download,omitempty"` // 不能原地替换时，手动下载新版本的地址
	Checked   int64  `json:"checked,omitempty"`  // 上次查 GitHub 的时间
	Applying  bool   `json:"applying,omitempty"` // 正在换新版本、重启
	// 更新说明，新的在前。有新版本时只列比正在运行的新的，就是更新会跳过的那几版；没有时是这一版和之前的
	Notes []update.Notes `json:"notes,omitempty"`
	// 在线的同事里有人换了新的互通版本（protocol），这台的新版本也下载好了：更新后才能继续和他同步。
	// 只是同步停着，程序照样能用
	Must bool `json:"must,omitempty"`
	// 新版本还没有对大家发布，只有管理员的电脑收得到
	Early bool `json:"early,omitempty"`
	// 局域网里有人已经在用更新的版本，这台的新版本也下载好了：除了提示条，再弹窗提醒，见 remindUpdate
	Urge bool     `json:"urge,omitempty"`
	By   []string `json:"by,omitempty"` // 已经更新的人
}

func (a *App) updateState() updateState {
	u := a.upd
	latest, ready := u.ready()
	early := a.early()
	by, must := a.updatedPeers()
	u.mu.Lock()
	defer u.mu.Unlock()
	s := updateState{
		Supported: update.Valid(version), Ready: ready, Busy: u.busy, Error: u.err,
		Applying: u.applying,
	}
	if update.Newer(latest, version) {
		s.Latest, s.Early = latest, early
	}
	_, m := u.cache.Manifest()
	if m != nil {
		for _, n := range m.Notes {
			if s.Latest == "" || update.Newer(n.Version, version) {
				s.Notes = append(s.Notes, n)
			}
		}
	}
	if !u.checked.IsZero() {
		s.Checked = u.checked.UnixMilli()
	}
	if !ready {
		if s.Latest != "" && m != nil && u.lostLocked(m.Files[runtime.GOOS]) {
			s.Error = fmt.Sprintf("新版本 %s 的安装包刚下载好就不见了，可能被杀毒软件删除。请把“资产与审片”加入信任，再点“检查”；也可以到 GitHub 手动下载", latest)
		}
		return s
	}
	if u.blocked != "" {
		s.Blocked = u.blocked
		if _, f, ok := u.cache.Path(runtime.GOOS); ok {
			s.Download = "/download/" + f.Name
		}
	}
	s.By, s.Must = by, must
	s.Urge = (must || len(by) > 0) && !u.applying && u.broken != latest && time.Now().After(u.urgeAt)
	return s
}

// updatedPeers 是在用比这台更新的版本的人，这次运行见过就算，下线了也算。
// must 表示在线的人里有互通版本比这台新的，这台不更新就没法和他同步。
func (a *App) updatedPeers() (names []string, must bool) {
	me := a.me().ID
	for _, p := range a.peers.Snapshot() {
		if p.ID == me {
			continue
		}
		must = must || p.Online && p.Proto > protocol
		if p.Name != "" && update.Newer(p.Version, version) && !slices.Contains(names, p.Name) {
			names = append(names, p.Name)
		}
	}
	return names, must
}

// urgeLater：用户点了"稍后"，过一阵再弹窗提醒。
func (u *updater) urgeLater() {
	u.mu.Lock()
	u.urgeAt = time.Now().Add(urgeAgain)
	u.mu.Unlock()
}

// pageVisible 记下有一个看得见的网页开着，提醒由网页来弹，开着的系统弹窗就收掉。
func (u *updater) pageVisible() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.pageAt = time.Now()
	if u.asking != nil {
		u.dismiss()
	}
}

// closeAsk 收掉开着的系统弹窗，退出程序之前调用：Mac 上程序退出后它不会自己消失。
func (u *updater) closeAsk() {
	u.mu.Lock()
	done, dismiss := u.asking, u.dismiss
	u.mu.Unlock()
	if done == nil {
		return
	}
	dismiss()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

// remindUpdate 定时看要不要提醒更新。网页开着时由网页弹窗；没开着、或者被挡住时，用系统弹窗。
func (a *App) remindUpdate() {
	u, s := a.upd, a.updateState()
	u.mu.Lock()
	if !s.Urge || u.asking != nil || time.Since(u.pageAt) <= pageGone {
		u.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	u.asking, u.dismiss = done, cancel
	u.mu.Unlock()
	go func() {
		defer cancel()
		who := "有同事" // 还没起名的说不出是谁
		if len(s.By) > 0 {
			who = s.By[0]
		}
		if len(s.By) > 1 {
			who = fmt.Sprintf("%s等 %d 人", who, len(s.By))
		}
		msg := fmt.Sprintf("%s已经更新了，你这台还是 %s。\n", who, version)
		if s.Must {
			msg = fmt.Sprintf("%s用的是新版本，更新后才能继续和同事同步。先不更新也能用，只是看不到同事的新内容。\n", who)
		}
		yes := "更新"
		if s.Blocked != "" {
			msg += "这台不能自动换上新版本，打开界面看看怎么办。"
			yes = "打开"
		} else {
			msg += "新版本已经下载好，更新时程序会重启几秒钟。"
		}
		log.Printf("更新：弹窗提醒更新到 %s", s.Latest)
		do := u.ask(ctx, "“资产与审片”有新版本 "+s.Latest, msg, yes, "稍后")
		if ctx.Err() == nil {
			u.urgeLater() // 点了"更新"也算：没换成的话，不要马上又弹
		}
		u.mu.Lock()
		u.asking = nil
		u.mu.Unlock()
		close(done)
		switch {
		case do && s.Blocked != "":
			openBrowser(fmt.Sprintf("http://localhost:%d/", a.port))
		case do:
			a.applyUpdateFromTray()
		}
	}()
}

// updateLoop 处理检查要求，并且每隔一段时间查一次 GitHub。开发版不检查。
func (a *App) updateLoop() {
	if !update.Valid(version) {
		return
	}
	// 第一次打开、还没问过系统权限时先不联网：代理设在局域网里的话，一连过去系统就会弹出询问
	<-a.perms.asked
	// 等程序稳定下来、开机时网络连上，再清理上次更新留下的旧版本、开始检查
	time.Sleep(5 * time.Second)
	update.Cleanup()
	a.upd.verify()
	a.upd.kick(updateKick{github: true})
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-a.upd.signal:
		case <-tick.C:
			a.upd.mu.Lock()
			due := time.Now().After(a.upd.next)
			a.upd.mu.Unlock()
			switch {
			case due:
				a.upd.kick(updateKick{github: true})
			case len(a.upd.unfinished()) > 0:
				a.upd.kick(updateKick{}) // 安装包还没下载全，接着下
			}
			continue
		}
		a.upd.mu.Lock()
		k := a.upd.pending
		a.upd.pending = updateKick{}
		a.upd.mu.Unlock()
		a.checkUpdate(k)
	}
}

// checkUpdate 找新版本的清单，然后下载安装包。只在 updateLoop 里调用，不会同时有两个在跑。
func (a *App) checkUpdate(k updateKick) {
	u := a.upd
	if k.manual {
		u.startOver()
	}
	_, wasReady := u.ready()
	defer func() {
		u.setBusy("")
		v, ok := u.ready()
		blocked := ""
		if ok {
			if err := update.CanInstall(); err != nil {
				blocked = err.Error()
			}
		}
		u.mu.Lock()
		if u.broken == "" || u.broken != v { // 打不开的那个版本，原因已经写在 blocked 里
			u.blocked = blocked
		}
		u.mu.Unlock()
		if ok && !wasReady {
			log.Printf("更新：新版本 %s 已经下载好，等用户点更新", v)
			a.changed() // 托盘显示"更新到"
		}
	}()

	// 1. 同事那里有更新的版本（或者自己缓存里还没有的当前版本）：从缓存版本最新的那位开始问
	for _, p := range a.updatePeers("") {
		if !u.wanted(p.Update) {
			break
		}
		if u.skip(p.Addr, k.manual) {
			continue
		}
		name := callPeer(p)
		u.setBusy("正在从 " + name + " 获取新版本信息")
		if _, err := a.fetchManifest(u.lan, "http://"+p.Addr+"/peer/update", name); err != nil {
			u.fail(p.Addr, name, err)
		}
	}
	// 2. GitHub
	if k.github {
		u.setBusy("正在检查新版本")
		public, err := a.fetchManifest(u.github, update.LatestURL(), "GitHub")
		now := time.Now()
		u.mu.Lock()
		u.checked = now
		if err == nil {
			u.public = public
		}
		if err != nil {
			u.next = now.Add(updateRetry)
			if update.Offline(err) {
				u.err = "连不上 GitHub，没能检查新版本；局域网里的同事有新版本时，仍会自动从他那里获取"
			} else {
				u.err = "检查新版本失败：" + sourceError("GitHub", err)
			}
		} else {
			u.next = now.Add(updateInterval)
			u.err = ""
		}
		u.mu.Unlock()
		if err != nil {
			log.Printf("更新：检查 GitHub 失败：%v", err)
		} else if a.isLibraryAdmin() {
			if err := a.fetchEarly(public); err != nil {
				log.Printf("更新：没能查到还没发布给同事的版本：%v", err)
				u.mu.Lock()
				u.next = now.Add(updateRetry)
				u.err = "没能查到只给你测试的新版本：" + sourceError("GitHub", err)
				u.mu.Unlock()
			}
		}
	}
	// 3. 下载安装包
	a.fetchPackages(k.manual)
}

// startOver：用户点了"检查"，之前因为安装包不见了、新版本打不开而停下的，都从头再来，已经下载好的也重新核对。
func (u *updater) startOver() {
	u.mu.Lock()
	clear(u.got)
	u.broken = ""
	u.mu.Unlock()
	u.verify()
}

// verify 核对下载好的安装包，坏了的删掉，接着就会重新下载。
func (u *updater) verify() {
	for _, name := range u.cache.Check() {
		log.Printf("更新：安装包 %s 损坏了，重新下载", name)
	}
}

// callPeer 是界面上和日志里对一个同事的叫法，还没起名的叫“同事”。
func callPeer(p Device) string { return cmp.Or(p.Name, "同事") }

// sourceError 把没从 name 那里拿到东西的原因说给用户听。网址和英文的报错只写进日志。
func sourceError(name string, err error) string {
	var status update.StatusError
	switch {
	case errors.Is(err, update.ErrVanished):
		return "刚下载好的文件不见了，可能被杀毒软件删除"
	case errors.As(err, &status):
		return fmt.Sprintf("%s 返回 %d", name, int(status))
	case update.Offline(err):
		return "连不上 " + name
	}
	return explain(err).Error()
}

// updatePeers 是在线、缓存的版本不比自己旧的同事，缓存版本新的在前。exact 不为空时只要缓存的正好是这个版本的。
func (a *App) updatePeers(exact string) []Device {
	var out []Device
	for _, p := range a.peers.Snapshot() {
		usable := update.Valid(p.Update) && !update.Newer(version, p.Update)
		if p.Online && p.ID != a.me().ID && usable && (exact == "" || p.Update == exact) {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(x, y Device) int {
		switch {
		case update.Newer(x.Update, y.Update):
			return -1
		case update.Newer(y.Update, x.Update):
			return 1
		}
		return 0
	})
	return out
}

// fetchEarly 在管理员的电脑上看看有没有比 public 新、还没对大家发布的版本。
func (a *App) fetchEarly(public string) error {
	u := a.upd
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	data, err := update.Get(ctx, u.github, update.AllURL(), 4<<20)
	if err == nil {
		v := update.Newest(data)
		if v == "" {
			return errors.New("版本列表读不出来")
		}
		if !update.Newer(v, public) || !u.wanted(v) {
			return nil
		}
		_, err = a.fetchManifest(u.github, update.FileURL(v, "update.json"), "GitHub（还没对大家发布）")
	}
	return err
}

// early：缓存里的版本还没有对大家发布。只有管理员的电脑会有这样的版本；还没查过 GitHub、说不准时也算，先不往外说。
func (a *App) early() bool {
	if !a.isLibraryAdmin() {
		return false
	}
	v := a.upd.cache.Version()
	a.upd.mu.Lock()
	defer a.upd.mu.Unlock()
	return v != "" && (a.upd.public == "" || update.Newer(v, a.upd.public))
}

// offered 是可以给同事的版本，没有时是空的。
func (a *App) offered() string {
	if a.early() {
		return ""
	}
	return a.upd.cache.Complete()
}

// fetchManifest 读取一份更新清单，返回是哪个版本。验过签名、比知道的版本新，就放进缓存。
func (a *App) fetchManifest(client *http.Client, url, from string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // 代理走不通时还要再直接连一次，时间要够
	defer cancel()
	raw, err := update.Get(ctx, client, url, 64<<10)
	if err != nil {
		return "", err
	}
	m, err := update.Parse(raw)
	if err != nil {
		return "", err
	}
	if !a.upd.wanted(m.Version) {
		return m.Version, nil
	}
	if err := a.upd.cache.Put(raw, m); err != nil {
		return "", err
	}
	if update.Newer(m.Version, version) {
		log.Printf("更新：从 %s 得知新版本 %s", from, m.Version)
	} else {
		log.Printf("更新：从 %s 拿到正在运行的版本 %s 的清单，下载安装包给同事用", from, m.Version)
	}
	return m.Version, nil
}

// fetchPackages 下载缓存版本的安装包：先下本机系统的，再下另一个系统的，这样也能给用另一个系统的同事中转。
func (a *App) fetchPackages(manual bool) {
	u := a.upd
	_, m := u.cache.Manifest()
	for _, goos := range u.unfinished() {
		own := goos == runtime.GOOS && update.Newer(m.Version, version) // 只是给同事中转的，不在界面上显示进度和错误
		done, reason := a.fetchPackage(m, goos, own, manual)
		switch {
		case !own:
		case done:
			u.setErr("")
		default:
			if reason != "" {
				u.setErr(fmt.Sprintf("新版本 %s 下载失败：%s", m.Version, reason))
			}
			return
		}
	}
}

// fetchPackage 下载一个安装包，来源先找缓存了同一个版本的同事，再找 GitHub。
// 没下成时 reason 是给用户看的原因；来源最近都失败过、这次一个都没试时是空的。
func (a *App) fetchPackage(m *update.Manifest, goos string, own, manual bool) (done bool, reason string) {
	u, f := a.upd, m.Files[goos]
	for _, src := range a.packageSources(m.Version, f.Name) {
		if u.skip(src.key, manual) {
			continue
		}
		if own {
			u.setBusy(fmt.Sprintf("正在从 %s 下载新版本 %s", src.name, m.Version))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		err := u.cache.Download(ctx, src.client, src.url, goos)
		cancel()
		vanished := errors.Is(err, update.ErrVanished)
		if err == nil || vanished {
			u.mu.Lock()
			u.got[f.SHA256]++
			n := u.got[f.SHA256]
			u.mu.Unlock()
			if n > 1 {
				log.Printf("更新：%s 上次下载好以后又不见了，可能被杀毒软件删除，这是第 %d 次下载", f.Name, n)
			}
		}
		if err == nil {
			log.Printf("更新：已从 %s 下载 %s %s", src.name, m.Version, f.Name)
			return true, ""
		}
		if vanished { // 不是来源的问题，换一个来源也一样，过一会儿再试
			log.Printf("更新：%s：%v", f.Name, err)
			return false, sourceError(src.name, err)
		}
		reason = sourceError(src.name, err)
		u.fail(src.key, src.name, err)
	}
	return false, reason
}

type packageSource struct {
	key, name, url string
	client         *http.Client
}

func (a *App) packageSources(ver, name string) []packageSource {
	var out []packageSource
	for _, p := range a.updatePeers(ver) {
		out = append(out, packageSource{p.Addr, callPeer(p), "http://" + p.Addr + "/peer/update/" + name, a.upd.lan})
	}
	return append(out, packageSource{"github", "GitHub", update.FileURL(ver, name), a.upd.github})
}

// applyUpdate 换上已经下载好的新版本，启动新程序，看它没有马上结束，再退出自己。
// 要等几秒钟才有结果。没换成时这台照常能用，返回的错误直接给用户看。
func (a *App) applyUpdate() error {
	u := a.upd
	_, m := u.cache.Manifest()
	path, f, ok := u.cache.Path(runtime.GOOS)
	if m == nil || !ok || !update.Newer(m.Version, version) {
		return errors.New("新版本还没下载好")
	}
	u.mu.Lock()
	if u.applying {
		u.mu.Unlock()
		return errors.New("正在更新")
	}
	if u.uploads > 0 {
		u.mu.Unlock()
		return errors.New("还有文件正在上传，请等上传完成后再更新")
	}
	u.applying = true
	u.mu.Unlock()
	if err := a.installUpdate(m.Version, path, f); err != nil {
		u.mu.Lock()
		u.applying = false
		u.mu.Unlock()
		log.Printf("更新到 %s 失败：%v", m.Version, err)
		a.changed() // 不能再点的话，托盘里的"更新到"要收起来
		return err
	}
	log.Printf("已换上新版本 %s，重启中", m.Version)
	go func() {
		time.Sleep(300 * time.Millisecond) // 先让网页收到回应
		a.quit()
	}()
	return nil
}

// installUpdate 核对安装包，换上新版本并启动它。
func (a *App) installUpdate(ver, path string, f update.File) error {
	u := a.upd
	// 平时只比较大小，换上之前要核对内容：断电会留下坏文件，缓存里的文件也可能被动过
	switch err := update.VerifyFile(path, f); {
	case errors.Is(err, update.ErrDamaged), errors.Is(err, fs.ErrNotExist):
		log.Printf("更新：安装包 %s 不能用：%v", f.Name, err)
		if errors.Is(err, update.ErrDamaged) {
			os.Remove(path)
		}
		u.kick(updateKick{manual: true})
		return errors.New("安装包损坏了，正在重新下载，好了再点一次更新")
	case err != nil:
		log.Printf("更新：读不出安装包 %s：%v", f.Name, err)
		return errors.New("安装包读不出来，可能正被杀毒软件检查，过一会儿再点一次更新")
	}
	// 新程序会等这个进程退出、让出端口后再启动服务；不再打开浏览器，已经打开的网页会自己刷新
	args := []string{"-child", "-restart", "-no-browser", "-port", fmt.Sprint(a.port), "-data", a.dataDir}
	if !a.hasTray() {
		args = append(args, "-no-tray")
	}
	switch err := u.replace(path, args, updateWatch); {
	case errors.Is(err, update.ErrBroken):
		u.setBroken(ver, "它在这台电脑上打不开，已经换回 "+version)
		return fmt.Errorf("新版本 %s 在这台电脑上打不开，已经换回 %s，照常能用", ver, version)
	case errors.Is(err, update.ErrStuck):
		u.setBroken(ver, "旧版本没能放回原来的位置，请先重新下载安装包装好，再退出程序")
		return fmt.Errorf("没有更新成，%s 也没能放回原来的位置。现在还能用，但退出后就打不开了：请先重新下载安装包装好，再退出程序。批注和设置都会保留", version)
	default:
		return err
	}
}

// setBroken 记下换不上的版本和原因，不再提醒用户更新到它。用户点"检查"、或者有了更新的版本时再试。
func (u *updater) setBroken(ver, why string) {
	u.mu.Lock()
	u.broken, u.blocked = ver, why
	u.mu.Unlock()
}

// applyUpdateFromTray 是托盘里点"更新到"：失败时弹框说明，托盘没有别的地方显示错误。
func (a *App) applyUpdateFromTray() {
	if err := a.applyUpdate(); err != nil {
		platform.ShowError("“资产与审片”更新失败", explain(err).Error())
	}
}

// ---- 局域网接口：把缓存里的新版本给同事 ----

func (a *App) peerUpdate(w http.ResponseWriter, r *http.Request) {
	raw, _ := a.upd.cache.Manifest()
	if raw == nil || a.early() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(raw)
}

func (a *App) peerUpdateFile(w http.ResponseWriter, r *http.Request) {
	path, ok := a.upd.cache.Files()[r.PathValue("name")]
	if !ok || a.early() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, path)
}

// ---- 本机接口 ----

func (a *App) apiUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if !update.Valid(version) {
		httpErr(w, errors.New("开发版不检查更新"), http.StatusBadRequest)
		return
	}
	a.upd.setBusy("正在检查新版本")
	a.upd.kick(updateKick{github: true, manual: true})
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) apiUpdateLater(w http.ResponseWriter, r *http.Request) {
	a.upd.urgeLater()
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) apiUpdateApply(w http.ResponseWriter, r *http.Request) {
	if err := a.applyUpdate(); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
