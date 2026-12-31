package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"fyne.io/systray"
	"lanreview/internal/media"
	"lanreview/internal/store"
)

type Config struct {
	Nickname    string          `json:"nickname"`
	Projects    []ProjectConfig `json:"projects,omitempty"` // 参加的项目，见 project.go
	ManualPeers []string        `json:"manualPeers,omitempty"`
	SilentStart bool            `json:"silentStart,omitempty"` // 开机启动时不弹出浏览器
	StartupSet  bool            `json:"startupSet,omitempty"`  // 已经替用户打开过开机启动、静默运行，见 setup.go
	PermsAsked  bool            `json:"permsAsked,omitempty"`  // 第一次打开时的系统权限已经问过，见 perms.go
	Webhook     string          `json:"webhook,omitempty"`     // 资产库的群通知，只有管理员的电脑用，见 library_admin.go
	LibraryDir  string          `json:"libraryDir,omitempty"`  // 「资产库」文件夹在哪，见 library_folder.go
}

// loadConfig 读配置，还没有时是空的。坏了就用上一份，上一份也不行就从头开始，notice 是要告诉用户的话。
func loadConfig(dataDir string) (c Config, notice string, err error) {
	restored, err := store.LoadKept(filepath.Join(dataDir, "config.json"), func(data []byte) error {
		c = Config{}
		return json.Unmarshal(data, &c)
	})
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Config{}, "", nil
	case errors.Is(err, store.ErrDamaged):
		return Config{}, "设置的记录坏了，只能从头设置：用原来的加入码和共享文件夹重新加入项目就行，批注和文件都在共享文件夹里，没有丢。", nil
	case err != nil:
		return Config{}, "", err
	case restored:
		notice = "设置的记录坏了，已经换成上一次保存的。最近加入、退出的项目和改过的设置，请看一眼对不对。"
	}
	return c, notice, nil
}

type App struct {
	dataDir   string
	port      int
	homeAt    string    // 启动参数里指定的「资产库」文件夹
	links     linkBook  // 短链接，只有管理员的电脑记，见 links.go
	bugs      bugs      // 提的 bug，见 bug.go
	sights    sights    // 认过的图，见 sight.go
	describer describer // 看图写标签，见 describe.go
	about     aboutBook // 大家用的什么电脑，只有管理员的电脑记，见 about.go
	peers     *Peers
	sessions  *sessions    // 发给同事的通行证，见 auth.go
	client    *http.Client // 访问其他电脑的小请求
	stream    *http.Client // 转发视频、传图片，不设总超时
	radio     *radio       // 组播，见 discovery.go
	nets      netCache     // 本机的网卡
	look      lookout      // 有人在"选择项目"窗口里找附近的项目
	live      atomic.Bool  // 后台的循环开始跑了。测试里不跑，由测试一步步调用
	upd       *updater
	dl        *downloads    // 从同事那里拿的文件，见 backup_jobs.go
	lib       *assetLib     // 资产库，见 library.go
	libPush   *libPusher    // 资产库的通知，见 library_names.go
	rater     *rater        // 评分，见 rating.go
	sitePort  atomic.Int32  // 只读网页开在哪个端口，没开是 0
	perms     *perms        // 系统权限，见 perms.go
	push      pusher        // 系统通知，见 notify_push.go
	notice    notice        // 要告诉用户的话，和哪个项目都没关系的
	reading   chan struct{} // 正在读硬盘查文件的项目占着，见 turn

	mu        sync.Mutex
	viewing   string // 网页正在看的项目
	id        *store.Identity
	cfg       Config
	projects  []*Project // 正在用的项目
	revision  string     // 项目版本号，见 rev()
	unread    int        // 上次告诉托盘的未读数
	libUnread int        // 上次看到的资产库新通知，见 checkInbox
	onChange  func()     // 设置变了时通知托盘刷新，有托盘时才有

	saveMu sync.Mutex // 改配置一次一个，见 editConfig
	projMu sync.Mutex // 添加、切换目录、移除项目一次一个
}

// directTransport 是访问同事用的连接设置：不走环境变量里设的代理，同事都在局域网里，代理连不到他们；3 秒连不上就算了。
func directTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = (&net.Dialer{Timeout: dialTimeout}).DialContext
	return t
}

