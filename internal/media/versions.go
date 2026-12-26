package media

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"lanreview/internal/store"
)

// 版本组只记在视频分享者自己的电脑上（批注文件夹里的 versions.json，不参与同步），
// 随视频列表一起发给同事。一个版本 = 一个指纹，每个版本的批注各自独立。

type VersionGroup struct {
	ID       string     `json:"id"`
	Name     string     `json:"name,omitempty"` // 分享者起的视频名称，没起时显示最新版本的文件名
	Versions []*Version `json:"versions"`
}

// Version 是版本组里的一个版本。
//
// 用同名文件覆盖导出时，旧的那份不马上扔掉：同事可能正开着它写批注，批注晚几秒、晚几天才到。
// 先记下它被谁盖掉、什么时候，不列出来，也不占版本号。来了批注，就照“文件已不在”的旧版本列出来，
// 不然那些批注没有入口；一直没有批注的，30 天后清掉。
type Version struct {
	VideoInfo
	ReplacedBy string `json:"replacedBy,omitempty"` // 同一个位置后来换成了哪个文件（指纹）
	ReplacedAt int64  `json:"replacedAt,omitempty"` // 被盖掉的时间，毫秒；有过批注的是 0，当成普通的旧版本
}

const replacedKeep = 30 * 24 * time.Hour

// hidden 判断一个版本是不是被盖掉了、又没有批注。
func (v *Version) hidden(ann map[string]bool) bool { return v.ReplacedAt != 0 && !ann[v.FP] }

// VideoEntry 是发给网页和同事的视频列表项：视频信息加上它在版本组里的位置。
type VideoEntry struct {
	VideoInfo
	Group    string `json:"group"`
	Title    string `json:"title,omitempty"` // 视频名称
	Version  int    `json:"version"`
	Versions int    `json:"versions"`
	FileVer  int    `json:"fileVer,omitempty"` // 文件名里的版本号；和 Version 不一样说明文件名的号偏小，见 numberedVersions
	Missing  bool   `json:"missing,omitempty"` // 文件已经不在了，只剩批注
	Suggest  string `json:"suggest,omitempty"` // 只给本机：疑似哪个视频的新版本
	// 备份（见 backups.go）：这是 Origin 的视频，存在列出它的这台电脑上。0.3.x 不认这两个字段，当成这台电脑自己的视频
	Origin     string `json:"origin,omitempty"`
	OriginName string `json:"originName,omitempty"`
	// 下面四个只给本机网页（见 backups.go 的 videoView）
	Holders []string `json:"holders,omitempty"` // 现在在线、存着这个视频的备份的人，原主人不在时从他们那里播放
	Backup  bool     `json:"backup,omitempty"`  // 原主人那边已经没有这个文件（或者从没见过原主人），列表里显示的是备份版
	Old     bool     `json:"old,omitempty"`     // 旧导出：原主人已经用同名文件覆盖了它，这是更早那次导出的备份，导出时间是 ModTime
	Local   bool     `json:"local,omitempty"`   // 本机存着这个视频的备份
}

// Versions 是一个项目的版本分组。读的是一份做好就不再改的（cur）；要改的时候另做一份，改好再换上。
// 所以等硬盘的时候，网页和同事照样马上读得到列表。
type Versions struct {
	path   string
	notice string // 打开时修过坏掉的记录，要告诉用户的话

	edit    sync.Mutex // 一次只让一个改，写硬盘时也拿着
	unsaved bool       // 扫描到的变化还没写进硬盘（上次没写成），由 edit 保护

	mu  sync.Mutex
	cur *grouping
	ann map[string]bool // 有批注的指纹，最近一次给的
}

// grouping 是 versions.json 里的内容。
type grouping struct {
	Groups    []*VersionGroup   `json:"groups"`
	Suggest   map[string]string `json:"suggest"`           // 新文件指纹 -> 建议归入的版本组
	Dismissed map[string]bool   `json:"dismissed"`         // 已经回答过"不是"的指纹
	Unasked   map[string]bool   `json:"unasked,omitempty"` // 没扫描完时先列出来的新文件，还没看它像不像谁的新版本
}

