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
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"fyne.io/systray"
	"lanreview/internal/media"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

type Config struct {
	Nickname    string          `json:"nickname"`
	Projects    []ProjectConfig `json:"projects,omitempty"` // 参加的项目，见 project.go
	ManualPeers []string        `json:"manualPeers,omitempty"`
	SilentStart bool            `json:"silentStart,omitempty"` // 开机启动时不弹出浏览器
	Paused      bool            `json:"paused,omitempty"`      // 程序留在后台，但不分享、不同步
	PermsAsked  bool            `json:"permsAsked,omitempty"`  // 第一次打开时的系统权限已经问过，见 perms.go
}

// loadConfig 读配置，还没有时是空的。
func loadConfig(dataDir string) (Config, error) {
	var c Config
	data, err := os.ReadFile(filepath.Join(dataDir, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	return c, err
}

type App struct {
	dataDir  string
	port     int
	peers    *Peers
	sessions *sessions    // 发给同事的通行证，见 auth.go
	client   *http.Client // 访问其他电脑的小请求
	stream   *http.Client // 转发视频，不设总超时
	upd      *updater
	dl       *downloads // 从同事那里拿的文件，见 downloads.go
	perms    *perms     // 系统权限，见 perms.go

	mu       sync.Mutex
	id       *store.Identity
	cfg      Config
	projects []*Project // 正在用的项目，旧版未启用的项目仅保留在配置里
	revision string     // 项目版本号，见 rev()
	unread   int        // 上次告诉托盘的未读数
	onChange func()     // 设置变了时通知托盘刷新，有托盘时才有

	saveMu sync.Mutex // 改配置一次一个，见 editConfig
	projMu sync.Mutex // 添加、切换目录、移除项目一次一个
}

// directTransport 是默认的连接设置，但不走环境变量里设的代理：同事都在局域网里，代理连不到他们。
func directTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return t
}

func newApp(dataDir string, port int) (*App, error) {
	id, err := store.LoadIdentity(dataDir)
	if err != nil {
		return nil, err
	}
	a := &App{
		dataDir:  dataDir,
		port:     port,
		id:       id,
		revision: store.RandomHex(8),
		peers:    newPeers(),
		sessions: newSessions(),
		upd:      newUpdater(dataDir),
		client:   &http.Client{Timeout: 30 * time.Second, Transport: directTransport()},
		stream: &http.Client{Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
			ResponseHeaderTimeout: 10 * time.Second,
		}},
	}
	if a.cfg, err = loadConfig(dataDir); err != nil {
		return nil, err
	}
	a.perms = newPerms(a)
	a.dl = loadDownloads(dataDir, a.cfg.Projects)
	for _, c := range a.config().Projects {
		if c.LegacyOffline {
			continue
		}
		pj, err := a.load(c)
		if err != nil {
			log.Printf("项目「%s」加载失败：%v", c.Name, err)
			continue
		}
		if _, err := pj.openShare(c.ShareDir, false, nil); err != nil {
			log.Printf("打开共享文件夹失败：%v", err)
		}
		a.attach(pj)
	}
	return a, nil
}

// rescan 重新扫描共享文件夹，并把新出现的文件归入版本组。
func (pj *Project) rescan() {
	pj.shareMu.Lock()
	defer pj.shareMu.Unlock()
	pj.scanShare()
}

func (pj *Project) scanShare() {
	dir := pj.config().ShareDir
	if dir == "" || pj.getStore() == nil {
		return
	}
	pj.videos.Scan(dir)
	if vs, st := pj.getVersions(), pj.getStore(); vs != nil && st != nil {
		// 备份是同事的视频，不进自己的版本组
		own, _ := pj.getBackups().Split(pj.videos.List())
		vs.Update(own, st.AnnotatedFPs())
	}
}