// peerClient 是访问同事用的客户端，所有访问 /peer/ 的都要用它建。不跟随跳转：同事之间本来就用不到，
// 跟着走的话，陌生电脑回一句"请改去 localhost"，就能让程序去按自己本机的按钮。跳转的回应原样返回，调用的地方当失败处理。
// timeout 是整个请求最多多久，0 是不限。
func peerClient(t http.RoundTripper, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: t, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// newApp 读好身份和配置。只读配置文件夹里的几个小文件，很快；共享文件夹在 start 以后由后台打开。
func newApp(dataDir string, port int) (*App, error) {
	id, renewed, err := store.LoadIdentity(dataDir)
	if err != nil {
		return nil, err
	}
	cfg, restored, err := loadConfig(dataDir)
	if err != nil {
		return nil, err
	}
	long := directTransport()
	long.ResponseHeaderTimeout = 10 * time.Second
	a := &App{
		dataDir:   dataDir,
		port:      port,
		id:        id,
		cfg:       cfg,
		revision:  store.RandomHex(8),
		reading:   make(chan struct{}, 1),
		peers:     newPeers(),
		sessions:  newSessions(),
		upd:       newUpdater(dataDir),
		client:    peerClient(directTransport(), 30*time.Second),
		describer: newDescriber(),
		stream:    peerClient(long, 0),
		radio:     newRadio(),
		lib:       newAssetLib(),
		libPush:   newLibPusher(dataDir),
		rater:     &rater{phones: newPhoneBook(dataDir)},
	}
	a.notice.add(renewed)
	a.notice.add(restored)
	a.perms = newPerms(a)
	a.dl = loadDownloads(dataDir, a.cfg.Projects)
	for _, c := range a.config().Projects {
		pj, err := a.load(c)
		if err != nil {
			log.Printf("项目「%s」加载失败：%v", c.Name, err)
			continue
		}
		a.attach(pj)
	}
	return a, nil
}

// me 是这台电脑的身份。
func (a *App) me() *store.Identity {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.id
}

// viewed 是用户正在网页上看的项目，没有打开网页时是 nil。
func (a *App) viewed() *Project {
	a.mu.Lock()
	id := a.viewing
	a.mu.Unlock()
	return a.project(id)
}

func (a *App) config() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// editConfig 改配置并存下来。后台同步也会改（项目名称），所以一次只让一个改，免得互相盖掉。
func (a *App) editConfig(f func(c *Config)) error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	c := a.config()
	c.Projects = slices.Clone(c.Projects) // 别处可能正拿着旧的在读
	f(&c)
	if err := store.SaveJSON(filepath.Join(a.dataDir, "config.json"), c); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg = c
	a.mu.Unlock()
	a.changed()
	return nil
}

func (a *App) setOnChange(f func()) {
	a.mu.Lock()
	a.onChange = f
	a.mu.Unlock()
}

func (a *App) changed() {
	a.mu.Lock()
	f := a.onChange
	a.mu.Unlock()
	if f != nil {
		go f()
	}
}

func (a *App) setSilentStart(on bool) error {
	return a.editConfig(func(c *Config) { c.SilentStart = on })
}

// autostartArgs 是开机启动时用的参数：不转到后台（由系统直接管理），并带上当前的端口和配置目录。
func (a *App) autostartArgs() []string {
	return []string{"-child", "-autostart", "-port", fmt.Sprint(a.port), "-data", a.dataDir}
}

func (a *App) setAutostart(on bool) error {
	err := writeAutostart(on, a.autostartArgs())
	a.changed()
	return err
}

// hasTray 判断有没有显示托盘图标。
func (a *App) hasTray() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.onChange != nil
}

// quit 退出程序：有托盘时让托盘收尾，否则直接退出。
func (a *App) quit() {
	if a.hasTray() {
		a.upd.closeAsk()
		systray.Quit() // 退出前会调用 beforeExit，见 runTray
		return
	}
	a.beforeExit()
	os.Exit(0)
}

// beforeExit 是退出程序之前要收尾的事，不管从哪里退出都会走到。
func (a *App) beforeExit() {
	a.flush() // 备份记录隔两秒才写一次，还没写的先写下
	a.upd.closeAsk()
	a.goodbye()
	for _, pj := range a.active() {
		pj.members.save() // 平时一分钟存一次。刚见到的人和他的地址也要留下，重启以后靠它找回来
	}
}

func (a *App) setNickname(name string) error {
	name = store.CleanName(name, 200) // 从别处粘贴来的可能带着换行，同事那边也会去掉
	if name == "" || utf8.RuneCountInString(name) > store.MaxPersonName {
		return fmt.Errorf("用户名不能为空，最多 %d 个字", store.MaxPersonName)
	}
	return a.editConfig(func(c *Config) { c.Nickname = name })
}