// LoadVersions 读版本分组。坏了就用上一份，上一份也不行就从空的开始，要告诉用户的话在 Notice 里。
// 读不出来（没有权限、正被占用）时返回错误，不能当成空的：不然下一次保存就把起过的名称、归过的版本盖掉了。
func LoadVersions(path string) (*Versions, error) {
	vs := &Versions{path: path}
	g := &grouping{}
	restored, err := store.LoadKept(path, func(data []byte) error {
		g = &grouping{}
		return json.Unmarshal(data, g)
	})
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case errors.Is(err, store.ErrDamaged):
		g = &grouping{}
		vs.notice = "名称和版本分组的记录坏了，只能重新开始：起过的名称、归过的版本要再弄一次。文件和批注都还在。"
	case err != nil:
		return nil, store.Unreadable("名称和版本分组", path, err)
	case restored:
		vs.notice = "名称和版本分组的记录坏了，已经换成上一次保存的。最近起的名称、归的版本，请看一眼对不对。"
	}
	vs.cur = g.clone() // 顺便把空的部分补齐
	return vs, nil
}

// Notice 是打开时修过坏掉的记录以后，要告诉用户的话；没有时是空的。
func (vs *Versions) Notice() string { return vs.notice }

// now 是现在的分组和有批注的指纹，只能读，不能改。
func (vs *Versions) now() (*grouping, map[string]bool) {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	return vs.cur, vs.ann
}

// change 做一次用户要的改动，存好才算数；没存成就当没改过，返回原因。
func (vs *Versions) change(f func(g *grouping) error) error {
	vs.edit.Lock()
	defer vs.edit.Unlock()
	cur, _ := vs.now()
	next := cur.clone()
	if err := f(next); err != nil {
		return err
	}
	if err := store.SaveJSON(vs.path, next); err != nil {
		return err
	}
	vs.unsaved = false
	vs.mu.Lock()
	vs.cur = next
	vs.mu.Unlock()
	return nil
}

// absorb 收下扫描到的变化。先换上再存：没存成也不能少列文件，下一次扫描时会再存一遍。
func (vs *Versions) absorb(f func(g *grouping) (changed bool)) error {
	vs.edit.Lock()
	defer vs.edit.Unlock()
	cur, _ := vs.now()
	next, again := cur.clone(), vs.unsaved
	if f(next) {
		vs.unsaved = true
		vs.mu.Lock()
		vs.cur = next
		vs.mu.Unlock()
	}
	if !vs.unsaved {
		return nil
	}
	err := store.SaveJSON(vs.path, next)
	vs.unsaved = err != nil
	if err != nil && !again { // 每次扫描都会再试，只写一行日志
		log.Printf("版本分组没能存进硬盘，稍后再试：%v", err)
	}
	return err
}

func (vs *Versions) setAnnotated(ann map[string]bool) {
	vs.mu.Lock()
	vs.ann = ann
	vs.mu.Unlock()
}

func (g *grouping) clone() *grouping {
	c := &grouping{Suggest: map[string]string{}, Dismissed: map[string]bool{}, Unasked: map[string]bool{}}
	maps.Copy(c.Suggest, g.Suggest)
	maps.Copy(c.Dismissed, g.Dismissed)
	maps.Copy(c.Unasked, g.Unasked)
	for _, grp := range g.Groups {
		if grp == nil {
			continue
		}
		n := &VersionGroup{ID: grp.ID, Name: grp.Name, Versions: make([]*Version, 0, len(grp.Versions))}
		for _, v := range grp.Versions {
			if v != nil {
				x := *v
				n.Versions = append(n.Versions, &x)
			}
		}
		c.Groups = append(c.Groups, n)
	}
	return c
}

