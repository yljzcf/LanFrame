package main

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 项目：一个加入码就是一个项目（见 auth.go），各有自己的共享文件夹、批注、版本、备份、成员和提醒，互不相通。
// 一台电脑可以同时在几个项目里，都在后台保持在线和同步，网页上的标签页只切换看哪个。
// 退出不会删除共享目录。

// ProjectConfig 是配置里的一个项目。
type ProjectConfig struct {
	ID       string `json:"id"`   // 项目标记，由加入码算出来
	Name     string `json:"name"` // 项目名称，以共享文件夹里的项目信息为准，这里是上次见到的
	Code     string `json:"code"` // 加入码原文，给成员自己看，好告诉新来的人
	Key      string `json:"key"`  // 由加入码算出来的密钥，算一次要零点几秒，存下来
	ShareDir string `json:"shareDir"`
	// 挪进「资产库」文件夹，见 library_folder.go
	ToMove  bool     `json:"toMove,omitempty"`  // 还没挪，下次启动时挪
	OldDirs []string `json:"oldDirs,omitempty"` // 以前在哪，备份记录里写的是那时的位置
	// 自动备份，见 backup_auto.go。默认打开，所以只记用户关掉了的
	NoAutoBackup bool `json:"noAutoBackup,omitempty"`
	AutoBackupMB int  `json:"autoBackupMB,omitempty"` // 不超过这么大的才自动备份，没设时是 autoLimitMB
}

// Project 是正在用的一个项目。
type Project struct {
	// 和同事同步时用的，见 peers.go
	catalog catalog      // 发给同事的文件列表
	flights flights      // 正在从同事那里拿的批注记录和图片
	telling atomic.Bool  // 有新东西，马上要告诉同事，见 news
	scanned *store.Store // 对着哪个批注库把自己的文件整个查过一遍，见 scanning。由 mu 保护

	app     *App
	id      string
	key     []byte
	videos  *media.VideoLib
	members *members
	inbox   *inbox     // 提醒的已读状态，见 notify.go
	auto    *autoState // 自动备份，见 backup_auto.go
	usage   usage      // 占了多少空间，见 share_usage.go
	dropped *fpSet     // 自己删掉、确认不用恢复的文件，见 backup_gone.go
	pushed  *fpSet     // 弹过系统通知、说可以清理了的备份
	kept    *fpSet     // 原主人不要了、自己的备份要留着的文件，见 backup_gone.go
	opened  *fpSet     // 打开过的同事的文件，见 unopened.go

	notice     notice            // 要告诉用户的话
	preparing  int               // 还在列清单或检查副本的备份任务，由 app.projMu 保护
	rescanning atomic.Bool       // 已经排了一次后台扫描，见 rescanSoon
	working    atomic.Bool       // 定时的事还没做完，见 tick
	uploaded   map[string]string // 刚上传、扫描还没跟上的指纹和路径，由 shareMu 保护
	shareMu    sync.Mutex        // 打开、更换共享文件夹和扫描，一次只做一样
	mu         sync.Mutex
	store      *store.Store
	versions   *media.Versions
	backups    *media.Backups // 从同事那里拿来的视频，见 internal/media/backups.go
	sources    *sources       // “备份”里每个文件夹是谁的，见 backup_sources.go
	shareErr   string         // 共享文件夹打不开的原因。和 store 都是空的，表示还没打开完
}

// active 是正在用的项目，按添加的顺序。
func (a *App) active() []*Project {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.projects)
}

// project 按项目标记找正在用的项目，没有时返回 nil。
func (a *App) project(id string) *Project {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, pj := range a.projects {
		if pj.id == id {
			return pj
		}
	}
	return nil
}

// rev 是本机的项目版本号，加入、退出项目就变，同事看到变了就重新握手。
func (a *App) rev() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.revision
}

func (a *App) projectDir(id string) string { return filepath.Join(a.dataDir, "projects", id) }