// Windows 文件名不允许的字符
var reBadFileChars = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]`)

// renameVideo 修改视频名称；renameFiles 为真时，同时把本机的文件改名为"名称_v版本号"。
// 指纹只看文件内容，改名后批注照样对得上。返回改名失败的文件说明。
func (pj *Project) renameVideo(group, name string, renameFiles bool) ([]string, error) {
	name = strings.TrimSpace(name)
	// 句点开头的文件在 Mac 上是隐藏的，扫描时也会跳过，改完就从列表里消失了
	if name == "" || utf8.RuneCountInString(name) > 100 || reBadFileChars.MatchString(name) || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return nil, errors.New(`名称不能为空，不超过 100 个字，不能包含 \ / : * ? " < > |，也不能以句点开头或结尾`)
	}
	vs := pj.getVersions()
	if vs == nil {
		return nil, pj.closed()
	}
	if renameFiles && (pj.scanning() || !pj.videos.Now().Complete()) {
		return nil, errStillScan // 还没查到的版本不知道文件在哪，会漏改
	}
	members, err := vs.Members(group)
	if err != nil {
		return nil, err
	}
	// 先存名称，没存成的话文件也不动
	if err := vs.SetName(group, name); err != nil {
		return nil, err
	}
	var failed []string
	if renameFiles {
		// 从新到旧：程序编的号只会比文件名里的大，新的先改，旧的要用的名字就空出来了
		for _, m := range slices.Backward(members) {
			v := pj.videos.Get(m.FP)
			if v == nil {
				continue // 这个版本的文件已经不在了
			}
			target := filepath.Join(filepath.Dir(v.Path()), fmt.Sprintf("%s_v%02d%s", name, m.Version, filepath.Ext(v.Path())))
			if target == v.Path() {
				continue
			}
			// 目标已存在时只允许是同一个文件（大小写不敏感的磁盘上只改大小写）
			if st, err := os.Stat(target); err == nil {
				if cur, err := os.Stat(v.Path()); err != nil || !os.SameFile(st, cur) {
					failed = append(failed, fmt.Sprintf("%s：同一个文件夹里已经有 %s", v.Name, filepath.Base(target)))
					continue
				}
			}
			if err := os.Rename(v.Path(), target); err != nil {
				failed = append(failed, fmt.Sprintf("%s：改名失败，文件可能正在被使用（比如同事正在播放），稍后再试", v.Name))
				log.Printf("改名失败 %s -> %s：%v", v.Path(), target, err)
				continue
			}
			pj.videos.Written(target) // 刚导出就改名的，不用再等它“写完”，免得从列表里消失一阵
		}
	}
	pj.rescanNow()
	return failed, nil
}

// fixVersionName 把自己视频的文件名里偏小的版本号改成程序编的号，比如 X_v02.mp4 → X_v06.mp4
// （版本号规则见 media 的 numberedVersions）。指纹不变，批注不受影响。返回改好的文件名。
func (pj *Project) fixVersionName(fp string) (string, error) {
	vs := pj.getVersions()
	if vs == nil {
		return "", pj.closed()
	}
	ver, err := vs.VersionOf(fp)
	if err != nil {
		return "", err
	}
	v := pj.videos.Get(fp)
	if v == nil && pj.scanning() {
		return "", errStillScan
	}
	if v == nil || ver == 0 {
		return "", errors.New("这个版本的文件已经不在了")
	}
	ext := filepath.Ext(v.Path())
	name := media.WithVersion(strings.TrimSuffix(filepath.Base(v.Path()), ext), ver) + ext
	target := filepath.Join(filepath.Dir(v.Path()), name)
	if target == v.Path() {
		return name, nil
	}
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("同一个文件夹里已经有 %s，先给它改名再试", name)
	}
	if err := os.Rename(v.Path(), target); err != nil {
		log.Printf("改名失败 %s -> %s：%v", v.Path(), target, err)
		return "", errors.New("改名失败，文件可能正在被使用（比如同事正在播放），稍后再试")
	}
	pj.videos.Written(target)
	pj.rescanNow()
	return name, nil
}

func (a *App) start() {
	a.live.Store(true)
	go func() {
		<-a.perms.asked // 一碰局域网系统就会询问，等用户在引导页上点了"允许"再开始
		go a.discoveryLoop()
		go a.knownLoop()
		go a.subnetScanLoop()
		go a.permLoop()
	}()
	go a.syncLoop()
	go func() { // 关机、注销时系统叫程序退出，也要好好收尾
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		a.quit()
	}()
	go a.updateLoop()
	go func() {
		a.settleHome() // 共享文件夹还没打开、也没有在传东西，这时才能挪
		go a.downloadLoop()
		go a.libraryLoop()
		for i := 0; ; i++ {
			for _, pj := range a.active() {
				pj.tick(i) // 第一次就是打开共享文件夹
			}
			time.Sleep(5 * time.Second)
			a.checkInbox() // 未读数变了就刷新托盘
			notes := a.checkNotes()
			a.pushNotesAs(time.Now(), notes)
			a.pushGone(time.Now(), notes)
			a.pushLibraryNotes(time.Now(), notes)
			a.publishScores(time.Now())
			go a.retryBugs(time.Now())
			go func() { a.canDescribe(); a.tellAbout(time.Now()) }()
			a.remindUpdate()
		}
	}()
}