// blank 是文件名里算空格的字符，放在 [] 里用。中文输入法的全角空格、Mac 上按 Option+空格打出来的也算，和网页里的 \s 一样。
const blank = `\s\v\p{Z}\x{feff}`

// 去掉文件名里常见的版本标记，用来判断两个文件是不是同一个片子的不同版本。
// v02 这类标记前面必须是开头或分隔符，避免把 MV01 里的 V01 当成版本号。
var reVersionMark = regexp.MustCompile(`(?i)(^|[` + blank + `_\-.])(v|ver|version)[` + blank + `]*\d+|版本[` + blank + `]*\d+|第[` + blank + `]*\d+[` + blank + `]*版|` +
	`\(\d+\)|（\d+）|final|终版|定稿|最终版|副本|copy|[` + blank + `_\-.]+`)

func baseKey(name string) string {
	name = strings.TrimSuffix(name, filepath.Ext(name))
	return strings.ToLower(reVersionMark.ReplaceAllString(name, ""))
}

// 文件名末尾的版本号，比如 _v03、 V3、-ver2；前面必须是开头或分隔符。
// 超过 3 位的数字（v20241031 这种日期）不算版本号。
var reFileVersion = regexp.MustCompile(`(?i)(^|[` + blank + `_\-.])(?:v|ver|version)[` + blank + `]*(\d{1,3})$`)

// FileVersion 是文件名末尾的版本号，没有时是 0。
func FileVersion(name string) int {
	m := reFileVersion.FindStringSubmatch(strings.TrimSuffix(name, filepath.Ext(name)))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[2])
	return n
}

// WithVersion 把文件名（不含扩展名）末尾的版本号换成 n，比如 X_v02 → X_v06；没有版本号的补上 _v06。
func WithVersion(base string, n int) string {
	if reFileVersion.MatchString(base) {
		return reFileVersion.ReplaceAllString(base, fmt.Sprintf("${1}v%02d", n))
	}
	return fmt.Sprintf("%s_v%02d", base, n)
}

// find 找一个指纹在哪个版本组里。
func (g *grouping) find(fp string) (*VersionGroup, *Version) {
	for _, grp := range g.Groups {
		for _, v := range grp.Versions {
			if v.FP == fp {
				return grp, v
			}
		}
	}
	return nil, nil
}

func (g *grouping) byID(id string) *VersionGroup {
	for _, grp := range g.Groups {
		if grp.ID == id {
			return grp
		}
	}
	return nil
}

// add 用这几个版本建一个新的组。
func (g *grouping) add(vers ...*Version) *VersionGroup {
	grp := &VersionGroup{ID: store.RandomHex(8), Versions: vers}
	g.Groups = append(g.Groups, grp)
	return grp
}

// remove 从一个组里拿掉几个版本，组空了就不要了。
func (g *grouping) remove(grp *VersionGroup, drop func(v *Version) bool) {
	grp.Versions = slices.DeleteFunc(grp.Versions, drop)
	if len(grp.Versions) == 0 {
		g.Groups = slices.DeleteFunc(g.Groups, func(x *VersionGroup) bool { return x == grp })
	}
}

// Update 把扫描到的新文件归进版本组。和不在了的旧文件在同一个位置的，是覆盖导出，接着用它的组；
// 别的各自放进一个新组，名字和已有的视频相近时，记下"疑似新版本"等分享者确认。hasAnn 是有批注的指纹。
//
// complete 为假表示还没扫描完：没看到的不一定是不在了，这时只管把新文件列出来，
// 谁被盖掉了、谁像谁的新版本，等扫描完再看。
// 返回的错误是没能存进硬盘，列表照样是新的，下一次扫描时会再存。
func (vs *Versions) Update(videos []*VideoInfo, hasAnn map[string]bool, complete bool) error {
	vs.setAnnotated(hasAnn)
	return vs.absorb(func(g *grouping) bool {
		s := newSorter(g, videos, hasAnn)
		s.place(complete)
		if complete {
			s.ask()
			s.sweep()
		}
		return s.changed
	})
}

