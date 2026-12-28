package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

// 备份任务存在配置目录的 downloads.json 里，程序重启或自动更新后接着传。
//
//   - 传输过程中最多 2 秒写一次；任务结束、取消、出错停下、退出程序时马上写。
//     自动备份常常是一连串小文件，每个都算一次“任务结束”，也按 2 秒一次写。
//   - 文件多的任务，清单另存在 downloads/编号.json，自己有变化时才写：
//     几万个文件的旧任务不能拖慢以后的每一次保存。
//   - 退出前最后两秒传完、没来得及记下来的，重启以后看目标文件就知道，见 resume。

const (
	saveEvery   = 2 * time.Second
	inlineFiles = 100 // 超过这么多个文件的任务，清单单独存
)

// 测试里换掉，模拟磁盘写不进去、数一数写了几次
var (
	saveJSON = store.SaveJSON
	saveSafe = store.SaveSafe
)

type downloads struct {
	path   string       // downloads.json
	client *http.Client // 要校验值、要清单用的：很久才有结果，不限总时间，见 slowGet
	kickCh chan struct{}

	mu      sync.Mutex
	jobs    []*dlJob
	active  int               // 正在传、正在核对的文件数
	dirty   bool              // 有还没写进硬盘的变化
	resumed map[string]bool   // 哪些项目看过上次没传完的文件了，见 resume
	removed []string          // 拿掉的任务，清单文件等下次保存以后删
	broken  error             // 任务列表读不出来（被占用、没有权限）：先不让新建，也不往回写，过一会儿再读
	said    map[string]string // 隔几秒就再试一次的事，上次没成功的原因，见 newlySaid

	saveMu   sync.Mutex     // 写文件一次一个
	markOnce sync.Once      // 来源标记写不上时只记一次日志
	bg       sync.WaitGroup // 传输和收尾的后台任务，测试里等它们做完
}

// loadDownloads 读任务列表。projects 是配置里的项目，已经退出的项目的任务不留。
func loadDownloads(dataDir string, projects []ProjectConfig) *downloads {
	d := &downloads{
		path: filepath.Join(dataDir, "downloads.json"), client: peerClient(directTransport(), 0),
		kickCh: make(chan struct{}, 1), said: map[string]string{},
	}
	d.load(projects)
	return d
}

func (d *downloads) listDir() string { return strings.TrimSuffix(d.path, ".json") }
func (d *downloads) listPath(id string) string {
	return filepath.Join(d.listDir(), filepath.Base(id)+".json")
}

func (d *downloads) load(projects []ProjectConfig) {
	jobs, err := d.read()
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil && d.broken == nil { // 每秒都会再读，只写一行日志
		log.Printf("备份任务的记录读不出来，过一会儿再读：%v", err)
	}
	d.broken, d.resumed = err, map[string]bool{}
	if err != nil {
		return
	}
	for _, j := range jobs {
		i := slices.IndexFunc(projects, func(c ProjectConfig) bool { return c.ID == j.Project })
		if i < 0 {
			continue
		}
		if !j.finished() && !j.inRoot(projects[i].ShareDir) {
			j.Err = movedBackupMessage
		}
		for _, f := range j.Files {
			f.leftover = !f.Done
		}
		if j.finished() && !j.Canceled && j.DoneAt == 0 { // 这次打开时才发现接不下去的
			j.DoneAt = time.Now().UnixMilli()
		}
		j.changed = !j.Listed // 清单还没单独存过的，下次保存时一起写
		d.jobs = append(d.jobs, j)
	}
	d.sweepLists()
}

// read 读出所有任务。坏了又没有上一份时从空的开始：已经备份好的文件都在，再备份一次只会补缺的。
func (d *downloads) read() ([]*dlJob, error) {
	var jobs []*dlJob
	err := store.LoadSafe(d.path, func(data []byte) error {
		jobs = nil
		return json.Unmarshal(data, &jobs)
	})
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.Is(err, store.ErrDamaged):
		log.Printf("备份任务的记录坏了，从空的开始")
		return nil, nil
	case err != nil:
		return nil, err
	}
	jobs = slices.DeleteFunc(jobs, func(j *dlJob) bool { return j == nil })
	for _, j := range jobs {
		if !j.Listed {
			continue
		}
		err := store.LoadSafe(d.listPath(j.ID), func(data []byte) error {
			j.Files = nil
			return json.Unmarshal(data, &j.Files)
		})
		switch {
		case err == nil:
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, store.ErrDamaged):
			j.Files, j.Err = nil, "这项备份的文件清单坏了。请从来源重新备份一次，已经有的不会重传"
		default:
			return nil, err
		}
	}
	for _, j := range jobs {
		j.Files = slices.DeleteFunc(j.Files, func(f *dlFile) bool { return f == nil })
	}
	return jobs, nil
}

// sweepLists 删掉已经没有任务的清单文件。
func (d *downloads) sweepLists() {
	entries, _ := os.ReadDir(d.listDir())
	for _, e := range entries {
		id, _, _ := strings.Cut(e.Name(), ".")
		if d.find(id) == nil {
			os.Remove(filepath.Join(d.listDir(), e.Name()))
		}
	}
}

