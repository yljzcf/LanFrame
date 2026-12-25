package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 项目：一个验证码就是一个项目（见 auth.go），各有自己的共享文件夹、批注、版本、备份、成员和提醒，互不相通。
// 一台电脑可以同时在几个项目里，都在后台保持在线和同步，网页上的标签页只切换看哪个。
// 退出不会删除共享目录。旧配置中的离线项目要通过验证码明确重新加入。

// ProjectConfig 是配置里的一个项目。
type ProjectConfig struct {
	ID            string `json:"id"`   // 项目标记，由验证码算出来
	Name          string `json:"name"` // 项目名称，以共享文件夹里的项目信息为准，这里是上次见到的
	Code          string `json:"code"` // 验证码原文，给成员自己看，好告诉新来的人
	Key           string `json:"key"`  // 由验证码算出来的密钥，算一次要零点几秒，存下来
	ShareDir      string `json:"shareDir"`
	LegacyOffline bool   `json:"archived,omitempty"` // 仅用于读取 0.7.3 及更早版本留下的离线项目
	// 自动备份，见 autobackup.go
	AutoBackup   bool `json:"autoBackup,omitempty"`
	AutoBackupMB int  `json:"autoBackupMB,omitempty"` // 不超过这么大的才自动备份，没设时是 autoLimitMB
}

// Project 是正在用的一个项目。
type Project struct {
	app     *App
	id      string
	key     []byte
	videos  *media.VideoLib
	members *members
	inbox   *inbox     // 提醒的已读状态，见 notify.go
	auto    *autoState // 自动备份，见 autobackup.go

	preparing int        // 还在列清单或检查副本的备份任务，由 app.projMu 保护
	shareMu   sync.Mutex // 打开、切换目录和扫描串行进行
	mu        sync.Mutex
	store     *store.Store
	versions  *media.Versions
	backups   *media.Backups // 从同事那里拿来的视频，见 internal/media/backups.go
	shareErr  string         // 共享文件夹打不开的原因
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
		videos: media.NewVideoLib(), members: loadMembers(filepath.Join(dir, "people.json")), inbox: loadInbox(filepath.Join(dir, "inbox.json")), auto: loadAuto(a.autoPath(c.ID)),
	}, nil
}