// sorter 是一次归组。文件多的时候两两比较太慢，先按指纹、位置把已有的版本找出来备着。
type sorter struct {
	g       *grouping
	hasAnn  map[string]bool
	now     time.Time
	changed bool

	videos  []*VideoInfo             // 扫描到的，从旧到新
	present map[string]bool          // 扫描到的指纹
	home    map[string]*VersionGroup // 指纹 -> 在哪个组
	spots   map[string][]*Version    // 位置（文件夹和文件名）-> 在那里放过的版本
	over    map[string]*VersionGroup // 新文件盖掉了一个有批注的旧版本：新文件的指纹 -> 旧版本的组
}

func spot(v *VideoInfo) string { return v.Dir + "/" + v.Name }

func newSorter(g *grouping, videos []*VideoInfo, hasAnn map[string]bool) *sorter {
	s := &sorter{
		g: g, hasAnn: hasAnn, now: time.Now(), videos: slices.Clone(videos), present: map[string]bool{},
		home: map[string]*VersionGroup{}, spots: map[string][]*Version{}, over: map[string]*VersionGroup{},
	}
	slices.SortStableFunc(s.videos, func(a, b *VideoInfo) int { return cmp.Compare(a.ModTime, b.ModTime) })
	found := map[string]*VideoInfo{}
	for _, v := range videos {
		s.present[v.FP], found[v.FP] = true, v
	}
	for _, grp := range g.Groups {
		for _, old := range grp.Versions {
			s.home[old.FP] = grp
			v := found[old.FP]
			switch {
			case v != nil && (old.Name != v.Name || old.Dir != v.Dir || old.ReplacedBy != ""): // 改了名、挪了地方，或者被盖掉的又放回来了
				*old, s.changed = Version{VideoInfo: *v}, true
			case old.ReplacedAt != 0 && hasAnn[old.FP]: // 来批注了。以后批注又删了也不再藏起来，免得别的版本的号跟着变来变去
				old.ReplacedAt, s.changed = 0, true
			}
			s.spots[spot(&old.VideoInfo)] = append(s.spots[spot(&old.VideoInfo)], old)
		}
	}
	return s
}

// place 给每个文件找到它的组。
func (s *sorter) place(complete bool) {
	for _, v := range s.videos {
		// 同一个位置原来的文件。已经被别的文件盖过的不算，那是更早以前的事
		var olds []*Version
		for _, old := range s.spots[spot(v)] {
			if !s.present[old.FP] && old.ReplacedBy == "" {
				olds = append(olds, old)
			}
		}
		grp := s.home[v.FP]
		if len(olds) > 0 && !complete {
			continue // 原来的是没了还是挪走了，扫描完才知道
		}
		if grp == nil {
			// 旧的没有批注：就当是同一个视频又导出了一次，接着用它的组，不用问
			for _, old := range olds {
				if !s.hasAnn[old.FP] {
					grp = s.home[old.FP]
				}
			}
			if grp != nil {
				grp.Versions = append(grp.Versions, &Version{VideoInfo: *v})
			} else {
				grp = s.g.add(&Version{VideoInfo: *v})
				s.g.Unasked[v.FP] = true
			}
			s.home[v.FP], s.changed = grp, true
		}
		for _, old := range olds {
			was := s.home[old.FP]
			if s.hasAnn[old.FP] {
				s.over[v.FP] = was
			} else if was != grp {
				continue // 别的组里早就删掉的，不是这一次盖掉的
			} else {
				old.ReplacedAt = s.now.UnixMilli()
				s.inherit(old.FP, v.FP)
			}
			old.ReplacedBy, s.changed = v.FP, true
		}
	}
}

