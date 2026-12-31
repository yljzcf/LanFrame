package library

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"lanreview/internal/store"
)

// Slot 是一套造型的一个图位。Code 用在存到本机的文件名里，见 fileName。Old 是 0.8.10 以前存到本机时的文件名，用来认旧文件，不能改。
type Slot struct{ Key, Name, Code, Old string }

// Slots 是全部图位，顺序和名称都和网页一致。氛围图可以有多张，其他各一张。全身正视图 0.9.4 起网页上不再让人放，
// 但旧版本还会传来，以前放的也还在，所以一直要认。
var Slots = []Slot{
	{"headFront", "头部正视图", "HEAD", "头部正视图"}, {"headTurn", "头部多视图", "HEAD3", "头部三视图"},
	{"bodyFront", "全身正视图", "BODY", "全身正视图"}, {"bodyTurn", "全身图", "BODY3", "全身三视图"}, {"mood", "氛围图", "PIC", "氛围图"},
}

const (
	maxName   = 80
	maxTags   = 20
	maxImages = 200
	maxVoices = 10
	maxSkip   = 1000

	MaxPrompt = 1500
)

var (
	reHash    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reAssetID = regexp.MustCompile(`^a-[0-9a-f]{16}-[0-9a-f]{16}$`)
	reLookID  = regexp.MustCompile(`^l-[0-9a-f]{16}-[0-9a-f]{16}$`)
	reRef     = regexp.MustCompile(`^[0-9a-f]{24}$`)
	reOld     = regexp.MustCompile(`^old-[0-9a-f]{16}$`)
	mimes     = map[string]string{
		"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif",
		"audio/mpeg": ".mp3", "audio/wav": ".wav", "audio/mp4": ".m4a", "audio/aac": ".aac", "audio/ogg": ".ogg", "audio/flac": ".flac",
	}
)