// load 按配置建一个项目，共享文件夹还没打开。
func (a *App) load(c ProjectConfig) (*Project, error) {
	key, err := hex.DecodeString(c.Key)
	if err != nil || projectID(key) != c.ID {
		return nil, errors.New("配置里的项目密钥不对")
	}
	dir := a.projectDir(c.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Project{
		app: a, id: c.ID, key: key,
		videos: media.NewVideoLib(filepath.Join(dir, "media.json")), members: loadMembers(filepath.Join(dir, "people.json")), inbox: loadInbox(filepath.Join(dir, "inbox.json")), auto: loadAuto(a.autoPath(c.ID)),
		dropped: loadFPSet(filepath.Join(dir, "dropped.json"), "不用恢复的文件的记录"), kept: loadFPSet(filepath.Join(dir, "kept.json"), "留着的备份的记录"),
		opened: loadFPSet(filepath.Join(dir, "opened.json"), "打开过的文件的记录"),
		pushed: loadFPSet(filepath.Join(dir, "cleanable.json"), "通知过可以清理的备份的记录"),
	}, nil
}

// attach 让一个项目开始工作（分享、同步）。
func (a *App) attach(pj *Project) {
	a.mu.Lock()
	a.projects = append(a.projects, pj)
	a.revision = store.RandomHex(8)
	a.mu.Unlock()
	a.changed()
}

// detach 让一个项目停下。
func (a *App) detach(id string) {
	a.mu.Lock()
	a.projects = slices.DeleteFunc(slices.Clone(a.projects), func(pj *Project) bool { return pj.id == id })
	a.revision = store.RandomHex(8)
	a.mu.Unlock()
	a.changed()
}

func (c *Config) project(id string) *ProjectConfig {
	for i := range c.Projects {
		if c.Projects[i].ID == id {
			return &c.Projects[i]
		}
	}
	return nil
}

func (a *App) projectConfig(id string) (ProjectConfig, bool) {
	c := a.config()
	if p := c.project(id); p != nil {
		return *p, true
	}
	return ProjectConfig{}, false
}

func (pj *Project) config() ProjectConfig {
	c, _ := pj.app.projectConfig(pj.id)
	return c
}

func (pj *Project) editConfig(f func(c *ProjectConfig)) error {
	return pj.app.editConfig(func(c *Config) {
		if p := c.project(pj.id); p != nil {
			f(p)
		}
	})
}

func (pj *Project) getStore() *store.Store {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.store
}

func (pj *Project) getBackups() *media.Backups {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.backups
}

func (pj *Project) getVersions() *media.Versions {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.versions
}

// newInfo 给新项目写第一份项目信息，负责人先记成自己。
func (pj *Project) newInfo(st *store.Store) error {
	me, nick := pj.app.me(), pj.app.config().Nickname
	info := &store.ProjectInfo{
		Project: pj.id, Name: pj.config().Name, Lead: me.ID, LeadName: nick,
		Clock: 1, Time: time.Now().UnixMilli(), By: me.ID, ByName: nick,
	}
	if err := me.SignInfo(info); err != nil {
		return err
	}
	_, err := st.SetInfo(info)
	return err
}

// noteName 把项目信息里的名称记进配置，共享文件夹打不开时也知道叫什么。
func (pj *Project) noteName(st *store.Store) {
	if info := st.Info(); info != nil && info.Name != pj.config().Name {
		if err := pj.editConfig(func(c *ProjectConfig) { c.Name = info.Name }); err != nil {
			log.Printf("保存项目名称失败：%v", err)
		}
	}
}

// editInfo 只更改项目名，保留负责人，名称同步给所有成员。
func (pj *Project) editInfo(name string) error {
	st := pj.getStore()
	if st == nil {
		return pj.closed()
	}
	if err := store.CheckProjectName(name); err != nil {
		return err
	}
	old := st.Info()
	if old == nil {
		return errors.New("请等项目信息加载后重试")
	}
	if old.Name == name {
		return nil
	}
	me, nick := pj.app.me(), pj.app.config().Nickname
	info := &store.ProjectInfo{
		Project: pj.id, Name: name, Lead: old.Lead, LeadName: old.LeadName,
		Clock: old.Clock + 1, Time: time.Now().UnixMilli(), By: me.ID, ByName: nick,
	}
	if err := me.SignInfo(info); err != nil {
		return err
	}
	if _, err := st.SetInfo(info); err != nil {
		return err
	}
	pj.noteName(st)
	pj.news()
	return nil
}

// ---- 共享文件夹不能重叠 ----

// realPath 是去掉符号链接以后的路径。文件夹还没建时，用上一级的真实路径拼出来。
func realPath(dir string) string {
	dir = filepath.Clean(dir)
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		return p
	}
	if parent := filepath.Dir(dir); parent != dir {
		return filepath.Join(realPath(parent), filepath.Base(dir))
	}
	return dir
}