// inherit 把旧文件上还没回答的问题转给盖掉它的新文件。
func (s *sorter) inherit(from, to string) {
	if id, ok := s.g.Suggest[from]; ok {
		s.g.Suggest[to] = id
	}
	if s.g.Unasked[from] {
		s.g.Unasked[to] = true
	}
	delete(s.g.Suggest, from)
	delete(s.g.Unasked, from)
}

// ask 看新文件像不像谁的新版本。从旧到新一个个看，只和比它先来的比：旧的不会被当成新的的新版本。
func (s *sorter) ask() {
	if len(s.g.Unasked) == 0 {
		return
	}
	names := map[string]*VersionGroup{} // 类型和去掉版本标记的名字 -> 最后建的那个组
	index := func(grp *VersionGroup) {
		kind := groupKind(grp)
		names[kind+"/"+baseKey(grp.Name)] = grp
		for _, v := range grp.Versions {
			names[kind+"/"+baseKey(v.Name)] = grp
		}
	}
	for _, grp := range s.g.Groups {
		// 所有版本都已不在、也没有批注的组在列表里看不到，不拿来比；还没问过的，轮到它以后再比
		if slices.ContainsFunc(grp.Versions, func(v *Version) bool { return s.present[v.FP] || s.hasAnn[v.FP] }) &&
			!slices.ContainsFunc(grp.Versions, func(v *Version) bool { return s.g.Unasked[v.FP] }) {
			index(grp)
		}
	}
	for _, v := range s.videos {
		if !s.g.Unasked[v.FP] {
			continue
		}
		like := s.over[v.FP]
		if key := baseKey(v.Name); like == nil && key != "" {
			like = names[KindOf(v.Name)+"/"+key]
		}
		if like != nil && !s.g.Dismissed[v.FP] {
			s.g.Suggest[v.FP] = like.ID
		}
		index(s.home[v.FP])
	}
	clear(s.g.Unasked)
	s.changed = true
}

// sweep 清掉用不着的旧版本：被盖掉 30 天、一直没有批注的；照批注补出来的（见 Adopt），批注都删了的。
func (s *sorter) sweep() {
	for _, grp := range slices.Clone(s.g.Groups) {
		s.g.remove(grp, func(v *Version) bool {
			expired := v.ReplacedAt != 0 && s.now.Sub(time.UnixMilli(v.ReplacedAt)) >= replacedKeep
			if s.present[v.FP] || s.hasAnn[v.FP] || !(expired || v.adopted()) {
				return false
			}
			delete(s.g.Suggest, v.FP)
			delete(s.g.Dismissed, v.FP)
			s.changed = true
			return true
		})
	}
}