// File 是一个图片或音频。Hash 是原文件内容的 SHA-256，Thumb 是小图的，只有图片有。
type File struct {
	Hash  string `json:"hash"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mime  string `json:"mime"`
	W     int    `json:"w,omitempty"`
	H     int    `json:"h,omitempty"`
	Thumb string `json:"thumb,omitempty"`
}

type AssetData struct {
	Name      string   `json:"name"`
	Gender    string   `json:"gender,omitempty"`
	Style     string   `json:"style,omitempty"`
	Age       int      `json:"age,omitempty"`
	Voice     string   `json:"voice,omitempty"` // 声线，一句话的描述
	Tags      []string `json:"tags,omitempty"`
	Voices    []File   `json:"voices,omitempty"`
	Owner     string   `json:"owner"` // 创建人，也就是上传人。只有管理员能改成别人
	OwnerName string   `json:"ownerName"`
}

type LookData struct {
	Asset     string            `json:"asset"`
	Name      string            `json:"name"`
	Tags      []string          `json:"tags,omitempty"`
	Prompt    string            `json:"prompt,omitempty"`   // 场景变体的提示词，英文
	PromptZh  string            `json:"promptZh,omitempty"` // 同上，中文
	Files     map[string][]File `json:"files"`
	Owner     string            `json:"owner"`
	OwnerName string            `json:"ownerName"`
}

type PickData struct {
	Project string `json:"project"` // 项目名称，给不在项目里的人看
	On      bool   `json:"on"`
	Proof   string `json:"proof,omitempty"` // 用项目密钥算的，证明写的人在这个项目里
}

// OldData 是一个旧项目：没有在审片里建过、或者早就做完的，只有名字，没有加入码。
type OldData struct {
	Name string `json:"name"`
	Gone bool   `json:"gone,omitempty"`
}

type PurgeData struct {
	On bool `json:"on"`
}

// HoldData：On 是存着，否则是清理了。Have 是存的哪一版，见 DigestFor，空的是还没存全。Skip 是没存的造型。
type HoldData struct {
	On   bool     `json:"on"`
	Have string   `json:"have,omitempty"`
	Skip []string `json:"skip,omitempty"`
}

// Skip 是一台电脑没存一项资产里的哪几套造型，空的是全部都要。
type Skip map[string]bool

// With、Without 返回加上、去掉一套以后的，不改原来的。
func (k Skip) With(look string) Skip {
	out := maps.Clone(k)
	if out == nil {
		out = Skip{}
	}
	out[look] = true
	return out
}
func (k Skip) Without(look string) Skip {
	out := maps.Clone(k)
	delete(out, look)
	return out
}

// Holder 是存着原图的一台电脑。
type Holder struct {
	Name string
	Have string
	Skip Skip
}

// Kind 是改这项资产的资料时用哪种记录。
func (a *Asset) Kind() string {
	if a.Scene {
		return KindScene
	}
	return KindAsset
}

// FirstVariant 是场景的第一个变体没起名时叫什么。
const FirstVariant = "默认"

// Part 是一项资产里的一套叫什么。
func (a *Asset) Part() string {
	if a.Scene {
		return "变体"
	}
	return "造型"
}

// Removal 是谁在什么时候从资产库里删除的。
type Removal struct {
	By, ByName string
	At         int64
}

// Removed 是一次删除，发通知用。
type Removed struct {
	Removal
	ID     string
	Target string // 资产或造型的编号
	Name   string
}

// Pick 是一个人最近一次在一个项目里选用（或移出）一项资产。
type Pick struct {
	Ref   string
	Asset string
	PickData
	By    string
	clock int64
}

type Asset struct {
	AssetData
	Scene   bool // 是场景：Gender 里是室内、室外，光线、布置不同的变体存成一套套造型，图都放在氛围图里，第一张是封面
	ID      string
	Code    string // 四位编码，写在链接里，见 names.go
	Created int64
	Updated int64
	Purged  bool // 从资产库里删除了
	Removed Removal
	Holders map[string]Holder // 存着原图的电脑
	Left    map[string]bool   // 清理了自己那份的电脑
	Saves   int               // 有几个人存着（不算创建人和管理员），排序用

	named int // 重放到第几条时用上现在这个名字的，重名时看谁先
}

type Look struct {
	LookData
	ID      string
	Created int64
	Updated int64
	Purged  bool
	Removed Removal
}

// PartOf 是一台电脑存着的造型缺了哪几套，只算现在还有的。
func (s *State) PartOf(asset string, h Holder) Skip {
	out := Skip{}
	for _, l := range s.LooksOf(asset) {
		if h.Skip[l.ID] {
			out[l.ID] = true
		}
	}
	return out
}

// Entry 是操作记录里的一行。
type Entry struct {
	Time   int64  `json:"time"`
	Author string `json:"author"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
	What   string `json:"what"`
}

// State 是重放全部记录以后的结果。
type State struct {
	Assets map[string]*Asset
	Looks  map[string]*Look
	Picks  map[string]*Pick
	Old    map[string]string   // 旧项目：标记 -> 名称
	Asks   map[string]*Ask     // 正在等的资产 -> 请谁让出哪个名字
	Names  map[string]string   // 设备 ID -> 最近用的用户名
	Log    []Entry             // 从旧到新
	Drops  []Removed           // 每一次删除，按先后
	users  map[string][]string // 现在用着的文件 -> 用到它的资产
	looks  map[string][]*Look  // 资产 -> 它的造型
	codes  map[string]string   // 编码 -> 资产
	admin  string
	at     int // 重放到第几条
}

// AllLooks 是一项资产有过的造型，删除了的也算。
func (s *State) AllLooks(asset string) []*Look { return s.looks[asset] }