// inside 判断 child 是不是 parent 或者在它里面（不分大小写，Win 和 Mac 的磁盘默认都不分）。
func inside(parent, child string) bool {
	parent, child = strings.ToLower(parent), strings.ToLower(child)
	return child == parent || strings.HasPrefix(child, strings.TrimSuffix(parent, string(filepath.Separator))+string(filepath.Separator))
}

// systemFolder 判断一个文件夹是不是系统文件夹。选的路径和真实的路径都要看：桌面可能是个快捷链接，
// 指到移动硬盘上，只看真实路径认不出来，整个桌面就被挪走了。
func systemFolder(dir string) string {
	if label := store.SystemFolder(dir); label != "" {
		return label
	}
	return store.SystemFolder(realPath(dir))
}

// projectRoot 是审片项目只能放在哪里面：有资产库的，都在「资产库」文件夹里（用户定的）；还没有资产库的，放哪都行，是空的。
func (a *App) projectRoot() string {
	if !a.libraryOn() {
		return ""
	}
	return a.config().LibraryDir
}

// withinRoot 在用户给项目选文件夹时核对。以前就放在别处的（比如另一块硬盘上）照常能用，要换就得换进来。
func (a *App) withinRoot(dir string) error {
	if root := a.projectRoot(); root != "" && !inside(realPath(root), realPath(dir)) {
		return errors.New("项目的文件夹要放在「资产库」文件夹里面（" + root + "），请重新选")
	}
	return nil
}

// checkFolder 检查一个文件夹能不能给项目 id 用：一个文件夹只能给一个项目，也不能套在别的项目的文件夹里面或外面，
// 不然一个项目的人会看到另一个项目的文件。除了本机现有的项目，也认移除过的项目留下的记号。
// deep 为真时把里面整个走一遍，看有没有套着别的项目。
func (a *App) checkFolder(dir, id string, deep bool) error {
	real := realPath(dir)
	if label := systemFolder(dir); label != "" {
		return fmt.Errorf("请在%s内新建一个项目专用文件夹，避免共享其他文件", label)
	}
	for _, c := range a.config().Projects {
		if c.ID == id || c.ShareDir == "" {
			continue
		}
		if other := realPath(c.ShareDir); inside(other, real) || inside(real, other) {
			return fmt.Errorf("这个文件夹和项目「%s」的文件夹重叠了（%s），两个项目的文件夹要分开", c.Name, c.ShareDir)
		}
	}
	info, err := store.ReadProjectInfo(real)
	switch {
	case info != nil && info.Project != id:
		return &store.OtherProjectError{Name: info.Name}
	case err != nil && !errors.Is(err, store.ErrDamaged):
		return err
	case info == nil: // 没有，或者坏了：看里面的批注是哪个项目的，是这个项目的就能接着用，打开时会重新写一份
		if err := store.CheckRecords(real, id); err != nil {
			return err
		}
	}
	if home := a.config().LibraryDir; home != "" {
		saved := filepath.Join(home, library.SavedDir)
		if h := realPath(home); inside(real, h) || inside(realPath(saved), real) || inside(realPath(library.MetaDir(home)), real) || real == realPath(filepath.Join(home, library.ReviewDir)) {
			return errors.New("这里放着整个资产库，不能当作项目的文件夹。请在「" + library.ReviewDir + "」里选")
		}
	}
	nested := func(p string) error {
		x, e := store.ReadProjectInfo(p)
		if errors.Is(e, store.ErrDamaged) {
			return fmt.Errorf("这个文件夹在另一个项目的文件夹里面（%s），两个项目的文件夹要分开", p)
		}
		if e != nil {
			return e
		}
		if x != nil && x.Project != id { // 在自己原来的文件夹里新建一个，可以：换过去以后，原来的就不用了
			return fmt.Errorf("这个文件夹和项目「%s」的文件夹重叠了（%s），两个项目的文件夹要分开", x.Name, p)
		}
		return nil
	}
	for p := filepath.Dir(real); ; p = filepath.Dir(p) {
		if err := nested(p); err != nil {
			return err
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if _, err := os.Stat(real); !deep || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != real {
				return nil // 读不了的子文件夹扫描时也会跳过，里面的东西不会分享出去
			}
			return err
		}
		if path == real || !d.IsDir() {
			return nil
		}
		if store.IsSyncDir(d.Name()) {
			parent := filepath.Dir(path)
			if parent == real && store.IsStoreDir(path) {
				return filepath.SkipDir
			}
			if parent != real && store.IsStoreDir(path) {
				return fmt.Errorf("里面包含另一个项目的文件夹（%s），请为本项目单独新建文件夹", parent)
			}
		}
		return nil
	})
}

