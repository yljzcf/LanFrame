package media

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

// 扫描共享文件夹，找出能审的文件，算好指纹。
//
// 算指纹要读文件，文件多、硬盘慢的时候要好几分钟，所以：
//   - 一次只查一片（见 Scan），查好的先列出来，剩下的下一片接着查；
//   - 查过的记在配置目录的 media.json 里，大小和修改时间都没变的，下次打开程序不用再读。

// VideoLib 是一个项目的共享文件夹里能审的文件。
type VideoLib struct {
	mu      sync.Mutex
	list    []*VideoInfo
	byFP    map[string]*VideoInfo
	now     Progress
	written map[string]bool // 程序自己写好的文件，见 Written

	// 下面这些只在扫描时用，由 scanMu 保护
	scanMu  sync.Mutex
	path    string              // media.json
	loaded  bool                // 读过 media.json 了
	known   map[string]*checked // 查过的文件，按共享文件夹里的相对路径
	waiting map[string]glimpse  // 还没确认写完的文件
	failed  map[string]glimpse  // 读不了的文件，since 是上次试的时间
	gone    map[string]bool     // 上次列目录时有、轮到它时却找不到的文件和文件夹
}

// NewVideoLib 建一个空的列表。path 是 media.json 的位置，空的就不存。
func NewVideoLib(path string) *VideoLib {
	return &VideoLib{path: path, byFP: map[string]*VideoInfo{}, written: map[string]bool{}, known: map[string]*checked{}}
}

// Progress 是查到哪了。
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
	// 还没查完，而且原来列着的文件有些看不到了：可能真的没了，也可能只是改了名、还没轮到它。
	// 这时先不说“文件已不在”，也先不把列表给同事
	Unsure  bool    `json:"-"`
	Moved   bool    `json:"-"` // 查的途中有东西改了名或者挪走了，新位置还没看到，要再走一遍
	Skipped Skipped `json:"-"`
}

// Complete 表示看得到的文件都查过了。
func (p Progress) Complete() bool { return p.Done >= p.Total && !p.Moved }

// Skipped 是没有列出来的，要告诉用户为什么少了。只算自己的，“备份”里的不算。
type Skipped struct {
	Seq         int    `json:"seq,omitempty"`         // 序列帧的张数
	Unsupported *Names `json:"unsupported,omitempty"` // 浏览器放不了的视频文件
	Folders     *Names `json:"folders,omitempty"`     // 读不了的子文件夹
}

// Names 是几个名字，最多带三个。
type Names struct {
	N     int      `json:"n"`
	Names []string `json:"names"`
}

func (n *Names) add(name string) *Names {
	if n == nil {
		n = &Names{}
	}
	n.N++
	if len(n.Names) < 3 {
		n.Names = append(n.Names, name)
	}
	return n
}

// cacheVer 是 media.json 的版本。算指纹、读帧表的方法变了就加 1，以前记的不再用。
const cacheVer = 1

// checked 是查过的一个文件。
type checked struct {
	VideoInfo
	Nano int64 `json:"nano"` // 修改时间，纳秒
}

type cacheFile struct {
	Ver   int                 `json:"ver"`
	Files map[string]*checked `json:"files"`
}

// found 是扫描时看到的一个能审的文件。
type found struct {
	path, rel, kind string
	size            int64
	mtime           time.Time
}

func (c *checked) same(f *found) bool {
	return c != nil && c.Size == f.size && c.Nano == f.mtime.UnixNano()
}

// glimpse 是一个文件上次看到时的大小和修改时间，since 是从什么时候起一直这样。
type glimpse struct {
	size  int64
	mtime time.Time
	since time.Time
}

func (g glimpse) same(f *found) bool { return g.size == f.size && g.mtime.Equal(f.mtime) }

const readRetry = time.Minute // 读不了的文件隔多久再试

// settleTime：大小和修改时间这么久没有变，才算写完了。测试里换掉。
var settleTime = 10 * time.Second

// Written 记下程序自己写好的文件：备份是传完、核对过内容才改成正式名字的，下次扫描直接列出来，不用再等它“写完”。
func (l *VideoLib) Written(path string) {
	if KindOf(path) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.written[path] = true
}

// Recheck 发现索引和磁盘内容不一致。即使文件大小和修改时间相同也要重新查。
func (l *VideoLib) Recheck(root, path string) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return
	}
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	delete(l.known, rel)
}

// takeWritten 查一个文件有没有这个记号，用过就去掉：以后再改动它，照样要等写完。
func (l *VideoLib) takeWritten(path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	ok := l.written[path]
	delete(l.written, path)
	return ok
}