// Adopt 给有批注、却不在任何版本组里的旧文件各建一个组，不然那些批注没有入口。versions.json 丢了、
// 旧版本清掉以后才来批注，都会这样。refs 是批注里记的文件信息，名字照它写。
// 要在 Update 之前调用，新文件才能认出是它们的新版本。
func (vs *Versions) Adopt(refs map[string]store.VideoRef) error {
	cur, _ := vs.now()
	refs = maps.Clone(refs)
	// 批注可能是别人写的，里面的名字不一定正常
	maps.DeleteFunc(refs, func(_ string, r store.VideoRef) bool {
		return KindOf(r.Name) == "" || len(r.Name) > 1000 || strings.ContainsFunc(r.Name, func(c rune) bool { return c == '/' || unicode.IsControl(c) })
	})
	for _, grp := range cur.Groups {
		for _, v := range grp.Versions {
			delete(refs, v.FP)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	return vs.absorb(func(g *grouping) (changed bool) {
		for _, fp := range slices.Sorted(maps.Keys(refs)) {
			ref := refs[fp]
			if grp, _ := g.find(fp); grp == nil {
				g.add(&Version{VideoInfo: VideoInfo{FP: fp, Kind: KindOf(ref.Name), Name: ref.Name, FPS: ref.FPS}})
				changed = true
			}
		}
		return changed
	})
}

// adopted 判断一个版本是不是照批注补出来的：没见过文件，不知道大小和修改时间。
func (v *Version) adopted() bool { return v.Size == 0 && v.ModTime == 0 }

// groupKind 是版本组里文件的类型（一组里只有一种）。按文件名算，versions.json 里不用另外记。
func groupKind(g *VersionGroup) string {
	if len(g.Versions) == 0 {
		return ""
	}
	return KindOf(g.Versions[0].Name)
}

// Move 把一个版本挪进另一个版本组；group 为空表示单独成为一个视频。
func (vs *Versions) Move(fp, group string) error {
	return vs.change(func(g *grouping) error { return g.move(fp, group, false) })
}

// move 挪一个版本。被它盖掉的旧导出跟着走：平时看不见，晚到的批注让它们列出来时，还应该和它在一起。
// 已经有批注、列出来了的，是单独的一个版本，只有 olds 为真时才跟着。
func (g *grouping) move(fp, group string, olds bool) error {
	from, v := g.find(fp)
	if from == nil {
		return errors.New("找不到这个视频")
	}
	var to *VersionGroup
	if group != "" {
		if to = g.byID(group); to == nil {
			return errors.New("目标视频不存在")
		}
		if to == from {
			return nil
		}
		if groupKind(to) != KindOf(v.Name) {
			return errors.New("视频、图片、音频不能互相归成版本")
		}
	}
	along := map[string]bool{fp: true}
	for more := true; more; { // 一份盖一份，可能有好几层
		more = false
		for _, x := range from.Versions {
			if !along[x.FP] && along[x.ReplacedBy] && (olds || x.ReplacedAt != 0) {
				along[x.FP], more = true, true
			}
		}
	}
	var moved []*Version
	for _, x := range from.Versions {
		if along[x.FP] {
			moved = append(moved, x)
		}
	}
	g.remove(from, func(x *Version) bool { return along[x.FP] })
	if to == nil {
		g.add(moved...)
	} else {
		to.Versions = append(to.Versions, moved...)
		for x, id := range g.Suggest { // 一次放进 v1、v2、v3：v2 归到 v1 以后，v3 接着问是不是它们的新版本
			if id == from.ID && len(from.Versions) == 0 {
				g.Suggest[x] = to.ID
			}
		}
	}
	delete(g.Suggest, fp)
	delete(g.Unasked, fp)
	g.Dismissed[fp] = true
	return nil
}

// Answer 回答"是不是新版本"的提示。
func (vs *Versions) Answer(fp string, yes bool) error {
	return vs.change(func(g *grouping) error {
		group, ok := g.Suggest[fp]
		if !ok {
			return errors.New("这个提示已经处理过了")
		}
		if yes {
			return g.move(fp, group, true)
		}
		delete(g.Suggest, fp)
		g.Dismissed[fp] = true
		return nil
	})
}

// SetName 给视频（整个版本组）起名称。
func (vs *Versions) SetName(group, name string) error {
	return vs.change(func(g *grouping) error {
		grp := g.byID(group)
		if grp == nil {
			return errors.New("找不到这个视频")
		}
		grp.Name = name
		return nil
	})
}

// Numbered 是版本组里的一个版本和它的版本号。
type Numbered struct {
	*VideoInfo
	Version int
}

// Members 是版本组里的所有版本和它们的版本号，从旧到新。
func (vs *Versions) Members(group string) ([]Numbered, error) {
	cur, ann := vs.now()
	grp := cur.byID(group)
	if grp == nil {
		return nil, errors.New("找不到这个视频")
	}
	return numberedVersions(grp, ann), nil
}

// VersionOf 是自己的视频里这个文件的版本号；备份不在自己的版本组里，找不到。被同名文件盖掉的没有版本号，是 0。
func (vs *Versions) VersionOf(fp string) (int, error) {
	cur, ann := vs.now()
	grp, _ := cur.find(fp)
	if grp == nil {
		return 0, errors.New("找不到这个视频")
	}
	for _, n := range numberedVersions(grp, ann) {
		if n.FP == fp {
			return n.Version, nil
		}
	}
	return 0, nil
}

// numberedVersions 按文件修改时间从旧到新编版本号。文件名里带版本号、并且不比"上一个版本的号 + 1"小的，
// 照文件名的号（可以跳号，只有一个 X_v03 就是 v03）；没带号或者号偏小的，用"上一个版本的号 + 1"，
// 带了号却偏小的，网页上提示改正文件名。"上一个版本的号"是它实际编到的号（可能来自文件名），
// 不是排第几个：按排第几个算，X_v05（旧）、X_v02（新）会编成 v05、v02，新的反而号小。
// 这样号从旧到新一定递增、不会重号，最新的版本号最大。被同名文件盖掉、又没有批注的不编号。
func numberedVersions(g *VersionGroup, ann map[string]bool) []Numbered {
	out := make([]Numbered, 0, len(g.Versions))
	next := 1
	for _, v := range oldestFirst(g.Versions) {
		if v.hidden(ann) {
			continue
		}
		n := max(next, FileVersion(v.Name))
		out = append(out, Numbered{&v.VideoInfo, n})
		next = n + 1
	}
	return out
}

// oldestFirst 按修改时间从旧到新排。盖掉别人的一定比被盖掉的新，哪怕它是从别处拷来的、修改时间更早。
func oldestFirst(vers []*Version) []*Version {
	if len(vers) < 2 {
		return vers
	}
	at := map[string]int64{}
	for _, v := range vers {
		at[v.FP] = v.ModTime
	}
	for range vers { // 一份盖一份，可能有好几层。后来的在后面，从后往前看一遍一般就够了
		done := true
		for _, v := range slices.Backward(vers) {
			if by, ok := at[v.ReplacedBy]; ok && at[v.FP] >= by {
				at[v.FP], done = by-1, false
			}
		}
		if done {
			break
		}
	}
	out := slices.Clone(vers)
	slices.SortStableFunc(out, func(a, b *Version) int { return cmp.Compare(at[a.FP], at[b.FP]) })
	return out
}

// Listing 生成视频列表：每组的版本号见 numberedVersions。
// 文件已经不在、但还有批注的旧版本也列出来，方便对照之前的意见。complete 为假表示还没扫描完，
// 没看到的不一定是不在了，先不列。
func (vs *Versions) Listing(present []*VideoInfo, hasAnn map[string]bool, complete bool) []*VideoEntry {
	vs.setAnnotated(hasAnn)
	cur, _ := vs.now()
	now := map[string]*VideoInfo{}
	for _, v := range present {
		now[v.FP] = v
	}
	groups := map[string]*VersionGroup{}
	if len(cur.Suggest) > 0 {
		for _, g := range cur.Groups {
			groups[g.ID] = g
		}
	}
	out := []*VideoEntry{}
	for _, g := range cur.Groups {
		first := len(out)
		for _, e := range numberedVersions(g, hasAnn) {
			v, missing := now[e.FP], false
			if v == nil {
				if !hasAnn[e.FP] || !complete {
					continue
				}
				v, missing = e.VideoInfo, true
			}
			entry := &VideoEntry{VideoInfo: *v, Group: g.ID, Title: g.Name, Version: e.Version,
				FileVer: FileVersion(e.Name), Missing: missing}
			if target := groups[cur.Suggest[e.FP]]; target != nil && target != g {
				entry.Suggest = displayName(target, hasAnn)
			}
			out = append(out, entry)
		}
		for _, e := range out[first:] { // 网页上写“共 N 个版本”，只数列出来的
			e.Versions = len(out) - first
		}
	}
	return out
}

// displayName 是视频名称；没起名时用最新版本的文件名。
func displayName(g *VersionGroup, ann map[string]bool) string {
	if g.Name != "" {
		return g.Name
	}
	vers := numberedVersions(g, ann)
	if len(vers) == 0 {
		return ""
	}
	return vers[len(vers)-1].Name
}