// ---- 添加、退出 ----

// foundProject 是按加入码在局域网里找到的项目。
type foundProject struct {
	Members []string // 在线的、用着这个码的人
	Name    string
	Info    *store.ProjectInfo
}

// projectView 是给同事看的项目信息（/peer/project）。同事每 10 秒来问一次，版本号没变就不用再取清单，见 peers.go。
type projectView struct {
	Name  string             `json:"name"`
	Info  *store.ProjectInfo `json:"info,omitempty"`  // 共享文件夹打不开时没有
	Files bool               `json:"files,omitempty"` // 开放了共享文件夹里的文件给同事下载，见 share_files.go

	Boot     string `json:"boot,omitempty"`     // 每次打开批注库都不同；共享文件夹打不开时是空的
	RecVer   int64  `json:"recVer"`             // 批注记录的版本
	VidVer   string `json:"vidVer,omitempty"`   // 文件列表内容的摘要
	Scanning bool   `json:"scanning,omitempty"` // 还在整理自己的文件，列表不全，先别取
	Missing  int    `json:"missing,omitempty"`  // 批注里用到、自己还没有的图片数
	// 自己删掉、并且确认不用恢复的文件的指纹，存着备份的人看到了会问要不要清理，见 backup_gone.go
	Dropped []string `json:"dropped,omitempty"`
}

// recordList 是批注记录的清单（/peer/records）。
type recordList struct {
	Boot string             `json:"boot"`
	Ver  int64              `json:"ver"`
	List []store.RecordStub `json:"list"`
}

// findProject 问一遍在线的电脑，谁在用这个码。
// 有的电脑听得到、却连不上（只有一个方向是通的），等它要好几秒。所以先问已经知道在用的（基本信息里列着这个项目），
// 问到了就不再问别人；听到以后一直没连通过的，再问也一样，不问。
func (a *App) findProject(ctx context.Context, key []byte) foundProject {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ref := refOf(key)
	var using, others []Device
	for _, d := range a.peers.Snapshot() {
		switch {
		case !d.Online || d.ID == a.me().ID || (d.checked && d.Proto != protocol):
		case slices.ContainsFunc(d.projects, func(p infoProject) bool { return p.Ref == ref }):
			using = append(using, d)
		case d.working() || time.Since(d.since) < time.Second: // 刚听到的，可能正在连
			others = append(others, d)
		}
	}
	if out := a.askProject(ctx, key, using); len(out.Members) > 0 {
		return out
	}
	return a.askProject(ctx, key, others)
}

// askProject 同时问几台电脑是不是在用这个码。只问项目叫什么，不同步任何东西。
func (a *App) askProject(ctx context.Context, key []byte, devices []Device) foundProject {
	id := projectID(key)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var out foundProject
	var infos []*store.ProjectInfo
	for _, d := range devices {
		wg.Go(func() {
			tokens, err := a.hello(ctx, d.ID, d.Addr, [][]byte{key})
			if err != nil || tokens[id] == "" {
				return
			}
			var v projectView
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d.Addr+"/peer/project", nil)
			if err == nil {
				req.Header.Set(tokenHeader, tokens[id])
				err = a.fetchJSON(req, smallReply, &v)
			}
			if err != nil {
				log.Printf("%s 在用这个加入码，但没问到项目信息：%v", d.Name, err)
			}
			v.Name = store.CleanName(v.Name, store.MaxProjectName)
			mu.Lock()
			defer mu.Unlock()
			out.Members = append(out.Members, d.Name)
			if out.Name == "" && store.CheckProjectName(v.Name) == nil {
				out.Name = v.Name
			}
			infos = append(infos, v.Info)
		})
	}
	wg.Wait()
	sort.Strings(out.Members)
	if out.Info = store.PickInfo(id, infos); out.Info != nil {
		out.Name = out.Info.Name
	}
	return out
}