// LooksOf 是一项资产现有的造型，从旧到新。
func (s *State) LooksOf(asset string) []*Look {
	var out []*Look
	for _, l := range s.looks[asset] {
		if !l.Purged {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b *Look) int {
		if a.Created != b.Created {
			return cmpInt(a.Created, b.Created)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// FilesOf 是一项资产用到的全部原文件，相同的只列一次。
func (s *State) FilesOf(asset string) []File { return s.FilesFor(asset, nil) }

// FilesFor 是不要 skip 里的造型时，要存的原文件。
func (s *State) FilesFor(asset string, skip Skip) []File {
	a := s.Assets[asset]
	if a == nil {
		return nil
	}
	all := slices.Clone(a.Voices)
	for _, l := range s.LooksOf(asset) {
		if skip[l.ID] {
			continue
		}
		for _, slot := range Slots {
			all = append(all, l.Files[slot.Key]...)
		}
	}
	seen := map[string]bool{}
	return slices.DeleteFunc(all, func(f File) bool {
		dup := seen[f.Hash]
		seen[f.Hash] = true
		return dup
	})
}

// Digest 说明一项资产现在是哪一版：有哪些图，放在哪套造型的哪个图位。存着的电脑记下它，换了就对不上，知道该补、该重新放。
func (s *State) Digest(asset string) string { return s.DigestFor(asset, nil) }

// DigestFor 是不要 skip 里的造型时的。
func (s *State) DigestFor(asset string, skip Skip) string {
	a := s.Assets[asset]
	if a == nil {
		return ""
	}
	h := sha256.New()
	for _, v := range a.Voices {
		fmt.Fprintf(h, "v:%s\n", v.Hash)
	}
	for _, l := range s.LooksOf(asset) {
		if skip[l.ID] {
			continue
		}
		for _, slot := range Slots {
			for _, f := range l.Files[slot.Key] {
				fmt.Fprintf(h, "%s/%s:%s\n", l.ID, slot.Key, f.Hash)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// Uploaded 判断 who 是不是这项资产的创建人，或者上传过里面的造型。
func (s *State) Uploaded(who, asset string) bool {
	a := s.Assets[asset]
	return a != nil && (a.Owner == who || slices.ContainsFunc(s.LooksOf(asset), func(l *Look) bool { return l.Owner == who }))
}

// Safe 判断现在这一版的原图管理员那里是不是已经收全了。没收全之前，上传人不能删自己的。
func (s *State) Safe(asset string) bool {
	a := s.Assets[asset]
	h, ok := a.Holders[s.admin]
	return ok && h.Have == s.Digest(asset)
}

// CanEdit：创建人和管理员能改。
func (s *State) CanEdit(who, owner string) bool { return who == s.admin || (who == owner && who != "") }

// CanEditLook：上传这套造型的人、资产的创建人和管理员能改。
func (s *State) CanEditLook(who string, l *Look) bool {
	a := s.Assets[l.Asset]
	return s.CanEdit(who, l.Owner) || (a != nil && s.CanEdit(who, a.Owner))
}

// NewAssetID、NewLookID 的编号里带着作者的标记，别人不能抢先用同一个编号写。
func NewAssetID(author string) string {
	return "a-" + store.AuthorTag(author) + "-" + store.RandomHex(8)
}
func NewLookID(author string) string {
	return "l-" + store.AuthorTag(author) + "-" + store.RandomHex(8)
}

// NewOldRef 是新的旧项目的标记，和审片项目的一眼就分得开。
func NewOldRef() string { return "old-" + store.RandomHex(8) }

// HoldKey、PickKey：每台电脑各写各的，别人改不了。
func HoldKey(asset, device string) string { return asset + "/" + store.AuthorTag(device) }
func PickKey(ref, asset, device string) string {
	return ref + "/" + asset + "/" + store.AuthorTag(device)
}

func replay(recs []*Record, admin string) *State {
	s := &State{Assets: map[string]*Asset{}, Looks: map[string]*Look{}, Picks: map[string]*Pick{}, Old: map[string]string{}, Asks: map[string]*Ask{}, codes: map[string]string{}, users: map[string][]string{}, looks: map[string][]*Look{}, Names: map[string]string{}, admin: admin}
	recs = slices.Clone(recs)
	slices.SortFunc(recs, less)
	for _, r := range recs {
		s.at++
		if what, target := s.apply(r); what != "" {
			name := store.CleanName(r.Name, store.MaxPersonName)
			s.Names[r.Author] = name
			s.Log = append(s.Log, Entry{Time: r.Time, Author: r.Author, Name: name, Kind: r.Kind, Target: target, What: what})
		}
	}
	for id, a := range s.Assets {
		delete(a.Left, admin) // 管理员的电脑总要存着
		if !a.Purged {
			for _, f := range s.FilesOf(id) {
				s.users[f.Hash] = append(s.users[f.Hash], id)
			}
		}
		for id := range a.Holders {
			if id != a.Owner && id != admin {
				a.Saves++
			}
		}
	}
	for _, ids := range s.users {
		slices.Sort(ids)
	}
	return s
}

// apply 重放一条，返回做了什么。没有权限的、内容不对的返回空，跳过。
func (s *State) apply(r *Record) (what, target string) {
	author := r.Author
	isAdmin := author == s.admin
	mine := func(key string) bool { return len(key) > 18 && key[2:18] == store.AuthorTag(author) }
	switch r.Kind {
	case KindAsset, KindScene:
		var d AssetData
		if !reAssetID.MatchString(r.Key) || json.Unmarshal(r.Data, &d) != nil || !d.clean() {
			return "", ""
		}
		a := s.Assets[r.Key]
		if a == nil {
			if !mine(r.Key) {
				return "", ""
			}
			if !isAdmin { // 管理员批量上传时可以直接写成别人的
				d.Owner, d.OwnerName = author, store.CleanName(r.Name, store.MaxPersonName)
			}
			s.Assets[r.Key] = &Asset{AssetData: d, Scene: r.Kind == KindScene, ID: r.Key, Code: s.takeCode(r.Key), named: s.at, Created: r.Time, Updated: r.Time, Holders: map[string]Holder{}, Left: map[string]bool{}}
			if r.Kind == KindScene {
				return "新建场景", d.Name
			}
			return "新建", d.Name
		}
		if a.Purged || a.Kind() != r.Kind || !s.CanEdit(author, a.Owner) {
			return "", ""
		}
		what = "修改"
		if d.Owner != a.Owner {
			if isAdmin {
				what = "把创建人改为 " + d.OwnerName
			} else {
				d.Owner, d.OwnerName = a.Owner, a.OwnerName
			}
		}
		if brings(d.Voices, a.Voices) {
			delete(a.Left, author)
		}
		if NameKey(d.Name) != NameKey(a.Name) {
			a.named = s.at
		}
		a.AssetData, a.Updated = d, r.Time
		return what, d.Name
	case KindLook:
		var d LookData
		if !reLookID.MatchString(r.Key) || json.Unmarshal(r.Data, &d) != nil || !d.clean() {
			return "", ""
		}
		a := s.Assets[d.Asset]
		if a == nil || a.Purged {
			return "", ""
		}
		if a.Scene && d.Name == "场景" { // 0.9.5 试用版还没有变体，都叫这个
			d.Name = FirstVariant
		}
		l := s.Looks[r.Key]
		var pics []File
		for _, slot := range Slots {
			pics = append(pics, d.Files[slot.Key]...)
		}
		if (l == nil && mine(r.Key) || l != nil && !l.Purged && l.Asset == d.Asset && s.CanEditLook(author, l)) && brings(pics, s.FilesOf(d.Asset)) {
			delete(a.Left, author) // 清理过自己那份，又传了图：重新存着，不然新的原图留不住
			if h, ok := a.Holders[author]; ok && h.Skip[r.Key] {
				h.Skip = h.Skip.Without(r.Key)
				a.Holders[author] = h
			}
		}
		if l == nil {
			if !mine(r.Key) {
				return "", ""
			}
			if !isAdmin {
				d.Owner, d.OwnerName = author, store.CleanName(r.Name, store.MaxPersonName)
			}
			l = &Look{LookData: d, ID: r.Key, Created: r.Time, Updated: r.Time}
			s.Looks[r.Key], s.looks[d.Asset] = l, append(s.looks[d.Asset], l)
			a.Updated = r.Time
			return "新增" + a.Part(), a.Name + " / " + d.Name
		}
		if l.Purged || l.Asset != d.Asset || !s.CanEditLook(author, l) {
			return "", ""
		}
		if d.Owner != l.Owner && !isAdmin {
			d.Owner, d.OwnerName = l.Owner, l.OwnerName
		}
		l.LookData, l.Updated, a.Updated = d, r.Time, r.Time
		return "修改" + a.Part(), a.Name + " / " + d.Name
	case KindPick:
		ref, rest, _ := strings.Cut(r.Key, "/")
		asset, _, _ := strings.Cut(rest, "/")
		var d PickData
		if r.Key != PickKey(ref, asset, author) || json.Unmarshal(r.Data, &d) != nil || s.Assets[asset] == nil {
			return "", ""
		}
		if name := s.Old[ref]; name != "" { // 旧项目没有加入码，由能改这项资产的人定
			if !s.CanEdit(author, s.Assets[asset].Owner) {
				return "", ""
			}
			d.Project = name
		} else if !reRef.MatchString(ref) {
			return "", ""
		}
		d.Project = store.CleanName(d.Project, store.MaxProjectName)
		s.Picks[r.Key] = &Pick{Ref: ref, Asset: asset, PickData: d, By: author, clock: r.Clock}
		if d.On {
			return "选用到项目 " + d.Project, s.Assets[asset].Name
		}
		return "移出项目 " + d.Project, s.Assets[asset].Name
	case KindOld:
		var d OldData
		if !isAdmin || !reOld.MatchString(r.Key) || json.Unmarshal(r.Data, &d) != nil {
			return "", ""
		}
		was := s.Old[r.Key]
		if d.Name = store.CleanName(d.Name, store.MaxProjectName); d.Name == "" {
			return "", ""
		}
		if d.Gone {
			delete(s.Old, r.Key)
			return "删除旧项目", d.Name
		}
		s.Old[r.Key] = d.Name
		if was == "" {
			return "新建旧项目", d.Name
		}
		return "旧项目改名，原来叫 " + was, d.Name
	case KindPurge: // 有项目在用的，创建人不能删，由写的人自己核对：选用算不算数，要有项目的密钥才看得出来
		gone := Removal{author, store.CleanName(r.Name, store.MaxPersonName), r.Time}
		if a := s.Assets[r.Key]; a != nil {
			if a.Purged || !s.CanEdit(author, a.Owner) {
				return "", ""
			}
			a.Purged, a.Removed = true, gone
			s.Drops = append(s.Drops, Removed{gone, r.id, r.Key, a.Name})
			return "删除", a.Name
		}
		l := s.Looks[r.Key]
		if l == nil || l.Purged || s.Assets[l.Asset].Purged || !s.CanEditLook(author, l) || len(s.LooksOf(l.Asset)) == 1 { // 最后一套要删整项资产
			return "", ""
		}
		l.Purged, l.Removed = true, gone
		name := s.Assets[l.Asset].Name + " / " + l.Name
		s.Drops = append(s.Drops, Removed{gone, r.id, r.Key, name})
		return "删除" + s.Assets[l.Asset].Part(), name
	case KindHold:
		asset, _, _ := strings.Cut(r.Key, "/")
		var d HoldData
		a := s.Assets[asset]
		if a == nil || r.Key != HoldKey(asset, author) || json.Unmarshal(r.Data, &d) != nil {
			return "", ""
		}
		_, had := a.Holders[author]
		if d.On {
			h := Holder{Name: store.CleanName(r.Name, store.MaxPersonName), Have: store.CleanName(d.Have, 16)}
			if !isAdmin && len(d.Skip) <= maxSkip { // 管理员的电脑总要存全
				for _, id := range d.Skip {
					if reLookID.MatchString(id) {
						h.Skip = h.Skip.With(id)
					}
				}
			}
			a.Holders[author] = h
			delete(a.Left, author)
			if had || isAdmin || author == a.Owner { // 自动存的不写进操作记录
				return "", ""
			}
			return "下载", a.Name
		}
		delete(a.Holders, author)
		a.Left[author] = true
		return "清理了自己存的", a.Name
	case KindAsk:
		return s.applyAsk(r)
	}
	return "", ""
}

// clean 收拾别人写的内容：名字去掉控制字符、截断，文件只认规定的样子。不能用的返回 false。
func (d *AssetData) clean() bool {
	d.Name, d.OwnerName = store.CleanName(d.Name, maxName), store.CleanName(d.OwnerName, store.MaxPersonName)
	d.Voice, d.Age = store.CleanName(d.Voice, 100), min(max(d.Age, 0), 9999)
	d.Gender, d.Style, d.Tags = store.CleanName(d.Gender, 10), store.CleanName(d.Style, 10), cleanTags(d.Tags)
	return d.Name != "" && store.ValidDeviceID(d.Owner) && len(d.Voices) <= maxVoices && cleanFiles(d.Voices, "audio/")
}

func (d *LookData) clean() bool {
	d.Name, d.OwnerName, d.Tags = store.CleanName(d.Name, maxName), store.CleanName(d.OwnerName, store.MaxPersonName), cleanTags(d.Tags)
	d.Prompt, d.PromptZh = store.CleanName(d.Prompt, MaxPrompt), store.CleanName(d.PromptZh, MaxPrompt)
	n := 0
	for slot, list := range d.Files {
		if !slices.ContainsFunc(Slots, func(s Slot) bool { return s.Key == slot }) || (slot != "mood" && len(list) > 1) || !cleanFiles(list, "image/") {
			return false
		}
		n += len(list)
	}
	return d.Name != "" && store.ValidDeviceID(d.Owner) && n <= maxImages && len(d.Files["headFront"])+len(d.Files["mood"]) > 0
}

func cleanTags(tags []string) []string {
	var out []string
	for _, t := range tags {
		if t = store.CleanName(t, 60); t != "" && !slices.Contains(out, t) && len(out) < maxTags {
			out = append(out, t)
		}
	}
	return out
}

func cleanFiles(list []File, kind string) bool {
	for i := range list {
		f := &list[i]
		f.Name = store.CleanName(f.Name, 200)
		if !reHash.MatchString(f.Hash) || f.Size <= 0 || !strings.HasPrefix(f.Mime, kind) || mimes[f.Mime] == "" || (kind == "image/") != reHash.MatchString(f.Thumb) {
			return false
		}
	}
	return true
}

// Thumbs 是现有资产的全部小图。
func (s *State) Thumbs() map[string]bool {
	out := map[string]bool{}
	for id, a := range s.Assets {
		if a.Purged {
			continue
		}
		for _, f := range s.FilesOf(id) {
			if f.Thumb != "" {
				out[f.Thumb] = true
			}
		}
	}
	return out
}

// Picked 是每个项目现在选用了哪些资产：项目标记 -> 资产编号 -> 项目名称。每个人各写各的，以最后写的为准；
// valid 判断一条算不算数，不在那个项目里的人写的不算。
func (s *State) Picked(valid func(*Pick) bool) map[string]map[string]string {
	last := map[[2]string]*Pick{}
	for _, p := range s.Picks {
		at := [2]string{p.Ref, p.Asset}
		if old := last[at]; valid(p) && (old == nil || p.clock > old.clock || p.clock == old.clock && p.By > old.By) {
			last[at] = p
		}
	}
	out := map[string]map[string]string{}
	for _, p := range last {
		if x := s.Assets[p.Asset]; !p.On || x.Purged || reOld.MatchString(p.Ref) && s.Old[p.Ref] == "" {
			continue
		}
		if out[p.Ref] == nil {
			out[p.Ref] = map[string]string{}
		}
		out[p.Ref][p.Asset] = p.Project
	}
	return out
}

// ProjectName 是最近一次选用资产时写的项目名称，给不在项目里的人看。
func (s *State) ProjectName(ref string) string {
	var last *Pick
	for _, p := range s.Picks {
		if p.Ref == ref && (last == nil || p.clock > last.clock || p.clock == last.clock && p.By > last.By) {
			last = p
		}
	}
	if last == nil {
		return ""
	}
	return last.PickData.Project
}

// Shown 是还在资产库里的资产。
func (s *State) Shown() []*Asset {
	return slices.DeleteFunc(slices.Collect(maps.Values(s.Assets)), func(a *Asset) bool { return a.Purged })
}

// brings 判断 list 里有没有 now 里没有的。
func brings(list, now []File) bool {
	return slices.ContainsFunc(list, func(f File) bool {
		return !slices.ContainsFunc(now, func(x File) bool { return x.Hash == f.Hash })
	})
}

// Users 是现在用着一个文件的资产。
func (s *State) Users(hash string) []string { return s.users[hash] }

// usedElsewhere 判断除了 asset，还有没有别的资产用着这个文件。
func (s *State) usedElsewhere(hash, asset string) bool {
	return slices.ContainsFunc(s.users[hash], func(id string) bool { return id != asset })
}