// attach 让一个项目开始工作（分享、同步）。
func (a *App) attach(pj *Project) {
	a.mu.Lock()
	a.projects = append(a.projects, pj)
	// 标签页按配置里的顺序排，重新加入旧项目时保留原顺序
	order := map[string]int{}
	for i, c := range a.cfg.Projects {
		order[c.ID] = i
	}
	sort.SliceStable(a.projects, func(i, j int) bool { return order[a.projects[i].id] < order[a.projects[j].id] })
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

func (pj *Project) shareError() string {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.shareErr
}

// openShare 打开共享文件夹。先整理成三个子文件夹（见 internal/store/layout.go），move 为真时
// （用户选了一个已有的文件夹并确认过）把原有的东西挪进"分享"，返回要告诉用户的整理结果。
// info 是知道的项目信息（从同事那里来的，或者换文件夹之前的），文件夹里没有、或者更旧时写进去。
func (pj *Project) openShare(dir string, move bool, info *store.ProjectInfo) (string, error) {
	pj.shareMu.Lock()
	defer pj.shareMu.Unlock()
	old := pj.config().ShareDir
	if !move && dir != old {
		return "", errors.New("共享文件夹已变更，请重试")
	}
	var layout store.Layout
	err := pj.app.checkFolder(dir, pj.id)
	if err == nil {
		layout, err = store.PrepareShare(dir, move)
	}
	var st *store.Store
	if err == nil {
		st, err = store.Open(dir, pj.id)
	}
	if err == nil && info != nil {
		_, err = st.SetInfo(info)
	}
	if err == nil && st.Info() == nil {
		err = pj.newInfo(st)
	}
	if err != nil {
		// 新目录没有就绪时保留原来的路径、批注库和媒体列表。
		if dir != old || pj.getStore() != nil {
			return "", err
		}
		pj.mu.Lock()
		pj.store, pj.versions, pj.backups, pj.shareErr = nil, nil, nil, shareErrorText(dir, err)
		pj.mu.Unlock()
		return "", err
	}
	vs := media.LoadVersions(filepath.Join(st.Dir(), "versions.json"))
	bk := media.LoadBackups(filepath.Join(st.Dir(), "backups.json"))
	if dir != old {
		if err := pj.editConfig(func(c *ProjectConfig) { c.ShareDir = dir }); err != nil {
			return "", err
		}
	}
	pj.mu.Lock()
	pj.store, pj.versions, pj.backups, pj.shareErr = st, vs, bk, ""
	pj.mu.Unlock()
	pj.noteName(st)
	pj.scanShare()
	return layout.Note(), nil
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
func (pj *Project) editInfo(name, lead string) error {
	st := pj.getStore()
	if st == nil {
		return errors.New("共享文件夹打不开，暂时不能改")
	}
	if err := store.CheckProjectName(name); err != nil {
		return err
	}
	old := st.Info()
	if old == nil {
		return errors.New("请等项目信息加载后重试")
	}
	if lead != "" && lead != old.Lead {
		return errors.New("负责人仅供查看")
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
	return nil
}

// shareErrorText 把打不开共享文件夹的原因说成用户能照着做的话。
func shareErrorText(dir string, err error) string {
	if errors.Is(err, fs.ErrPermission) && runtime.GOOS == "darwin" {
		return "macOS 没有允许「局域网审片」访问共享文件夹 " + dir + "。" +
			"请打开 系统设置 → 隐私与安全性 → 文件与文件夹，找到「局域网审片」，打开对应的文件夹（比如\"桌面文件夹\"）；列表里没有的话，点下面的\"重试\"，系统会弹出询问。" +
			"程序更新后可能需要重新允许一次；共享文件夹放在桌面、文稿、下载以外的地方（比如个人文件夹下新建一个）就不会被询问。"
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "共享文件夹 " + dir + " 不存在了，可能被移动、删除，或者所在的移动硬盘没接上。请在\"设置\"里重新选择。"
	}
	return "打不开共享文件夹 " + dir + "：" + err.Error()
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

// checkFolder 检查一个文件夹能不能给项目 id 用：一个文件夹只能给一个项目，也不能套在别的项目的文件夹里面或外面，
// 不然一个项目的人会看到另一个项目的文件。除了本机现有的项目，也认移除过的项目留下的记号。
func (a *App) checkFolder(dir, id string) error {
	real := realPath(dir)
	if label := store.SystemFolder(real); label != "" {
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
	if err != nil {
		return err
	}
	if info != nil && info.Project != id {
		return &store.OtherProjectError{Name: info.Name}
	}
	nested := func(p string) error {
		x, e := store.ReadProjectInfo(p)
		if e != nil {
			return e
		}
		if x != nil {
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
	if _, err := os.Stat(real); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("无法检查文件夹 %s，请选择其他位置：%w", path, err)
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

// foundProject 是按验证码在局域网里找到的项目。
type foundProject struct {
	Members []string // 在线的、用着这个码的人
	Name    string
	Info    *store.ProjectInfo
}

// projectView 是给同事看的项目信息（/peer/project）。
type projectView struct {
	Name  string             `json:"name"`
	Info  *store.ProjectInfo `json:"info,omitempty"`  // 共享文件夹打不开时没有
	Files bool               `json:"files,omitempty"` // 开放了共享文件夹里的文件给同事下载，见 files.go
	// 不让同事自动备份，见 autobackup.go。这是请同事的程序照着做，拦不住也不用拦：能看就能点"备份"
	NoAuto bool `json:"noAuto,omitempty"`
}

// findProject 问一遍在线的电脑，谁在用这个码。只问项目叫什么，不同步任何东西。
func (a *App) findProject(ctx context.Context, key []byte) foundProject {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	id := projectID(key)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var out foundProject
	var infos []*store.ProjectInfo
	for _, d := range a.peers.Snapshot() {
		if !d.Online || d.ID == a.me().ID {
			continue
		}
		wg.Go(func() {
			tokens, err := a.hello(ctx, d.ID, d.Addr, [][]byte{key})
			if err != nil || tokens[id] == "" {
				return
			}
			var v projectView
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d.Addr+"/peer/project", nil)
			if err == nil {
				req.Header.Set(tokenHeader, tokens[id])
				err = a.fetchJSON(req, &v)
			}
			if err != nil {
				log.Printf("%s 在用这个验证码，但没问到项目信息：%v", d.Name, err)
			}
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
	NewFolder bool
	Join      bool // 网页上查到有人在用、用户确认过要加入的
}

type previousFolder struct{ dir string }

func (e *previousFolder) Error() string {
	return "这里已经有这个项目的文件夹，请确认是否继续共享：" + e.dir
}

// errOthersUseCode：用户以为是新建，其实已经有在线的人在用这个码，要先给用户看清楚是谁的项目。
var errOthersUseCode = errors.New("刚刚发现有人在用这个验证码，请看清楚是不是你要加入的项目")

func (a *App) addProject(ctx context.Context, q newProject) (*Project, string, error) {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	fail := func(err error) (*Project, string, error) { return nil, "", err }
	if a.config().Nickname == "" {
		return fail(errors.New("先填一个用户名"))
	}
	key, err := projectKey(q.Code)
	if err != nil {
		return fail(err)
	}
	id := projectID(key)
	if c, ok := a.projectConfig(id); ok {
		if c.LegacyOffline {
			if !q.Join || filepath.Clean(q.Dir) != filepath.Clean(c.ShareDir) {
				return fail(errors.New("请确认原项目的共享文件夹后再加入"))
			}
			pj, e := a.load(c)
			if e != nil {
				return fail(e)
			}
			note, e := pj.openShare(c.ShareDir, false, nil)
			if e != nil {
				return fail(e)
			}
			if e = pj.editConfig(func(pc *ProjectConfig) { pc.LegacyOffline = false }); e != nil {
				return fail(e)
			}
			a.attach(pj)
			a.dl.kick()
			return pj, note, nil
		}
		return fail(fmt.Errorf("你已经在这个项目里了：「%s」", c.Name))
	}
	found := a.findProject(ctx, key)
	if len(found.Members) > 0 && !q.Join {
		return fail(errOthersUseCode)
	}
	name := strings.TrimSpace(q.Name)
	if found.Name != "" {
		name = found.Name
	}
	if err := store.CheckProjectName(name); err != nil {
		return fail(err)
	}

	dir := filepath.Clean(q.Dir)
	if st, err := os.Stat(dir); q.Dir == "" || err != nil || !st.IsDir() {
		return fail(errors.New("选的文件夹不存在"))
	}
	if q.NewFolder {
		dir = filepath.Join(dir, safeName(name))
	}
	if err := a.checkFolder(dir, id); err != nil {
		return fail(err)
	}
	if q.NewFolder {
		// “新建”必须原子创建成功。旧项目保留的数据只有经用户明确选择后才能重新共享。
		if err := os.Mkdir(dir, 0o755); err != nil {
			if errors.Is(err, fs.ErrExist) {
				if info, e := store.ReadProjectInfo(dir); e == nil && info != nil && info.Project == id {
					return fail(&previousFolder{dir: realPath(dir)})
				}
				return fail(fmt.Errorf("这里已经有「%s」了。请另选位置，或进入该文件夹并取消勾选“在这里新建文件夹”", filepath.Base(dir)))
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
		a.forget(id)
		return fail(errors.New(shareErrorText(dir, err)))
	}
	a.attach(pj)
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
	if pj.app.dl.busy(pj.id) {
		return "", errors.New("请先完成或取消本项目的备份，再更换共享文件夹")
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", errors.New("选的文件夹不存在")
	}
	dir = filepath.Clean(dir)
	if dir == pj.config().ShareDir && pj.getStore() != nil {
		return "", nil
	}
	var info *store.ProjectInfo
	if st := pj.getStore(); st != nil {
		info = st.Info()
	}
	note, err := pj.openShare(dir, true, info)
	if err != nil {
		return "", errors.New(shareErrorText(dir, err))
	}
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
	if err := a.forget(id); err != nil {
		return err
	}
	a.detach(id)
	a.dl.drop(func(j *dlJob) bool { return j.Project == id })
	log.Printf("移除了项目「%s」，文件夹 %s 没有动", c.Name, c.ShareDir)
	return nil
}

// ---- 局域网接口 ----

func (pj *Project) peerProject(w http.ResponseWriter, r *http.Request) {
	v := projectView{Name: pj.config().Name, Files: pj.fileShareOn()}
	if st := pj.getStore(); st != nil {
		v.Info = st.Info()
	}
	writeJSON(w, v)
}

// ---- 本机接口 ----

// apiFindProject 按验证码查一下：是不是已经在这个项目里、有没有在线的人在用。
func (a *App) apiFindProject(w http.ResponseWriter, r *http.Request) {
	var body struct{ Code string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	key, err := projectKey(body.Code)
	if err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	resp := map[string]any{"id": projectID(key), "paused": a.paused()}
	if c, ok := a.projectConfig(projectID(key)); ok {
		resp["have"], resp["name"] = !c.LegacyOffline, c.Name
		if c.LegacyOffline {
			resp["previousDir"] = c.ShareDir
		}
	} else {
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

// linkRef 只用于文件链接定位，保留链接跨项目改名有效的能力。
func (pj *Project) linkRef() string { return mac(pj.key, "file-link")[:24] }

// apiFindVideo 新链接按固定标记定位。旧链接限定名称，遇到重名不可静默选一个。
func (a *App) apiFindVideo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fp, owner, name, ref := q.Get("v"), q.Get("o"), q.Get("n"), q.Get("p")
	var match string
	for _, pj := range a.active() {
		if ref != "" && ref != pj.linkRef() || ref == "" && name != "" && name != pj.config().Name {
			continue
		}
		mine, peers := pj.videoView()
		has := func(id string, list []*media.VideoEntry) bool {
			return (owner == "" || owner == id) && slices.ContainsFunc(list, func(v *media.VideoEntry) bool { return v.FP == fp })
		}
		if !has(a.me().ID, mine) && !slices.ContainsFunc(peers, func(p Peer) bool { return has(p.ID, p.Videos) }) {
			continue
		}
		if match != "" {
			writeJSON(w, map[string]any{"project": "", "ambiguous": true})
			return
		}
		match = pj.id
	}
	writeJSON(w, map[string]string{"project": match})
}

// apiEditInfo 改项目名称（会同步给所有成员）。
func (pj *Project) apiEditInfo(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name, Lead string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	reply(w, pj.editInfo(strings.TrimSpace(body.Name), body.Lead))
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