// retryLoad 上次没读出来的，再读一次。
func (d *downloads) retryLoad(projects []ProjectConfig) {
	d.mu.Lock()
	broken := d.broken != nil
	d.mu.Unlock()
	if broken {
		d.load(projects)
	}
}

// resumeLocked 让刚打开共享文件夹的项目在后台看一遍上次没传完的文件，每个项目看一次。
func (d *downloads) resumeLocked(pj *Project) {
	if d.broken == nil && !d.resumed[pj.id] && pj.getStore() != nil {
		d.resumed[pj.id] = true
		d.bg.Go(pj.resume)
	}
}

// resume 看看上次运行没传完的文件，几万个也不耽误打开程序：
//   - 目标文件已经在、大小和时间都对的，是退出前最后两秒传完、没来得及记下来的，直接算完成，不用等同事上线；
//   - 其余的看断点传到哪了，界面上从那里接着显示。真正接着传的时候还会再看，见 fetchFile。
func (pj *Project) resume() {
	d := pj.app.dl
	type left struct {
		j           *dlJob
		f           *dlFile
		local, part string
		size, mtime int64
	}
	var todo []left
	d.mu.Lock()
	for _, j := range d.jobs {
		for _, f := range j.Files {
			if j.Project == pj.id && f.leftover && !f.Done && !f.active {
				todo = append(todo, left{j, f, f.Local, f.partPath(), f.Size, f.MTime})
			}
		}
	}
	d.mu.Unlock()
	found := false
	for _, x := range todo {
		there := false
		if st, err := os.Lstat(x.local); err == nil {
			there = sameFile(st, x.size, x.mtime)
		}
		st, err := os.Stat(x.part)
		if !there && err != nil {
			continue
		}
		d.mu.Lock()
		switch {
		case x.f.Done || x.f.active: // 刚好轮到它，obtain 会看
			there = false
		case there && x.f.Err == "" && !x.j.Canceled: // 取消了的，那个位置上的是后来别的任务写下的
			x.f.Wrote = !d.wroteElsewhereLocked(x.f)
			x.f.use(x.local)
			d.touchLocked(x.j)
		default:
			there = false
			if err == nil && x.f.got == 0 {
				x.f.got, x.j.sum = min(st.Size(), x.size), nil
			}
		}
		d.mu.Unlock()
		if there {
			found = true
			os.Remove(x.part) // 多出来的半截，没有任务认领就只能等 sweepParts
			pj.videos.Written(x.local)
			pj.noteBackup(x.j, x.f, x.j.Peer, x.local)
		}
	}
	if !found {
		return
	}
	d.mu.Lock()
	for _, x := range todo {
		if j := x.j; j.DoneAt == 0 && !j.Canceled && j.active == 0 && j.finished() {
			j.DoneAt = time.Now().UnixMilli()
			d.touchLocked(j)
		}
	}
	d.mu.Unlock()
	d.save()
	pj.flushBackups()
	pj.rescanSoon()
}

// touchLocked 记下一项任务有变化，等下一次保存。
func (d *downloads) touchLocked(j *dlJob) { j.changed, j.sum, d.dirty = true, nil, true }

// save 马上把变化写进硬盘，没有变化时什么都不做。先在锁里拍一份，再到锁外编码、写盘：
// 几万个文件要零点几秒，不能让网页的轮询等着。没写成时留着，下次再写。
func (d *downloads) save() error {
	d.saveMu.Lock()
	defer d.saveMu.Unlock()
	d.mu.Lock()
	if d.broken != nil || !d.dirty {
		defer d.mu.Unlock()
		return d.broken
	}
	jobs := make([]*dlJob, len(d.jobs))
	lists := map[*dlJob][]*dlFile{}
	for i, j := range d.jobs {
		c := *j // 只有大写开头的字段会写进去
		c.Listed, c.Files = len(j.Files) > inlineFiles, nil
		if !c.Listed {
			c.Files = copyFiles(j.Files)
		} else if j.changed {
			lists[j] = copyFiles(j.Files)
		}
		jobs[i], j.changed = &c, false
	}
	removed := d.removed
	d.dirty, d.removed = false, nil
	d.mu.Unlock()

	err := d.write(jobs, lists)
	if err == nil {
		for _, id := range removed {
			os.Remove(d.listPath(id))
			os.Remove(d.listPath(id) + ".bak")
		}
	} else {
		d.mu.Lock()
		d.dirty, d.removed = true, append(removed, d.removed...)
		for j := range lists {
			j.changed = true
		}
		d.mu.Unlock()
	}
	d.complain("备份任务的记录", err)
	return err
}

func copyFiles(files []*dlFile) []*dlFile {
	all, out := make([]dlFile, len(files)), make([]*dlFile, len(files))
	for i, f := range files {
		all[i] = *f
		out[i] = &all[i]
	}
	return out
}