// settled 判断一个文件写完没有。还在导出、拷贝时不能算指纹，否则每个写到一半的状态都会被当成一个新版本。
// 一分钟以前改的直接算写完了。更新的要等大小和修改时间 10 秒不变，不和本机的时间比：
// 从时间不准的相机拷来的、别的时区打包的，修改时间会在将来，按本机的时间等，几个小时都列不出来。
func (l *VideoLib) settled(f *found, next map[string]glimpse) bool {
	if f.size == 0 {
		return false
	}
	g := glimpse{size: f.size, mtime: f.mtime, since: time.Now()}
	if l.takeWritten(f.path) {
		g.since = time.Time{}
	} else if old := l.waiting[f.rel]; old.same(f) {
		g.since = old.since
	} else if time.Since(f.mtime) > time.Minute {
		return true
	}
	next[f.rel] = g // 这一片没轮到它的话，下一片还要认得出它已经写完了
	return time.Since(f.mtime) > time.Minute || time.Since(g.since) >= settleTime
}

// Scan 扫描共享文件夹，最多花 budget 的时间查新文件（至少查一个），查好的马上列出来。
// 没查完的再调用一次接着查，新的先查。共享文件夹读不了时返回错误，原来的列表不动。
func (l *VideoLib) Scan(root string, budget time.Duration) (Progress, error) {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	// 列目录和轮到它之间可能隔了几秒，这时改了名、挪走了的，要再走一遍才知道去了哪。
	// 只为它多走一遍：有的名字（Windows 上以点结尾的文件夹）列得出来，却怎么都找不到
	p, gone := Progress{}, map[string]bool{}
	lost := func(rel string) (again bool) {
		gone[rel] = true
		p.Moved = p.Moved || !l.gone[rel]
		return l.gone[rel]
	}
	files, skipped, err := l.walk(root, lost)
	if err != nil {
		return Progress{}, err
	}
	l.load()
	known, waiting, failed := map[string]*checked{}, map[string]glimpse{}, map[string]glimpse{}
	var todo []*found
	for _, f := range files {
		switch c := l.known[f.rel]; {
		case c.same(f):
			if c.path != f.path { // 刚从 media.json 读出来的，或者整个文件夹挪了地方。别处可能正拿着旧的在读，另做一份
				n := *c
				n.Name, n.Dir, n.Kind, n.path = filepath.Base(f.path), dirOf(f.rel), f.kind, f.path
				c = &n
			}
			known[f.rel] = c
		case l.failed[f.rel].same(f) && time.Since(l.failed[f.rel].since) < readRetry:
			failed[f.rel] = l.failed[f.rel]
		case l.settled(f, waiting):
			todo = append(todo, f)
		}
	}
	slices.SortStableFunc(todo, func(a, b *found) int { return b.mtime.Compare(a.mtime) })
	p.Total, p.Skipped = len(known)+len(todo), skipped
	fresh := 0
	for deadline := time.Now().Add(budget); len(todo) > 0; {
		f := todo[0]
		todo = todo[1:]
		c, err := check(f)
		switch {
		case errors.Is(err, fs.ErrNotExist) && !lost(f.rel):
		case err != nil:
			if !l.failed[f.rel].same(f) { // 一直读不了的每分钟再试一次，只写一行日志
				log.Printf("读不了 %s，先不列出来：%v", f.path, err)
			}
			failed[f.rel] = glimpse{f.size, f.mtime, time.Now()}
		case c == nil: // 查的时候又变了，等它写完再查
		default:
			known[f.rel] = c
			fresh++
		}
		if time.Now().After(deadline) {
			break
		}
	}
	p.Done = p.Total - len(todo)
	changed := fresh > 0 || len(known) != len(l.known)
	l.known, l.waiting, l.failed, l.gone = known, waiting, failed, gone
	p = l.publish(files, p)
	if changed {
		l.save()
	}
	return p, nil
}

// check 查一个文件：算指纹，视频再读帧表。查的时候内容又变了，返回 nil；挪走了，返回 fs.ErrNotExist。
func check(f *found) (*checked, error) {
	fp, err := Fingerprint(f.path, f.kind, f.size)
	if err != nil {
		return nil, err
	}
	c := &checked{Nano: f.mtime.UnixNano(), VideoInfo: VideoInfo{
		FP: fp, Kind: f.kind, Name: filepath.Base(f.path), Dir: dirOf(f.rel), Size: f.size, ModTime: f.mtime.UnixMilli(), path: f.path,
	}}
	if f.kind == KindVideo { // 图片的尺寸、音频的时长由浏览器读
		if m, err := probeMP4(f.path); err != nil {
			log.Printf("读取视频信息失败 %s：%v", f.path, err)
		} else {
			c.FPS, c.Frames, c.Duration, c.VFR = m.fps, m.frames, m.duration, m.vfr
			c.Codec, c.Width, c.Height = m.codec, m.width, m.height
		}
	}
	st, err := os.Stat(f.path)
	if err != nil {
		return nil, err
	}
	if st.Size() != f.size || !st.ModTime().Equal(f.mtime) {
		return nil, nil
	}
	return c, nil
}