// newProject 是添加项目的要求。
type newProject struct {
	Code string
	Name string // 没有在线的人用这个码时，新项目的名称
	Dir  string // 共享文件夹；NewFolder 时是放它的位置，在里面建一个和项目同名的
	// 用户选了已有的文件夹时，网页上已经确认过把原有的东西挪进"分享"
	NewFolder bool   // 有资产库的不看 Dir，由程序在「内部审片」里建，见 projectDirIn
	Fresh     bool   // 以前的文件夹留着不动，另外建一个
	Join      bool   // 网页上查到有人在用、用户确认过要加入的
	Ref       string // 从附近的项目里选的：那个项目的 linkRef，加入码要对得上
}

type previousFolder struct{ dir string }

func (e *previousFolder) Error() string {
	return "这里已经有这个项目的文件夹，请确认是否继续共享：" + e.dir
}

var (
	// errOthersUseCode：用户以为是新建，其实已经有在线的人在用这个码，要先给用户看清楚是谁的项目。
	errOthersUseCode = errors.New("刚刚发现有人在用这个加入码，请看清楚是不是你要加入的项目")
	errWrongCode     = errors.New("加入码不对，请核对后再试")
)

// projectDirIn 是新项目的文件夹该叫什么：「资产库」的「内部审片」里，和项目同名，被占了就加编号。
// 里面有这个项目以前的文件夹时不自己接着用，先问用户；fresh 是他已经选了另外建一个。
func projectDirIn(root, name, id string, fresh bool) (string, error) {
	if !isDir(root) { // 不能重新建一个空的出来
		return "", errors.New("找不到「资产库」文件夹（" + root + "），请先到资产库里重新指定它的位置")
	}
	base := filepath.Join(root, library.ReviewDir)
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	free := ""
	for n := 1; n < 1000; n++ {
		dir := filepath.Join(base, safeName(name))
		if n > 1 {
			dir += fmt.Sprintf(" (%d)", n)
		}
		if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
			free = dir
			break
		} else if err != nil {
			return "", err
		}
		if info, err := store.ReadProjectInfo(dir); !fresh && err == nil && info != nil && info.Project == id {
			return "", &previousFolder{dir: realPath(dir)}
		}
	}
	if free == "" {
		return "", errors.New("同名的文件夹太多了，请给项目换个名称")
	}
	return free, nil
}