func (d *downloads) write(jobs []*dlJob, lists map[*dlJob][]*dlFile) error {
	for j, files := range lists {
		if err := os.MkdirAll(d.listDir(), 0o700); err != nil {
			return err
		}
		data, err := json.Marshal(files) // 可能有几万个，不排版
		if err == nil {
			err = saveSafe(d.listPath(j.ID), data)
		}
		if err != nil {
			return err
		}
	}
	return saveJSON(d.path, jobs)
}

// newlySaid 判断一件隔几秒就再试一次的事，这次没成功的原因要不要写进日志：和上次一样的不写。成功了的 err 是 nil。
func (d *downloads) newlySaid(what string, err error) bool {
	text := ""
	if err != nil {
		text = explain(err).Error() // 原文里有随机的临时文件名，每次都不一样，不能拿来比
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	changed := d.said[what] != text
	d.said[what] = text
	return changed && err != nil
}

func (d *downloads) complain(what string, err error) {
	if d.newlySaid(what, err) {
		log.Printf("%s没有保存成功，稍后再试：%v", what, err)
	}
}

// saveLoop 每 2 秒把攒下的变化写进硬盘。打开程序十分钟以后，顺便清一次没有主的断点。
func (a *App) saveLoop() {
	for i := 1; ; i++ {
		time.Sleep(saveEvery)
		a.flush()
		if i == int(10*time.Minute/saveEvery) {
			for _, pj := range a.active() {
				pj.sweepParts()
			}
		}
	}
}

// sweepParts 删掉“备份”和“分享”里没有任务认领的断点。删除记录时移动硬盘没接上、任务记录坏过、上传到一半退出了程序，
// 都会留下这样的隐藏文件，可能有几十 GB，用户看不到也找不着。一天之内动过的先不管。
func (pj *Project) sweepParts() {
	root, err := pj.backupRoot()
	d := pj.app.dl
	d.mu.Lock()
	known := map[string]bool{}
	for _, j := range d.jobs {
		for _, f := range j.Files {
			if !f.Done {
				known[filepath.Base(f.partPath())] = true
			}
		}
	}
	broken := d.broken != nil
	d.mu.Unlock()
	if err != nil || broken {
		return
	}
	sweep := func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() || !rePartName.MatchString(e.Name()) || known[e.Name()] {
			return nil
		}
		if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > 24*time.Hour && os.Remove(p) == nil {
			log.Printf("删掉了没有任务的断点 %s（%s）", p, humanSize(st.Size()))
		}
		return nil
	}
	filepath.WalkDir(root, sweep)
	filepath.WalkDir(filepath.Join(filepath.Dir(root), store.OutDirName), sweep)
}

// rePartName 是没传完的临时文件的名字，见 partName。
var rePartName = regexp.MustCompile(`^\.lan-[0-9a-f]{24}` + regexp.QuoteMeta(partExt) + `$`)

// flush 把还没写进硬盘的备份进度和归属记录写下去，退出程序前也要调用。
func (a *App) flush() {
	a.dl.save()
	for _, pj := range a.active() {
		pj.flushBackups()
	}
}

// flushBackups 写下这个项目的归属记录（backups.json）。
func (pj *Project) flushBackups() {
	pj.app.dl.complain("项目「"+pj.config().Name+"」的备份归属", pj.getBackups().Flush())
}

// removeLocked 把符合的任务从列表里拿掉，返回要删的断点，解锁以后再删。正在传的停下以后由 runDownload 删。
func (d *downloads) removeLocked(match func(j *dlJob) bool) (parts []string) {
	d.jobs = slices.DeleteFunc(d.jobs, func(j *dlJob) bool {
		if !match(j) {
			return false
		}
		j.Canceled, j.dropped = true, true
		for _, f := range j.Files {
			switch {
			case f.active:
				f.cancel()
			case !f.Done && (f.started || f.leftover):
				parts = append(parts, f.partPath())
			}
		}
		d.removed, d.dirty = append(d.removed, j.ID), true
		return true
	})
	return parts
}

// drop 把符合的任务从列表里拿掉：正在传的停下，没传完的部分删掉，已经备份好的文件保留。
func (d *downloads) drop(match func(j *dlJob) bool) error {
	d.mu.Lock()
	parts := d.removeLocked(match)
	d.mu.Unlock()
	for _, p := range parts {
		os.Remove(p)
	}
	return d.save()
}

// trimAuto 只留最近的一些自动备份的记录，免得备份列表越来越长。备份好的文件不动，取消、失败的留着的断点一起删。
func (d *downloads) trimAuto(project string) {
	d.mu.Lock()
	extra := -autoKeepDone
	over := func(j *dlJob) bool {
		return j.Project == project && j.Auto && j.finished() && j.active == 0 && !j.removing
	}
	for _, j := range d.jobs {
		if over(j) {
			extra++
		}
	}
	parts := d.removeLocked(func(j *dlJob) bool { // 旧的在前
		if extra <= 0 || !over(j) {
			return false
		}
		extra--
		return true
	})
	d.mu.Unlock()
	for _, p := range parts {
		os.Remove(p)
	}
}
