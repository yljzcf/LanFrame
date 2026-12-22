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
// 归档的项目不分享、不同步，文件夹留着，随时能恢复；移除只是把它从本机的列表里拿掉，也不删文件夹。

// ProjectConfig 是配置里的一个项目。
type ProjectConfig struct {
	ID          string `json:"id"`   // 项目标记，由验证码算出来
	Name        string `json:"name"` // 项目名称，以共享文件夹里的项目信息为准，这里是上次见到的
	Code        string `json:"code"` // 验证码原文，给成员自己看，好告诉新来的人
	Key         string `json:"key"`  // 由验证码算出来的密钥，算一次要零点几秒，存下来
	ShareDir    string `json:"shareDir"`
	NoFileShare bool   `json:"noFileShare,omitempty"` // 不让同事下载共享文件夹里的文件（默认开放）
	Archived    bool   `json:"archived,omitempty"`
	// 自动备份，见 autobackup.go
	AutoBackup   bool `json:"autoBackup,omitempty"`
	AutoBackupMB int  `json:"autoBackupMB,omitempty"` // 不超过这么大的才自动备份，没设时是 autoLimitMB
	NoAutoBackup bool `json:"noAutoBackup,omitempty"` // 不让同事自动备份我分享的文件
}

// Project 是正在用的（没归档的）一个项目。
type Project struct {
	app     *App
	id      string
	key     []byte
	videos  *media.VideoLib
	members *members
	inbox   *inbox     // 提醒的已读状态，见 notify.go
	auto    *autoState // 自动备份，见 autobackup.go

	mu       sync.Mutex
	store    *store.Store
	versions *media.Versions
	backups  *media.Backups // 从同事那里拿来的视频，见 internal/media/backups.go
	shareErr string         // 共享文件夹打不开的原因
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

// rev 是本机的项目版本号，加了、归档了、移除了项目就变，同事看到变了就重新握手。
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
	// 标签页按配置里的顺序排，恢复归档的项目时回到原来的位置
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
	layout, err := store.PrepareShare(dir, move)
	var st *store.Store
	if err == nil {
		st, err = store.Open(dir, pj.id)
	}
	if err == nil && info != nil {
		if _, e := st.SetInfo(info); e != nil {
			log.Printf("没有采用项目信息：%v", e)
		}
	}
	if err == nil && st.Info() == nil {
		err = pj.newInfo(st)
	}
	if err != nil {
		pj.mu.Lock()
		pj.store, pj.versions, pj.backups, pj.shareErr = nil, nil, nil, shareErrorText(dir, err)
		pj.mu.Unlock()
		return "", err
	}
	vs := media.LoadVersions(filepath.Join(st.Dir(), "versions.json"))
	bk := media.LoadBackups(filepath.Join(st.Dir(), "backups.json"))
	pj.mu.Lock()
	pj.store, pj.versions, pj.backups, pj.shareErr = st, vs, bk, ""
	pj.mu.Unlock()
	pj.noteName(st)
	pj.rescan()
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

// noteName 把项目信息里的名称记进配置，归档了、共享文件夹打不开时也知道叫什么。
func (pj *Project) noteName(st *store.Store) {
	if info := st.Info(); info != nil && info.Name != pj.config().Name {
		if err := pj.editConfig(func(c *ProjectConfig) { c.Name = info.Name }); err != nil {
			log.Printf("保存项目名称失败：%v", err)
		}
	}
}

// editInfo 改项目名称和负责人。谁都能改，会同步给所有成员。
func (pj *Project) editInfo(name, lead string) error {
	st := pj.getStore()
	if st == nil {
		return errors.New("共享文件夹打不开，暂时不能改")
	}
	if err := store.CheckProjectName(name); err != nil {
		return err
	}
	old := st.Info()
	if old == nil || (old.Name == name && old.Lead == lead) {
		return nil
	}
	me, nick := pj.app.me(), pj.app.config().Nickname
	info := &store.ProjectInfo{
		Project: pj.id, Name: name, Lead: lead, LeadName: old.LeadName,
		Clock: old.Clock + 1, Time: time.Now().UnixMilli(), By: me.ID, ByName: nick,
	}
	if lead != old.Lead {
		info.LeadName = ""
		if lead == me.ID {
			info.LeadName = nick
		}
		for _, p := range pj.people(pj.peers()) {
			if p.ID == lead {
				info.LeadName = p.Name
			}
		}
		if info.LeadName == "" {
			return errors.New("负责人要从成员里选")
		}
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
		if x, _ := store.ReadProjectInfo(p); x != nil {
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
	entries, _ := os.ReadDir(real)
	for _, e := range entries {
		if e.IsDir() {
			if err := nested(filepath.Join(real, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- 添加、归档、恢复、移除 ----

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
		if c.Archived {
			return fail(fmt.Errorf("这个验证码是归档了的项目「%s」，请把它恢复", c.Name))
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
		info, _ := store.ReadProjectInfo(dir) // 以前移除过、又加回来的项目，接着用原来的文件夹
		if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 && info == nil {
			return fail(fmt.Errorf("这里已经有一个「%s」文件夹了，请换个位置；要用它的话，进到里面，再取消勾选“新建文件夹”", filepath.Base(dir)))
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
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
	os.RemoveAll(a.projectDir(id))
	return err
}

// changeFolder 给项目换一个共享文件夹，原来的留着不动。
func (pj *Project) changeFolder(dir string) (string, error) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", errors.New("选的文件夹不存在")
	}
	dir = filepath.Clean(dir)
	if dir == pj.config().ShareDir && pj.getStore() != nil {
		return "", nil
	}
	if err := pj.app.checkFolder(dir, pj.id); err != nil {
		return "", err
	}
	var info *store.ProjectInfo
	if st := pj.getStore(); st != nil {
		info = st.Info()
	}
	if err := pj.editConfig(func(c *ProjectConfig) { c.ShareDir = dir }); err != nil {
		return "", err
	}
	note, err := pj.openShare(dir, true, info)
	if err != nil {
		return "", errors.New(pj.shareError())
	}
	return note, nil
}

// archiveProject 归档：不分享、不同步，正在下载的停下。文件夹和批注都留着。
func (a *App) archiveProject(id string) error {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	pj := a.project(id)
	if pj == nil {
		return errors.New("没有这个项目")
	}
	pj.members.save()
	if err := pj.editConfig(func(c *ProjectConfig) { c.Archived = true }); err != nil {
		return err
	}
	a.detach(id)
	a.dl.pauseProject(id)
	log.Printf("归档了项目「%s」", pj.config().Name)
	return nil
}

// restoreProject 恢复归档的项目。共享文件夹打不开时照样恢复，界面上会提示原因。
func (a *App) restoreProject(id string) error {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	c, ok := a.projectConfig(id)
	if !ok || !c.Archived {
		return errors.New("没有这个归档的项目")
	}
	pj, err := a.load(c)
	if err != nil {
		return err
	}
	if err := pj.editConfig(func(c *ProjectConfig) { c.Archived = false }); err != nil {
		return err
	}
	if _, err := pj.openShare(c.ShareDir, false, nil); err != nil {
		log.Printf("打开共享文件夹失败：%v", err)
	}
	a.attach(pj)
	a.dl.kick()
	log.Printf("恢复了项目「%s」", c.Name)
	return nil
}

// removeProject 把项目从本机拿掉。共享文件夹（包括批注）留在硬盘上，用同一个码、同一个文件夹能加回来。
func (a *App) removeProject(id string) error {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	c, ok := a.projectConfig(id)
	if !ok {
		return errors.New("没有这个项目")
	}
	a.detach(id)
	a.dl.drop(func(j *dlJob) bool { return j.Project == id })
	if err := a.forget(id); err != nil {
		return err
	}
	log.Printf("移除了项目「%s」，文件夹 %s 没有动", c.Name, c.ShareDir)
	return nil
}

// ---- 局域网接口 ----

func (pj *Project) peerProject(w http.ResponseWriter, r *http.Request) {
	v := projectView{Name: pj.config().Name, Files: pj.fileShareOn(), NoAuto: pj.config().NoAutoBackup}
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
		resp["have"], resp["name"], resp["archived"] = true, c.Name, c.Archived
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
		code := http.StatusBadRequest
		if errors.Is(err, errOthersUseCode) {
			code = http.StatusConflict
		}
		httpErr(w, err, code)
		return
	}
	writeJSON(w, map[string]string{"id": pj.id, "note": note})
}

// apiProjectAction：归档、恢复、移除。
func (a *App) apiProjectAction(w http.ResponseWriter, r *http.Request) {
	do := map[string]func(string) error{"archive": a.archiveProject, "restore": a.restoreProject, "remove": a.removeProject}[r.PathValue("action")]
	if do == nil {
		http.NotFound(w, r)
		return
	}
	reply(w, do(r.PathValue("id")))
}

// apiFindVideo 找一个文件在哪个项目里，打开分享链接时用。原主人名下有的优先，其次看项目名称对得上的。
func (a *App) apiFindVideo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fp, owner, name := q.Get("v"), q.Get("o"), q.Get("n")
	best, score := "", 0
	for _, pj := range a.active() {
		mine, peers := pj.videoView()
		s := 0
		check := func(id string, list []*media.VideoEntry) {
			for _, v := range list {
				if v.FP == fp {
					s = max(s, map[bool]int{true: 3, false: 1}[id == owner])
				}
			}
		}
		check(a.me().ID, mine)
		for _, p := range peers {
			check(p.ID, p.Videos)
		}
		if s > 0 && pj.config().Name == name {
			s++
		}
		if s > score {
			best, score = pj.id, s
		}
	}
	writeJSON(w, map[string]string{"project": best})
}

// apiEditInfo 改项目名称、负责人（会同步给所有成员）。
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

// apiFileShare 开关"允许同事下载这个项目的共享文件夹里的所有文件"。
func (pj *Project) apiFileShare(w http.ResponseWriter, r *http.Request) {
	var body struct{ On bool }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	reply(w, pj.editConfig(func(c *ProjectConfig) { c.NoFileShare = !body.On }))
}