func (a *App) addProject(ctx context.Context, q newProject) (*Project, string, error) {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	fail := func(err error) (*Project, string, error) { return nil, "", err }
	if a.config().Nickname == "" {
		return fail(errors.New("先填一个用户名"))
	}
	key, err := projectKey(q.Code)
	// 从附近的项目里选的：对得上就是要加入它，它的成员刚好都下线了也能加入，等他们上线再同步
	if q.Ref != "" && (err != nil || refOf(key) != q.Ref) {
		return fail(errWrongCode)
	}
	if err != nil {
		return fail(err)
	}
	id := projectID(key)
	if c, ok := a.projectConfig(id); ok {
		return fail(fmt.Errorf("你已经在这个项目里了：「%s」", c.Name))
	}
	found := a.findProject(ctx, key)
	if len(found.Members) > 0 && !q.Join && q.Ref == "" {
		return fail(errOthersUseCode)
	}
	name := strings.TrimSpace(q.Name)
	if found.Name != "" {
		name = found.Name
	} else if heard := a.nearbyName(q.Ref); heard != "" {
		name = heard
	}
	if err := store.CheckProjectName(name); err != nil {
		return fail(err)
	}

	dir := filepath.Clean(q.Dir)
	if root := a.projectRoot(); root != "" && q.NewFolder {
		if dir, err = projectDirIn(root, name, id, q.Fresh); err != nil {
			return fail(err)
		}
	} else {
		if st, err := os.Stat(dir); q.Dir == "" || err != nil || !st.IsDir() {
			return fail(errors.New("选的文件夹不存在"))
		}
		if q.NewFolder {
			dir = filepath.Join(dir, safeName(name))
		}
	}
	if err := cmp.Or(a.withinRoot(dir), a.checkFolder(dir, id, true)); err != nil {
		return fail(err)
	}
	if q.NewFolder {
		// “新建”必须原子创建成功。旧项目保留的数据只有经用户明确选择后才能重新共享。
		if err := os.Mkdir(dir, 0o755); err != nil {
			if errors.Is(err, fs.ErrExist) {
				if info, e := store.ReadProjectInfo(dir); e == nil && info != nil && info.Project == id {
					return fail(&previousFolder{dir: realPath(dir)})
				}
				return fail(fmt.Errorf("这里已经有「%s」了。请换个位置，或进入该文件夹并取消勾选“在这里新建文件夹”", filepath.Base(dir)))
			}
			return fail(fmt.Errorf("没法建文件夹 %s：%v", dir, err))
		}
	}

	c := ProjectConfig{ID: id, Name: name, Code: strings.TrimSpace(q.Code), Key: hex.EncodeToString(key), ShareDir: dir}
	if err := a.editConfig(func(cfg *Config) {
		if cfg.project(id) == nil {
			cfg.Projects = append(cfg.Projects, c)
		}
	}); err != nil {
		return fail(err)
	}
	pj, err := a.load(c)
	var note string
	if err == nil {
		note, err = pj.openShare(dir, !q.NewFolder, found.Info)
	}
	if err != nil { // 没加成，配置里不留
		log.Printf("没能添加项目「%s」：%v", name, err)
		a.forget(id)
		return fail(errors.New(shareErrorText(dir, err)))
	}
	a.attach(pj)
	a.syncAll()     // 马上和同事同步，不等下一轮
	pj.rescanSoon() // 文件在后台查，不让用户等
	log.Printf("添加了项目「%s」（%s），文件夹 %s，在线成员 %d 人", pj.config().Name, id, dir, len(found.Members))
	return pj, note, nil
}

// forget 把一个项目从配置里拿掉，删掉它在配置目录里的成员目录和已读记录。
func (a *App) forget(id string) error {
	err := a.editConfig(func(c *Config) {
		c.Projects = slices.DeleteFunc(c.Projects, func(p ProjectConfig) bool { return p.ID == id })
	})
	if err == nil {
		os.RemoveAll(a.projectDir(id))
	}
	return err
}

// changeFolder 给项目换一个共享文件夹，原来的留着不动。
func (pj *Project) changeFolder(dir string) (string, error) {
	pj.app.projMu.Lock()
	defer pj.app.projMu.Unlock()
	if pj.app.project(pj.id) != pj {
		return "", errors.New("项目已退出")
	}
	if pj.preparing > 0 {
		return "", errors.New("正在准备备份，请等待清单读取完成后再更换共享文件夹")
	}
	if msg := pj.unfinished(); msg != "" {
		return "", errors.New(msg)
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", errors.New("选的文件夹不存在")
	}
	dir = filepath.Clean(dir)
	if dir == pj.config().ShareDir && pj.getStore() != nil {
		return "", nil
	}
	if dir != pj.config().ShareDir { // 重新打开原来的，不管它在哪
		if err := pj.app.withinRoot(dir); err != nil {
			return "", err
		}
	}
	var info *store.ProjectInfo
	if st := pj.getStore(); st != nil {
		info = st.Info()
	}
	pj.flushBackups() // 归属记录隔两秒才写一次，换走之前先写下
	note, err := pj.openShare(dir, true, info)
	if err != nil {
		log.Printf("没能更换共享文件夹：%v", err)
		return "", errors.New(shareErrorText(dir, err))
	}
	pj.rescanSoon()
	return note, nil
}

// removeProject 把项目从本机拿掉。共享文件夹（包括批注）留在硬盘上，用同一个码、同一个文件夹能加回来。
func (a *App) removeProject(id string) error {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	c, ok := a.projectConfig(id)
	if !ok {
		return errors.New("没有这个项目")
	}
	pj := a.project(id)
	if err := a.forget(id); err != nil {
		return err
	}
	a.detach(id)
	if pj != nil && a.live.Load() {
		for _, p := range pj.peers() { // 他们马上来看一眼，就知道这台不在这个项目里了
			if p.Online {
				go pj.poke(p)
			}
		}
	}
	a.dl.drop(func(j *dlJob) bool { return j.Project == id })
	log.Printf("移除了项目「%s」，文件夹 %s 没有动", c.Name, c.ShareDir)
	return nil
}