// publish 把查好的文件换成新的列表。内容完全相同的几份只列一个，先看“备份”以外的：
// 自己的文件不能因为“备份”里也有一份就不算自己的。
func (l *VideoLib) publish(files []*found, p Progress) Progress {
	var list []*VideoInfo
	byFP := map[string]*VideoInfo{}
	for _, backup := range []bool{false, true} {
		for _, f := range files {
			if c := l.known[f.rel]; c != nil && inBackup(f.rel) == backup && byFP[c.FP] == nil {
				byFP[c.FP] = &c.VideoInfo
				list = append(list, &c.VideoInfo)
			}
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].ModTime < list[j].ModTime
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	p.Unsure = !p.Complete() && (l.now.Unsure || slices.ContainsFunc(l.list, func(v *VideoInfo) bool { return byFP[v.FP] == nil }))
	l.list, l.byFP, l.now = list, byFP, p
	return p
}

func dirOf(rel string) string { return filepath.ToSlash(filepath.Dir(rel)) }

func inBackup(rel string) bool {
	return rel == store.BackupDirName || strings.HasPrefix(rel, store.BackupDirName+string(filepath.Separator))
}

// walk 把共享文件夹走一遍，列出能审的文件，不读文件内容。刚列出来又找不到的，用 lost 告诉调用的地方。
func (l *VideoLib) walk(root string, lost func(rel string) bool) (files []*found, skipped Skipped, err error) {
	var images []string
	denied := func(path string) {
		if rel, err := filepath.Rel(root, path); err == nil && !inBackup(rel) {
			skipped.Folders = skipped.Folders.add(filepath.ToSlash(rel))
		}
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			if rel, bad := filepath.Rel(root, path); bad == nil && errors.Is(err, fs.ErrNotExist) {
				lost(rel)
			} else if d != nil && d.IsDir() {
				denied(path)
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			// 批注文件夹只在共享文件夹根目录下；别的地方叫“批注”的是用户自己的文件夹
			switch {
			case path == root:
				return nil
			case strings.HasPrefix(name, "."), filepath.Dir(path) == root && store.IsSyncDir(name):
				return filepath.SkipDir
			case store.NestedProject(path):
				if _, err := os.Stat(filepath.Join(path, store.SyncDirName)); err != nil { // 不是别的项目，是读不了
					denied(path)
				}
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		kind := KindOf(name)
		if kind == "" {
			if unsupported[strings.ToLower(filepath.Ext(name))] && !inBackup(rel) {
				skipped.Unsupported = skipped.Unsupported.add(name)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				lost(rel)
			}
			return nil
		}
		files = append(files, &found{path, rel, kind, info.Size(), info.ModTime()})
		if kind == KindImage {
			images = append(images, path)
		}
		return nil
	})
	if err == nil {
		_, err = os.Stat(root) // 走到一半硬盘拔掉了的话，后面的都没看到，不能当成被删了
	}
	if err != nil {
		return nil, Skipped{}, err
	}
	seq := imageSequences(images)
	files = slices.DeleteFunc(files, func(f *found) bool {
		if !seq[f.path] {
			return false
		}
		l.takeWritten(f.path) // 不列出来的，记号也不留着
		if !inBackup(f.rel) {
			skipped.Seq++
		}
		return true
	})
	return files, skipped, nil
}

// load 读 media.json，只读一次。没有、坏了、版本不对的都从空的开始，大不了把文件再读一遍。
func (l *VideoLib) load() {
	if l.loaded || l.path == "" {
		return
	}
	l.loaded = true
	var c cacheFile
	data, err := os.ReadFile(l.path)
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("查过的文件的记录读不出来，重新查：%v", err)
	}
	if err != nil || c.Ver != cacheVer {
		return
	}
	maps.DeleteFunc(c.Files, func(_ string, f *checked) bool { return f == nil || !ValidFP(f.FP) })
	if c.Files != nil {
		l.known = c.Files
	}
}

func (l *VideoLib) save() {
	if l.path == "" {
		return
	}
	data, err := json.Marshal(cacheFile{cacheVer, l.known})
	if err == nil {
		err = store.WriteFileAtomic(l.path, data)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) { // 项目刚退出的话，放它的文件夹已经没了
		log.Printf("查过的文件没能记下来，下次打开程序要重新查：%v", err)
	}
}

// Reset 清空列表。换共享文件夹时用：原来那里的文件不再分享。
func (l *VideoLib) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.list, l.byFP, l.now = nil, map[string]*VideoInfo{}, Progress{}
}

// Look 是现在列着的文件，和查到哪了，两样是同一时刻的。
func (l *VideoLib) Look() ([]*VideoInfo, Progress) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.list), l.now
}

// Now 是查到哪了。
func (l *VideoLib) Now() Progress {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now
}

func (l *VideoLib) List() []*VideoInfo {
	list, _ := l.Look()
	return list
}

func (l *VideoLib) Get(fp string) *VideoInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byFP[fp]
}