// me 是这台电脑的身份。
func (a *App) me() *store.Identity {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.id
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
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := store.WriteFileAtomic(filepath.Join(a.dataDir, "config.json"), data); err != nil {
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

func (a *App) paused() bool { return a.config().Paused }

// setPaused 暂停或恢复服务。暂停时程序留在后台：不广播、不同步、不扫描，同事看到的是离线。
func (a *App) setPaused(on bool) error {
	if err := a.editConfig(func(c *Config) { c.Paused = on }); err != nil {
		return err
	}
	platform.SetKeepAwake(!on)
	if !on {
		for _, pj := range a.active() {
			go pj.rescan()
		}
		a.upd.kick(updateKick{github: true}) // 暂停期间没有检查更新，恢复时查一次
	}
	log.Printf("服务%s", map[bool]string{true: "已暂停", false: "已恢复"}[on])
	return nil
}

func (a *App) setSilentStart(on bool) error {
	return a.editConfig(func(c *Config) { c.SilentStart = on })
}

// autostartArgs 是开机启动时用的参数：不转到后台（由系统直接管理），并带上当前的端口和配置目录。
func (a *App) autostartArgs() []string {
	return []string{"-child", "-autostart", "-port", fmt.Sprint(a.port), "-data", a.dataDir}
}

func (a *App) setAutostart(on bool) error {
	err := platform.SetAutostart(on, a.autostartArgs())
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
	a.upd.closeAsk()
	if a.hasTray() {
		systray.Quit()
		return
	}
	os.Exit(0)
}

func (a *App) setNickname(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 20 {
		return errors.New("用户名不能为空，最多 20 个字")
	}
	return a.editConfig(func(c *Config) { c.Nickname = name })
}

// Windows 文件名不允许的字符
var reBadFileChars = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]`)

// renameVideo 修改视频名称；renameFiles 为真时，同时把本机的文件改名为"名称_v版本号"。
// 指纹只看文件内容，改名后批注照样对得上。返回改名失败的文件说明。
func (pj *Project) renameVideo(group, name string, renameFiles bool) ([]string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 || reBadFileChars.MatchString(name) || strings.HasSuffix(name, ".") {
		return nil, errors.New(`名称不能为空，不超过 100 个字，不能包含 \ / : * ? " < > |，也不能以句点结尾`)
	}
	vs := pj.getVersions()
	if vs == nil {
		return nil, errors.New("共享文件夹打不开")
	}
	members, err := vs.Members(group)
	if err != nil {
		return nil, err
	}
	var failed []string
	if renameFiles {
		for _, m := range members {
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
			}
		}
	}
	if err := vs.SetName(group, name); err != nil {
		return nil, err
	}
	pj.rescan()
	return failed, nil
}

// fixVersionName 把自己视频的文件名里偏小的版本号改成程序编的号，比如 X_v02.mp4 → X_v06.mp4
// （版本号规则见 media 的 numberedVersions）。指纹不变，批注不受影响。返回改好的文件名。
func (pj *Project) fixVersionName(fp string) (string, error) {
	vs := pj.getVersions()
	if vs == nil {
		return "", errors.New("共享文件夹打不开")
	}
	ver, err := vs.VersionOf(fp)
	if err != nil {
		return "", err
	}
	v := pj.videos.Get(fp)
	if v == nil {
		return "", errors.New("这个版本的文件已经不在了")
	}
	ext := filepath.Ext(v.Path())
	name := media.WithVersion(strings.TrimSuffix(filepath.Base(v.Path()), ext), ver) + ext
	target := filepath.Join(filepath.Dir(v.Path()), name)
	if target == v.Path() {
		return name, nil
	}
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("同一个文件夹里已经有 %s", name)
	}
	if err := os.Rename(v.Path(), target); err != nil {
		log.Printf("改名失败 %s -> %s：%v", v.Path(), target, err)
		return "", errors.New("改名失败，文件可能正在被使用（比如同事正在播放），稍后再试")
	}
	pj.rescan()
	return name, nil
}

func (a *App) start() {
	go func() {
		<-a.perms.asked // 一碰局域网系统就会询问，等用户在引导页上点了"允许"再开始
		go a.discoveryLoop()
		go a.manualLoop()
		go a.subnetScanLoop()
		go a.permLoop()
	}()
	go a.syncLoop()
	go a.updateLoop()
	go a.downloadLoop()
	go func() {
		for i := 0; ; i++ {
			time.Sleep(5 * time.Second)
			a.checkInbox() // 未读数变了就刷新托盘
			a.remindUpdate()
			for _, pj := range a.active() {
				pj.tick(i, a.paused())
			}
		}
	}()
}

// tick 是每个项目每 5 秒做一次的事，i 是第几次。
func (pj *Project) tick(i int, paused bool) {
	// 共享文件夹打不开时（比如还没允许访问桌面）每 15 秒重试，允许后不用重启就能恢复
	if dir := pj.config().ShareDir; dir != "" && pj.getStore() == nil && i%3 == 0 {
		if _, err := pj.openShare(dir, false, nil); err == nil {
			log.Printf("共享文件夹已恢复：%s", dir)
		}
	}
	if i%12 == 0 {
		pj.members.save()
	}
	if paused {
		return
	}
	pj.rescan()
	pj.autoBackup()
	// 清理被删批注的图片要把图片文件夹整个读一遍，一分钟一次就够了
	if st := pj.getStore(); st != nil && i%12 == 0 {
		st.GC()
	}
}

// lanAddrs 是本机在局域网里的地址，告诉同事用。
func (a *App) lanAddrs() []string {
	var out []string
	for _, ifi := range lanInterfaces() {
		for _, ip := range lanIPv4(ifi) {
			out = append(out, ip.String())
		}
	}
	return out
}