// ---- 局域网接口 ----

func (pj *Project) peerProject(w http.ResponseWriter, r *http.Request) {
	v := projectView{Name: pj.config().Name, Files: pj.fileShareOn(), Scanning: pj.scanning()}
	if st := pj.getStore(); st != nil {
		v.Info, v.Boot, v.RecVer, v.Missing = st.Info(), st.Boot(), st.Version(), len(st.MissingImages())
		_, v.VidVer = pj.catalogNow(catalogAge)
		v.Dropped = pj.droppedList()
	}
	writeJSON(w, v)
}

// peerPoke：同事说他那里有新东西，马上去取一次。
func (pj *Project) peerPoke(w http.ResponseWriter, r *http.Request) {
	_, peer := pj.app.sessions.find(r.Header.Get(tokenHeader))
	pj.app.syncNow(peer)
	reply(w, nil)
}

// ---- 本机接口 ----

// apiFindProject 按加入码查一下：是不是已经在这个项目里、有没有在线的人在用。
// addr 是邀请链接里带来的邀请人的地址：组播和扫描都找不到他时（不在一个网段、WiFi 屏蔽了），靠它连上。
func (a *App) apiFindProject(w http.ResponseWriter, r *http.Request) {
	var body struct{ Code, Addr string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	key, err := projectKey(body.Code)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	resp := map[string]any{"id": projectID(key)}
	if c, ok := a.projectConfig(projectID(key)); ok {
		resp["have"], resp["name"] = true, c.Name
	} else {
		if addr := invitedAddr(body.Addr); addr != "" {
			ctx, cancel := context.WithTimeout(r.Context(), infoTimeout)
			a.reach(ctx, addr)
			cancel()
		}
		found := a.findProject(r.Context(), key)
		resp["name"], resp["members"] = found.Name, found.Members
	}
	writeJSON(w, resp)
}

func (a *App) apiAddProject(w http.ResponseWriter, r *http.Request) {
	var body newProject
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	pj, note, err := a.addProject(r.Context(), body)
	if err != nil {
		var previous *previousFolder
		if errors.As(err, &previous) {
			httpErr(w, errors.New(previous.dir), http.StatusPreconditionFailed)
			return
		}
		code := http.StatusBadRequest
		if errors.Is(err, errOthersUseCode) {
			code = http.StatusConflict
		}
		httpErr(w, err, code)
		return
	}
	writeJSON(w, map[string]string{"id": pj.id, "note": note})
}

// refOf 是对外指代一个项目的标记：写在分享文件的链接里，选项目时也用它区分附近的项目。
// 由项目密钥算出来，改名以后不变，也看不出加入码和内部的项目标记。
func refOf(key []byte) string { return mac(key, "file-link")[:24] }

func (pj *Project) linkRef() string { return refOf(pj.key) }

var reRef = regexp.MustCompile(`^[0-9a-f]{24}$`)

// apiFindVideo 按链接里的固定标记定位。
func (a *App) apiFindVideo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fp, owner, ref := q.Get("v"), q.Get("o"), q.Get("p")
	var match string
	for _, pj := range a.active() {
		if ref != pj.linkRef() {
			continue
		}
		mine, peers := pj.videoView()
		has := func(id string, list []*media.VideoEntry) bool {
			return (owner == "" || owner == id) && slices.ContainsFunc(list, func(v *media.VideoEntry) bool { return v.FP == fp })
		}
		if !has(a.me().ID, mine) && !slices.ContainsFunc(peers, func(p Peer) bool { return has(p.ID, p.Videos) }) {
			continue
		}
		match = pj.id
	}
	writeJSON(w, map[string]string{"project": match})
}

// apiEditInfo 改项目名称（会同步给所有成员）。
func (pj *Project) apiEditInfo(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	reply(w, pj.editInfo(strings.TrimSpace(body.Name)))
}

func (pj *Project) apiChangeFolder(w http.ResponseWriter, r *http.Request) {
	var body struct{ Dir string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	note, err := pj.changeFolder(body.Dir)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"note": note})
}
