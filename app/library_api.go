package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"lanreview/internal/library"
	"lanreview/internal/platform"
	"lanreview/internal/rating"
	"lanreview/internal/store"
)

// 资产库给本机网页的接口。网页见 web/assets.html 和 web/lib-*.js。
//
//	GET  /api/library                     全部资料，网页每隔几秒问一次，没变时回 304
//	POST /api/library/stage?kind=&name=   上传一个图片（image）或音频（audio），内容就是请求体，返回 File
//	POST /api/library/assets              新建资产和它的第一套造型
//	POST /api/library/assets/{id}         改资料
//	POST /api/library/looks               新增造型
//	POST /api/library/looks/{id}          改造型，图片也在这里换
//	POST /api/library/looks-together      一次改两套造型，把图从一套挪到另一套
//	POST /api/library/keep/{id}           {on} 存到本机、清理本机的，资产和造型都用它。{stop} 取消正在进行的下载
//	POST /api/library/purge/{id}          创建人或管理员从资产库里删除，资产和造型都用它
//	POST /api/library/gone/{id}           {on} 资产库里删除以后，本机这份清理还是保留
//	POST /api/library/owner               {ids, owner} 管理员分配创建人
//	POST /api/library/picks               {project, add, remove} 项目选用资产。project 是 pid，管理员也可以用 ref
//	POST /api/library/old                 {name} 管理员新建旧项目
//	POST /api/library/old/{ref}           {name, gone} 改名、删除
//	POST /api/library/ask/{id}            不把名字让给 id 这项资产
//	POST /api/library/notes               {ids} 通知看过了
//	GET  /api/library/thumb/{hash}        小图
//	GET  /api/library/file/{hash}         原图、音频，本机没有时从有的人那里转过来
//	POST /api/library/open/{id}           在访达里打开本机存着的，all 是“资产保存”，home 是整个「资产库」

const (
	maxImageFile = 200 << 20
	maxStaged    = 5000
	firstLook    = "日常" // 第一套造型没起名时叫什么
	maxPics      = 200  // 一套造型最多几张图
	maxAssetName = 60
)

var (
	genders = []string{"男", "女", "非人", "其他"}
	places  = []string{"室内", "室外"} // 场景的，和性别放在同一栏
	styles  = []string{"写实", "非写实"}
)

type holderView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Current bool   `json:"current"` // 存的是现在这一版
	Part    bool   `json:"part"`    // 只存了一部分造型，或者还没存全
	Online  bool   `json:"online"`
}

type jobView struct {
	Got   int64  `json:"got"`
	Total int64  `json:"total"`
	Error string `json:"error,omitempty"`
}

type assetView struct {
	ID        string         `json:"id"`
	Code      string         `json:"code"` // 四位编码，写在链接里
	Name      string         `json:"name"`
	Scene     bool           `json:"scene,omitempty"` // 是场景，gender 是室内、室外
	Gender    string         `json:"gender"`
	Style     string         `json:"style"`
	Age       int            `json:"age"`
	Voice     string         `json:"voice"`
	Tags      []string       `json:"tags"`
	Voices    []library.File `json:"voices"`
	Clips     []string       `json:"clips"` // 每段声线显示的文件名，和本机的一样
	Owner     string         `json:"owner"`
	OwnerName string         `json:"ownerName"`
	Created   int64          `json:"created"`
	Updated   int64          `json:"updated"`
	CanEdit   bool           `json:"canEdit"`
	Mine      bool           `json:"mine"`     // 自己创建的，或者上传过里面的造型
	Projects  []string       `json:"projects"` // 哪些项目在用，项目标记
	Holders   []holderView   `json:"holders"`
	Safe      bool           `json:"safe"`  // 管理员的电脑已经收全
	Saves     int            `json:"saves"` // 有几个人下载了
	Local     string         `json:"local"` // 本机：saved 存着，part 只存了一部分造型，old 存着旧的一版，leaving 等管理员收全后删掉，空的是没存
	Auto      bool           `json:"auto"`  // 本机自动存，不用点下载
	Job       *jobView       `json:"job"`   // 正在存到本机
	Size      int64          `json:"size"`  // 原图一共多大
}

type lookView struct {
	ID        string                    `json:"id"`
	Asset     string                    `json:"asset"`
	Name      string                    `json:"name"`
	Tags      []string                  `json:"tags"`
	Prompt    string                    `json:"prompt,omitempty"` // 场景变体的提示词
	PromptZh  string                    `json:"promptZh,omitempty"`
	Files     map[string][]library.File `json:"files"`
	Owner     string                    `json:"owner"`
	OwnerName string                    `json:"ownerName"`
	Created   int64                     `json:"created"`
	Updated   int64                     `json:"updated"`
	CanEdit   bool                      `json:"canEdit"`
	Mine      bool                      `json:"mine"`
	Local     string                    `json:"local"`  // 本机：saved 存着，leaving 等管理员收全后删掉，空的是没存
	Rated     bool                      `json:"rated"`  // 参加评分
	Head      *rating.Cell              `json:"head"`   // 人像分，还没上榜是空的
	Mood      *rating.Cell              `json:"mood"`   // 氛围分
	Body      *rating.Cell              `json:"body"`   // 全身分
	Scores    map[string]picScore       `json:"scores"` // 图位/哈希 -> 这张图的分数
}

type projectBrief struct {
	Ref    string   `json:"ref"`
	Name   string   `json:"name"`
	PID    string   `json:"pid"`    // 自己参加的才有
	Old    bool     `json:"old"`    // 旧项目，只有名字
	Active bool     `json:"active"` // 正在进行：自己或者见过的人，审片里还有这个项目
	People []string `json:"people"`
}

type personView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Code   string `json:"code"`
	Online bool   `json:"online"`
}

type libraryView struct {
	Me struct {
		personView
		Admin bool `json:"admin"`
	} `json:"me"`
	Readonly bool           `json:"readonly"` // 只用浏览器来看的，见 library_site.go
	Ready    bool           `json:"ready"`
	NeedHome bool           `json:"needHome"` // 还没选「资产库」文件夹放在哪
	Error    string         `json:"error"`
	Home     string         `json:"home"`
	Trash    string         `json:"trash"` // 废纸篓还是回收站
	OS       string         `json:"os"`
	Low      bool           `json:"low"`         // 磁盘快满了，自动存的停下了
	Sight    bool           `json:"sight"`       // 这台电脑能认图，见 sight.go
	Describe bool           `json:"describe"`    // 能看图写标签：自己能写，或者管理员的电脑在线，见 describe.go
	Notice   string         `json:"notice"`      // 要告诉用户、看过就收起来的话，和审片顶部的是同一句，见 notice.go
	AdminOn  bool           `json:"adminOnline"` // 管理员的电脑在线
	Assets   []assetView    `json:"assets"`
	Looks    []lookView     `json:"looks"`
	Projects []projectBrief `json:"projects"`
	People   []personView   `json:"people"` // 见过的人，分配创建人时选
	Notes    []noteView     `json:"notes"`  // 通知，见 library_names.go
}

func (a *App) pickProof(pj *Project, asset, author string) string {
	return mac(pj.key, "library-pick", asset, author)[:32]
}

// validPick 核对一条选用是不是项目里的人或者管理员写的。自己不在那个项目里时核对不了，照样显示。
func (a *App) validPick() func(p *library.Pick) bool {
	mine := map[string]*Project{}
	for _, pj := range a.active() {
		mine[pj.linkRef()] = pj
	}
	return func(p *library.Pick) bool {
		pj := mine[p.Ref]
		return pj == nil || p.By == libraryAdmin || p.Proof == a.pickProof(pj, p.Asset, p.By)
	}
}

func (a *App) libraryView() *libraryView {
	v := &libraryView{Trash: platform.TrashName, OS: runtime.GOOS, Assets: []assetView{}, Looks: []lookView{}, Projects: []projectBrief{}, People: []personView{}, Notes: []noteView{}}
	me := a.me().ID
	v.Me.personView = personView{me, a.config().Nickname, store.DeviceCode(me), true}
	v.Me.Admin = a.isLibraryAdmin()
	v.Home, v.Notice, v.Sight = a.config().LibraryDir, a.notice.text(), platform.CanLook
	l := a.lib
	l.mu.Lock()
	lib, files := l.lib, l.files
	v.Error, v.Low = l.err, l.low
	jobs := map[string]jobView{}
	for id, j := range l.jobs {
		jobs[id] = jobView{min(j.got, j.total), j.total, j.err}
	}
	for _, id := range l.asked {
		if _, ok := jobs[id]; !ok {
			jobs[id] = jobView{}
		}
	}
	l.mu.Unlock()
	v.NeedHome, v.Ready = v.Home == "", lib != nil

	online, people := map[string]bool{me: true}, map[string]string{}
	running := map[string]string{} // 别人审片里现在有的项目，名称以这里的为准
	for _, d := range a.peers.Snapshot() {
		online[d.ID] = d.Online
		for _, p := range d.projects {
			running[p.Ref] = p.Name
		}
		if d.Name != "" {
			people[d.ID] = d.Name
		}
	}
	v.AdminOn = online[libraryAdmin]
	v.Describe = a.describer.sees() || v.AdminOn && !a.isLibraryAdmin()
	for _, pj := range a.active() {
		b := projectBrief{Ref: pj.linkRef(), Name: pj.config().Name, PID: pj.id, Active: true, People: []string{v.Me.Name}}
		for _, p := range pj.peers() {
			b.People = append(b.People, p.Name)
			if people[p.ID] == "" {
				people[p.ID] = p.Name
			}
		}
		v.Projects = append(v.Projects, b)
	}
	if lib == nil {
		return v
	}
	s := lib.State()
	name := func(id, old string) string { return cmp.Or(people[id], s.Names[id], old, store.DeviceCode(id)) }
	people[me] = v.Me.Name

	for ref, title := range s.Old {
		v.Projects = append(v.Projects, projectBrief{Ref: ref, Name: title, Old: true, People: []string{}})
	}
	scores := a.scores()
	using := map[string][]string{}
	for ref, assets := range s.Picked(a.validPick()) {
		known := slices.ContainsFunc(v.Projects, func(p projectBrief) bool { return p.Ref == ref })
		for id := range assets {
			using[id] = append(using[id], ref)
			if !known {
				v.Projects, known = append(v.Projects, projectBrief{Ref: ref, Name: cmp.Or(running[ref], s.ProjectName(ref)), Active: running[ref] != "", People: []string{}}), true
			}
		}
	}
	for _, x := range s.Shown() {
		av := assetView{
			ID: x.ID, Code: x.Code, Name: x.Name, Scene: x.Scene, Gender: x.Gender, Style: x.Style, Age: x.Age, Voice: x.Voice, Tags: orEmpty(x.Tags), Voices: orEmpty(x.Voices),
			Owner: x.Owner, OwnerName: name(x.Owner, x.OwnerName), Created: x.Created, Updated: x.Updated,
			CanEdit: s.CanEdit(me, x.Owner), Mine: s.Uploaded(me, x.ID), Projects: orEmpty(using[x.ID]),
			Holders: []holderView{}, Safe: s.Safe(x.ID), Saves: x.Saves, Auto: a.keeps(s, x),
		}
		slices.Sort(av.Projects)
		if files != nil {
			av.Clips = files.VoiceNames(x)
		}
		for id, h := range x.Holders {
			part := s.PartOf(x.ID, h)
			av.Holders = append(av.Holders, holderView{id, name(id, h.Name), h.Have == s.DigestFor(x.ID, part), h.Have == "" || len(part) > 0, online[id]})
		}
		slices.SortFunc(av.Holders, func(x, y holderView) int { return cmp.Or(strings.Compare(x.Name, y.Name), strings.Compare(x.ID, y.ID)) })
		for _, f := range s.FilesOf(x.ID) {
			av.Size += f.Size
		}
		h, holds := x.Holders[me]
		skip := s.PartOf(x.ID, h)
		switch {
		case holds && h.Have == s.DigestFor(x.ID, skip) && len(skip) > 0:
			av.Local = "part"
		case holds && h.Have == s.DigestFor(x.ID, skip):
			av.Local = "saved"
		case holds:
			av.Local = "old"
		case x.Left[me] && files.Folder(x.ID) != "":
			av.Local = "leaving"
		}
		if j, ok := jobs[x.ID]; ok {
			av.Job = &j
		}
		v.Assets = append(v.Assets, av)
		for _, k := range s.LooksOf(x.ID) {
			lv := lookView{
				ID: k.ID, Asset: x.ID, Name: k.Name, Tags: orEmpty(k.Tags), Prompt: k.Prompt, PromptZh: k.PromptZh, Files: map[string][]library.File{},
				Owner: k.Owner, OwnerName: name(k.Owner, k.OwnerName), Created: k.Created, Updated: k.Updated,
				CanEdit: s.CanEditLook(me, k), Mine: k.Owner == me,
			}
			if (holds || x.Left[me] || av.Auto) && files.HasLook(k) {
				lv.Local = "saved"
				if x.Left[me] || skip[k.ID] {
					lv.Local = "leaving"
				}
			}
			for _, slot := range library.Slots {
				lv.Files[slot.Key] = orEmpty(k.Files[slot.Key])
			}
			lv.fillScores(scores, x, k)
			v.Looks = append(v.Looks, lv)
		}
	}
	v.Notes = a.libraryNotes(s, name)
	slices.SortFunc(v.Assets, func(x, y assetView) int {
		return cmp.Or(cmp.Compare(y.Created, x.Created), strings.Compare(x.ID, y.ID))
	})
	slices.SortFunc(v.Looks, func(x, y lookView) int { return cmp.Or(cmp.Compare(x.Created, y.Created), strings.Compare(x.ID, y.ID)) })
	slices.SortFunc(v.Projects, func(x, y projectBrief) int {
		return cmp.Or(strings.Compare(x.Name, y.Name), strings.Compare(x.Ref, y.Ref))
	})
	for id := range s.Names {
		if people[id] == "" {
			people[id] = s.Names[id]
		}
	}
	for id, n := range people {
		v.People = append(v.People, personView{id, n, store.DeviceCode(id), online[id]})
	}
	slices.SortFunc(v.People, func(x, y personView) int { return cmp.Or(strings.Compare(x.Name, y.Name), strings.Compare(x.ID, y.ID)) })
	return v
}

func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return slices.Clone(list)
}

func (a *App) apiLibrary(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("f") { // 有人正看着
		a.libPush.pageWatched()
	}
	writeTagged(w, r, a.libraryView())
}

// writeTagged 回应一份资料，和对方手上的一样时回 304。
func writeTagged(w http.ResponseWriter, r *http.Request, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		httpErr(w, err, http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(data)
	tag := `"` + hex.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(data)
}

// ---- 上传 ----

func (a *App) apiLibraryStage(w http.ResponseWriter, r *http.Request) {
	_, files := a.lib.now()
	if files == nil {
		httpErr(w, errNoLibrary, http.StatusServiceUnavailable)
		return
	}
	kind := "image/"
	if r.URL.Query().Get("kind") == "audio" {
		kind = "audio/"
	}
	f, err := files.Stage(r.Body, cmp.Or(r.URL.Query().Get("name"), "未命名"), kind, maxImageFile)
	if err != nil {
		io.Copy(io.Discard, io.LimitReader(r.Body, maxImageFile)) // 收完再说，不然浏览器看到的是连接断开
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	a.lib.mu.Lock()
	if len(a.lib.staged) >= maxStaged {
		clear(a.lib.staged)
	}
	a.lib.staged[f.Hash] = f
	a.lib.mu.Unlock()
	writeJSON(w, f)
}

var errStaleFile = errors.New("有图片已经失效了，请重新选择后再保存")

// known 把网页说的文件换成程序自己知道的：刚上传的，或者 has 里已经有的（这项资产自己现在用着的，比如沿用头部）。
// 名称可以改，别的不听网页的，也不听别的资产里写的：那可能是有人故意写错的。
func (a *App) known(has, list []library.File) ([]library.File, error) {
	_, files := a.lib.now()
	var out []library.File
	for _, x := range list {
		a.lib.mu.Lock()
		f, fresh := a.lib.staged[x.Hash]
		a.lib.mu.Unlock()
		if i := slices.IndexFunc(has, func(h library.File) bool { return h.Hash == x.Hash }); i >= 0 {
			f = has[i]
		} else if !fresh {
			return nil, errStaleFile
		} else if _, ok := files.Path(x.Hash); !ok { // 上传以后隔了很久，或者被清掉了
			return nil, errStaleFile
		}
		f.Name = cmp.Or(store.CleanName(x.Name, 200), f.Name)
		out = append(out, f)
	}
	return out, nil
}

// ---- 新建、修改 ----

type assetBody struct {
	Name     string         `json:"name"`
	Gender   string         `json:"gender"`
	Style    string         `json:"style"`
	Age      int            `json:"age"`
	Voice    string         `json:"voice"`
	Tags     []string       `json:"tags"`
	Voices   []library.File `json:"voices"`
	Look     lookBody       `json:"look"`     // 只在新建时用
	Projects []string       `json:"projects"` // 新建时一起选用到这些项目
	Owner    string         `json:"owner"`    // 管理员新建时可以直接写成别人的
	Updated  int64          `json:"updated"`  // 修改时，网页看到的是哪一版
	Scene    bool           `json:"scene"`    // 只在新建时用：建的是场景
	Ask      bool           `json:"ask"`      // 名字有人用时，请对方让出来，见 library_names.go
}

type lookBody struct {
	Asset    string                    `json:"asset"`
	Name     string                    `json:"name"`
	Tags     []string                  `json:"tags"`
	Prompt   string                    `json:"prompt"` // 场景变体的提示词
	PromptZh string                    `json:"promptZh"`
	Files    map[string][]library.File `json:"files"`
	Owner    string                    `json:"owner"` // 管理员新增时可以直接写成别人的
	Updated  int64                     `json:"updated"`
}

var errChanged = errors.New("刚刚有人改过这条内容，已为你刷新，请确认后再保存")

func checkText(label, s string, limit int, must bool) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case must && s == "":
		return "", fmt.Errorf("请填写%s", label)
	case utf8.RuneCountInString(s) > limit:
		return "", fmt.Errorf("%s最多 %d 个字", label, limit)
	}
	return store.CleanName(s, limit), nil
}

func (a *App) fillAsset(d *library.AssetData, b assetBody, scene bool) (err error) {
	label, traits, lack := "资产名", genders, "请选择性别"
	if scene {
		label, traits, lack = "场景名", places, "请选择室内或室外"
		b.Age, b.Voice, b.Voices = 0, "", nil
	}
	if d.Name, err = checkText(label, b.Name, maxAssetName, true); err != nil {
		return err
	}
	if d.Voice, err = checkText("声线", b.Voice, 100, false); err != nil {
		return err
	}
	switch {
	case !slices.Contains(traits, b.Gender):
		return errors.New(lack)
	case !slices.Contains(styles, b.Style):
		return errors.New("请选择画风")
	case b.Age < 0 || b.Age > 9999:
		return errors.New("年龄不对")
	case len(b.Voices) > 10:
		return errors.New("声线试听最多 10 段")
	}
	d.Gender, d.Style, d.Age, d.Tags = b.Gender, b.Style, b.Age, b.Tags
	d.Voices, err = a.known(d.Voices, b.Voices)
	return err
}

// fillLook 把网页交来的造型填进 d，是资产 id 的。这项资产现在有的图可以沿用。
func (a *App) fillLook(s *library.State, id string, d *library.LookData, b lookBody, scene bool) (err error) {
	has, before := s.FilesOf(id), d.Files
	label := "造型名"
	if scene { // 变体里的图都在一起，不分图位
		label, b.Files = "变体名", map[string][]library.File{"mood": b.Files["mood"]}
		if len(b.Files["mood"]) == 0 {
			return errors.New("请上传一张图")
		}
		if d.Prompt, err = checkText("提示词", b.Prompt, library.MaxPrompt, false); err != nil {
			return err
		}
		if d.PromptZh, err = checkText("提示词", b.PromptZh, library.MaxPrompt, false); err != nil {
			return err
		}
	}
	if d.Name, err = checkText(label, b.Name, 80, true); err != nil {
		return err
	}
	d.Tags, d.Files = b.Tags, map[string][]library.File{}
	n := 0
	for _, slot := range library.Slots {
		list := b.Files[slot.Key]
		if len(list) == 0 {
			continue
		}
		if slot.Key != "mood" && len(list) > 1 {
			return fmt.Errorf("%s只能放一张", slot.Name)
		}
		if d.Files[slot.Key], err = a.known(has, list); err != nil {
			return err
		}
		if err := onlyHere(s, id, slot.Key, before[slot.Key], list, scene); err != nil {
			return err
		}
		n += len(list)
	}
	if len(d.Files["headFront"])+len(d.Files["mood"]) == 0 {
		return errors.New("每套造型至少保留一张头部正视图或氛围图")
	}
	if n > maxPics {
		return errTooMany
	}
	return nil
}

// onlyHere：头部正视图、氛围图和全身图要评分，同一张图不能同时放在两项资产的同一种图位里。已经放着的不管。
// 场景只和场景比，角色只和角色比。
func onlyHere(s *library.State, id, slot string, before, list []library.File, scene bool) error {
	if slot != "headFront" && slot != "mood" && slot != "bodyTurn" {
		return nil
	}
	for _, f := range list {
		same := func(x library.File) bool { return x.Hash == f.Hash }
		if slices.ContainsFunc(before, same) {
			continue
		}
		for _, other := range s.Users(f.Hash) {
			x := s.Assets[other]
			if other == id || x.Scene != scene {
				continue
			}
			for _, l := range s.LooksOf(other) {
				if slices.ContainsFunc(l.Files[slot], same) {
					return fmt.Errorf("「%s」这张图已经在「%s」里了", f.Name, x.Name)
				}
			}
		}
	}
	return nil
}

func (a *App) personName(s *library.State, id string) string {
	if id == a.me().ID {
		return a.config().Nickname
	}
	for _, d := range a.peers.Snapshot() {
		if d.ID == id && d.Name != "" {
			return d.Name
		}
	}
	return libName(s, id)
}

// ownerOf 是新建的东西记在谁名下，没有写明时是自己。
func (a *App) ownerOf(id string) (string, error) {
	if me := a.me().ID; id == "" || id == me {
		return me, nil
	}
	if !a.isLibraryAdmin() || !store.ValidDeviceID(id) {
		return "", errors.New("只有管理员可以替别人新建")
	}
	return id, nil
}

// sceneFree：同一个场景只建一个，光线、布置不同的是它的变体。
func sceneFree(s *library.State, id, name string) error {
	for _, x := range s.Shown() {
		if x.Scene && x.ID != id && library.NameKey(x.Name) == library.NameKey(name) {
			return fmt.Errorf("已经有「%s」这个场景了，请到里面新增变体，或者换个名字", x.Name)
		}
	}
	return nil
}

func (a *App) createAsset(b assetBody) (id, look string, err error) {
	me := a.me().ID
	look = library.NewLookID(me)
	err = a.libCommit(func(s *library.State) ([]library.Change, error) {
		id = s.NewAssetID(me)
		owner, err := a.ownerOf(b.Owner)
		if err != nil {
			return nil, err
		}
		d := library.AssetData{Owner: owner, OwnerName: a.personName(s, owner)}
		if err := a.fillAsset(&d, b, b.Scene); err != nil {
			return nil, err
		}
		var ask []library.Change
		first := firstLook
		if b.Scene {
			first, err = library.FirstVariant, sceneFree(s, id, d.Name)
		} else {
			ask, err = a.settleName(s, id, &d, b.Ask)
		}
		if err != nil {
			return nil, err
		}
		b.Look.Name = cmp.Or(strings.TrimSpace(b.Look.Name), first)
		k := library.LookData{Asset: id, Owner: owner, OwnerName: d.OwnerName}
		if err := a.fillLook(s, id, &k, b.Look, b.Scene); err != nil {
			return nil, err
		}
		kind := library.KindAsset
		if b.Scene {
			kind = library.KindScene
		}
		out := append([]library.Change{{Kind: kind, Key: id, Data: d}, {Kind: library.KindLook, Key: look, Data: k}}, ask...)
		for _, p := range b.Projects {
			to, err := a.targetIn(s, p)
			if err != nil {
				return nil, errors.New("有项目已经不在了，请重新选择")
			}
			out = append(out, a.pick(to, id, true))
		}
		return out, nil
	})
	return id, look, err
}

// pickTarget 是要分配到的项目。pj 是空的时候，是管理员替自己没参加的项目分配。
type pickTarget struct {
	ref, name string
	pj        *Project
}

// findTarget 按 pid 或 ref 找要分配到的项目。
func (a *App) findTarget(id string) (pickTarget, error) {
	lib, _ := a.lib.now()
	if lib == nil {
		return pickTarget{}, errNoLibrary
	}
	return a.targetIn(lib.State(), id)
}

func (a *App) targetIn(s *library.State, id string) (pickTarget, error) {
	if pj := a.project(id); pj != nil {
		return pickTarget{pj.linkRef(), pj.config().Name, pj}, nil
	}
	if name := s.Old[id]; name != "" {
		return pickTarget{ref: id, name: name}, nil
	}
	if a.isLibraryAdmin() {
		for _, d := range a.peers.Snapshot() {
			for _, p := range d.projects {
				if p.Ref == id {
					return pickTarget{ref: p.Ref, name: p.Name}, nil
				}
			}
		}
	}
	return pickTarget{}, errors.New("这个项目已经退出了，或者没有人在做了")
}

func (a *App) pick(to pickTarget, asset string, on bool) library.Change {
	me, proof := a.me().ID, ""
	if to.pj != nil {
		proof = a.pickProof(to.pj, asset, me)
	}
	return library.Change{Kind: library.KindPick, Key: library.PickKey(to.ref, asset, me),
		Data: library.PickData{Project: to.name, On: on, Proof: proof}}
}

var (
	errTooMany = fmt.Errorf("一套最多 %d 张图", maxPics)
	errNoAsset = errors.New("这项资产已经不在了，请刷新")
	errNoLook  = errors.New("这一套已经不在了，请刷新")
	errNotMine = errors.New("只有创建人和管理员可以修改")
	errAdmin   = errors.New("只有管理员可以操作")
)

func shownAsset(s *library.State, id string) *library.Asset {
	if x := s.Assets[id]; x != nil && !x.Purged {
		return x
	}
	return nil
}

func shownLook(s *library.State, id string) *library.Look {
	if l := s.Looks[id]; l != nil && !l.Purged && shownAsset(s, l.Asset) != nil {
		return l
	}
	return nil
}

func (a *App) editAsset(id string, b assetBody) error {
	return a.libCommit(func(s *library.State) ([]library.Change, error) {
		x := shownAsset(s, id)
		switch {
		case x == nil:
			return nil, errNoAsset
		case !s.CanEdit(a.me().ID, x.Owner):
			return nil, errNotMine
		case b.Updated != 0 && b.Updated != x.Updated:
			return nil, errChanged
		}
		d := x.AssetData
		if err := a.fillAsset(&d, b, x.Scene); err != nil {
			return nil, err
		}
		var ask []library.Change
		if d.Name != x.Name {
			var err error
			if x.Scene {
				err = sceneFree(s, id, d.Name)
			} else {
				ask, err = a.settleName(s, id, &d, b.Ask)
			}
			if err != nil {
				return nil, err
			}
		}
		return append([]library.Change{{Kind: x.Kind(), Key: id, Data: d}}, ask...), nil
	})
}

func (a *App) addLook(b lookBody) (id string, err error) {
	me := a.me().ID
	id = library.NewLookID(me)
	err = a.libCommit(func(s *library.State) ([]library.Change, error) {
		x := shownAsset(s, b.Asset)
		if x == nil {
			return nil, errNoAsset
		}
		owner, err := a.ownerOf(b.Owner)
		if err != nil {
			return nil, err
		}
		d := library.LookData{Asset: b.Asset, Owner: owner, OwnerName: a.personName(s, owner)}
		if err := a.fillLook(s, b.Asset, &d, b, x.Scene); err != nil {
			return nil, err
		}
		return []library.Change{{Kind: library.KindLook, Key: id, Data: d}}, nil
	})
	return id, err
}

func (a *App) editLook(id string, b lookBody) error { return a.editLooks([]lookEdit{{id, b}}) }

type lookEdit struct {
	ID string `json:"id"`
	lookBody
}

// editLooks 一次改几套造型，要么都改好，要么都不改：把图从一套挪到另一套时用，免得挪到一半。
func (a *App) editLooks(list []lookEdit) error {
	return a.libCommit(func(s *library.State) (out []library.Change, err error) {
		for _, b := range list {
			l := shownLook(s, b.ID)
			switch {
			case l == nil:
				return nil, errNoLook
			case !s.CanEditLook(a.me().ID, l):
				return nil, errors.New("只有创建人、上传人和管理员可以修改")
			case b.Updated != 0 && b.Updated != l.Updated:
				return nil, errChanged
			}
			d := l.LookData
			if err := a.fillLook(s, l.Asset, &d, b.lookBody, s.Assets[l.Asset].Scene); err != nil {
				return nil, err
			}
			out = append(out, library.Change{Kind: library.KindLook, Key: b.ID, Data: d})
		}
		return out, nil
	})
}

// ---- 下载、清理 ----

func holdOff(asset, me string) library.Change {
	return library.Change{Kind: library.KindHold, Key: library.HoldKey(asset, me), Data: library.HoldData{}}
}

// errAlwaysKept：管理员的电脑不能只清理本机的。
var errAlwaysKept = errors.New("管理员的电脑存着全部资产，是最后的备份，不能只清理本机的")

// keep 把一项资产、或者里面的一套造型存到本机（on），或者清理本机存着的。资产库里的不受影响。
func (a *App) keep(id string, on bool) error {
	lib, _ := a.lib.now()
	if lib == nil {
		return errNoLibrary
	}
	s, me := lib.State(), a.me().ID
	asset := id
	l := shownLook(s, id)
	if l != nil {
		asset = l.Asset
	} else if shownAsset(s, id) == nil {
		return errNoAsset
	}
	if !on && a.isLibraryAdmin() {
		return errAlwaysKept
	}
	off := false // 整项都不要了
	err := a.libCommit(func(s *library.State) ([]library.Change, error) {
		x := shownAsset(s, asset)
		if x == nil {
			return nil, errNoAsset
		}
		h, holds := x.Holders[me]
		if !on && !holds && !a.keeps(s, x) {
			return nil, nil // 本来就没存
		}
		skip := s.PartOf(asset, h)
		all := library.Skip{}
		for _, k := range s.LooksOf(asset) {
			all = all.With(k.ID)
		}
		switch {
		case l == nil && on: // 整项都要
			if len(skip) == 0 {
				return nil, nil // 没存过的，存全了再写记录
			}
			skip = nil
		case l != nil && on: // 只要这一套；已经存着几套的，加上它
			if !holds && !a.keeps(s, x) {
				skip = all
			}
			skip = skip.Without(l.ID)
			if holds && !h.Skip[l.ID] {
				return nil, nil
			}
		case l != nil:
			skip = skip.With(l.ID)
			off = len(skip) == len(all)
		default:
			off = true
		}
		if off {
			return []library.Change{holdOff(asset, me)}, nil
		}
		have := ""
		if !on && h.Have == s.DigestFor(asset, s.PartOf(asset, h)) {
			have = s.DigestFor(asset, skip) // 只是少了一套，剩下的还是全的
		}
		return []library.Change{a.hold(s, asset, have, skip)}, nil
	})
	if err == nil && (on || off) {
		err = a.lib.askDownload(asset, on)
	}
	a.lib.wake()
	return err
}

// stopKeep 是取消正在进行的下载：已经存好的造型留着，一套都没有的就当没下载过。
func (a *App) stopKeep(id string) error {
	lib, files := a.lib.now()
	if lib == nil {
		return errNoLibrary
	}
	if err := a.lib.askDownload(id, false); err != nil {
		return err
	}
	defer a.lib.wake()
	return a.libCommit(func(s *library.State) ([]library.Change, error) {
		x := shownAsset(s, id)
		if x == nil {
			return nil, errNoAsset
		}
		skip, some := library.Skip{}, false
		for _, l := range s.LooksOf(id) {
			if one := len(files.Missing(s, id, others(s, l))); one > 0 || !files.HasLook(l) {
				skip = skip.With(l.ID)
			} else {
				some = true
			}
		}
		switch _, holds := x.Holders[a.me().ID]; {
		case some:
			return []library.Change{a.hold(s, id, s.DigestFor(id, skip), skip)}, nil
		case holds:
			return []library.Change{holdOff(id, a.me().ID)}, nil
		}
		return nil, nil
	})
}

// others 是除了 l 以外的造型。
func others(s *library.State, l *library.Look) library.Skip {
	out := library.Skip{}
	for _, k := range s.LooksOf(l.Asset) {
		if k != l {
			out = out.With(k.ID)
		}
	}
	return out
}

// purge 是从资产库里删除，创建人和管理员能做。项目正在用的资产，创建人不能删，免得别人的项目里突然少了演员。
// 自己电脑上的那份移到废纸篓；别人下载过的先留着，问他要不要清理，见 answerGone。
func (a *App) purge(id string) error {
	me := a.me().ID
	return a.libCommit(func(s *library.State) ([]library.Change, error) {
		if l := shownLook(s, id); l != nil {
			switch {
			case !s.CanEditLook(me, l):
				return nil, errNotYours
			case len(s.LooksOf(l.Asset)) == 1:
				return nil, errors.New("只剩这一套了，请直接删除整项")
			}
		} else {
			x := shownAsset(s, id)
			switch {
			case x == nil:
				return nil, errNoAsset
			case !s.CanEdit(me, x.Owner):
				return nil, errNotYours
			}
			if !a.isLibraryAdmin() {
				for ref, assets := range s.Picked(a.validPick()) {
					if name, ok := assets[id]; ok {
						return nil, fmt.Errorf("项目「%s」正在用这项资产，请先从项目里移出，或者请管理员删除", cmp.Or(a.refName(ref), name))
					}
				}
			}
		}
		return []library.Change{{Kind: library.KindPurge, Key: id, Data: library.PurgeData{On: true}}}, nil
	})
}

var errNotYours = errors.New("只有创建人和管理员可以删除")

// mergeScenes 把几个场景并成一个，不用重传：together 时图都加进变体 look，否则各自的变体搬过来。标签合在一起，并完的删掉。
func (a *App) mergeScenes(into, look string, from []string, together bool) error {
	me := a.me().ID
	return a.libCommit(func(s *library.State) ([]library.Change, error) {
		x := shownAsset(s, into)
		if x == nil || !x.Scene {
			return nil, errNoAsset
		}
		if !s.CanEdit(me, x.Owner) {
			return nil, errNotMine
		}
		l := shownLook(s, look)
		if together && (l == nil || l.Asset != into) {
			return nil, errNoLook
		}
		d := x.AssetData
		d.Tags = slices.Clone(d.Tags)
		var pics []library.File
		if together {
			pics = slices.Clone(l.Files["mood"])
		}
		names := map[string]bool{}
		for _, k := range s.LooksOf(into) {
			names[library.NameKey(k.Name)] = true
		}
		var moved, out []library.Change
		for _, id := range from {
			y := shownAsset(s, id)
			switch {
			case y == nil || !y.Scene:
				return nil, errNoAsset
			case id == into:
				return nil, errors.New("不能和自己合并")
			case !s.CanEdit(me, y.Owner):
				return nil, fmt.Errorf("「%s」是 %s 的，只有创建人和管理员可以合并", y.Name, a.personName(s, y.Owner))
			}
			rest := slices.DeleteFunc(slices.Clone(y.Tags), func(t string) bool { return slices.Contains(d.Tags, t) })
			for _, k := range s.LooksOf(id) {
				if together {
					for _, f := range k.Files["mood"] {
						if !slices.ContainsFunc(pics, func(p library.File) bool { return p.Hash == f.Hash }) {
							pics = append(pics, f)
						}
					}
					rest = append(rest, k.Tags...)
					continue
				}
				v := k.LookData
				v.Asset, v.Tags = into, append(slices.Clone(k.Tags), rest...) // 只有它有的标签跟着变体走
				for n := 2; names[library.NameKey(v.Name)]; n++ {
					v.Name = fmt.Sprintf("%s %d", k.Name, n)
				}
				names[library.NameKey(v.Name)] = true
				moved = append(moved, library.Change{Kind: library.KindLook, Key: library.NewLookID(me), Data: v})
			}
			if together {
				d.Tags = append(d.Tags, rest...)
			}
			using, err := a.swapPicks(s, id, into)
			if err != nil {
				return nil, err
			}
			out = append(append(out, using...), library.Change{Kind: library.KindPurge, Key: id, Data: library.PurgeData{On: true}})
		}
		switch {
		case len(out) == 0:
			return nil, errors.New("请选择要并进来的场景")
		case len(pics) > maxPics:
			return nil, errTooMany
		case together:
			k := l.LookData
			k.Files = map[string][]library.File{"mood": pics}
			moved = []library.Change{{Kind: x.Kind(), Key: into, Data: d}, {Kind: library.KindLook, Key: look, Data: k}}
		}
		return append(moved, out...), nil
	})
}

// swapPicks 让正在用资产 old 的项目改用 into。
func (a *App) swapPicks(s *library.State, old, into string) (out []library.Change, err error) {
	for ref, assets := range s.Picked(a.validPick()) {
		name, ok := assets[old]
		if !ok {
			continue
		}
		to, err := a.targetIn(s, ref)
		if err != nil {
			if !a.isLibraryAdmin() {
				return nil, fmt.Errorf("项目「%s」正在用「%s」，请先从项目里移出，或者请管理员合并", cmp.Or(a.refName(ref), name), s.Assets[old].Name)
			}
			continue
		}
		if _, has := assets[into]; !has {
			out = append(out, a.pick(to, into, true))
		}
	}
	return out, nil
}

// refName 是自己参加的项目现在的名称。
func (a *App) refName(ref string) string {
	for _, pj := range a.active() {
		if pj.linkRef() == ref {
			return pj.config().Name
		}
	}
	return ""
}

// giveTo 是管理员分配创建人。原来由前一个创建人上传的造型一起换，新创建人的电脑会自动存一份。
func (a *App) giveTo(ids []string, owner string) error {
	switch {
	case !a.isLibraryAdmin():
		return errAdmin
	case !store.ValidDeviceID(owner):
		return errors.New("请选择创建人")
	case len(ids) == 0:
		return errors.New("请先选择资产")
	}
	return a.libCommit(func(s *library.State) ([]library.Change, error) {
		name := a.personName(s, owner)
		var out []library.Change
		for _, id := range ids {
			x := shownAsset(s, id)
			if x == nil {
				return nil, errNoAsset
			}
			if x.Owner == owner {
				continue
			}
			for _, l := range s.LooksOf(id) {
				if l.Owner == x.Owner {
					d := l.LookData
					d.Owner, d.OwnerName = owner, name
					out = append(out, library.Change{Kind: library.KindLook, Key: l.ID, Data: d})
				}
			}
			d := x.AssetData
			d.Owner, d.OwnerName = owner, name
			out = append(out, library.Change{Kind: x.Kind(), Key: id, Data: d})
		}
		return out, nil
	})
}

// ---- 项目选用 ----

// pickAssets 给一个项目选用、移出资产。project 是自己参加的项目；管理员也可以给项目标记，替自己没参加的项目分配。
func (a *App) pickAssets(project string, add, remove []string) error {
	to, err := a.findTarget(project)
	if err != nil {
		return err
	}
	return a.libCommit(func(s *library.State) ([]library.Change, error) {
		now := s.Picked(a.validPick())[to.ref]
		for _, id := range slices.Concat(add, remove) {
			if x := shownAsset(s, id); x != nil && s.Old[to.ref] != "" && !s.CanEdit(a.me().ID, x.Owner) {
				return nil, errors.New("旧项目只有资产的创建人和管理员能改")
			}
		}
		names := map[string]bool{}
		for id := range now {
			if !slices.Contains(remove, id) {
				names[s.Assets[id].Name] = true
			}
		}
		var out []library.Change
		for _, id := range remove {
			if _, ok := now[id]; ok && !slices.Contains(add, id) {
				out = append(out, a.pick(to, id, false))
			}
		}
		for _, id := range add {
			x := shownAsset(s, id)
			if x == nil {
				return nil, errNoAsset
			}
			if _, ok := now[id]; ok {
				continue
			}
			if names[x.Name] {
				return nil, fmt.Errorf("同一个项目里不能有两项都叫「%s」的资产，请只选一项，或先改名", x.Name)
			}
			names[x.Name] = true
			out = append(out, a.pick(to, id, true))
		}
		return out, nil
	})
}

// editOld 是管理员新建、改名、删除旧项目。ref 是空的时候是新建。删除以后，资产都还在，只是不再属于它。
func (a *App) editOld(ref, name string, gone bool) (string, error) {
	if !a.isLibraryAdmin() {
		return "", errAdmin
	}
	name, err := checkText("项目名", name, store.MaxProjectName, !gone)
	if err != nil {
		return "", err
	}
	fresh := ref == ""
	if fresh {
		ref = library.NewOldRef()
	}
	return ref, a.libCommit(func(s *library.State) ([]library.Change, error) {
		if !fresh && s.Old[ref] == "" {
			return nil, errors.New("这个旧项目已经不在了，请刷新")
		}
		if gone {
			name = s.Old[ref]
		} else {
			for other, title := range s.Old {
				if other != ref && title == name {
					return nil, fmt.Errorf("已经有叫「%s」的旧项目了", name)
				}
			}
			if name == s.Old[ref] {
				return nil, nil
			}
		}
		return []library.Change{{Kind: library.KindOld, Key: ref, Data: library.OldData{Name: name, Gone: gone}}}, nil
	})
}

// ---- 图片、音频 ----

func (a *App) apiLibraryThumb(w http.ResponseWriter, r *http.Request) {
	_, files := a.lib.now()
	if files == nil {
		httpErr(w, errNoLibrary, http.StatusServiceUnavailable)
		return
	}
	hash := r.PathValue("hash")
	if !files.HasThumb(hash) { // 刚同步到资料、小图还没来
		for _, d := range a.peers.Snapshot() {
			if !d.Online || a.lib.lacks(d.ID, hash) {
				continue
			}
			data, err := a.libBytes(r.Context(), d, "/peer/library/thumb/"+hash, thumbLimit)
			if err == nil && files.PutThumb(hash, data) == nil {
				break
			}
		}
	}
	serveThumb(files, w, r)
}

// apiLibraryFile 给网页看原图、放声线。本机没有的先从有的人那里取来，核对过内容才给，放在暂存里，过一天清掉。
func (a *App) apiLibraryFile(w http.ResponseWriter, r *http.Request) {
	lib, files := a.lib.now()
	if lib == nil {
		httpErr(w, errNoLibrary, http.StatusServiceUnavailable)
		return
	}
	s, hash := lib.State(), r.PathValue("hash")
	users := s.Users(hash)
	if len(users) == 0 {
		http.Error(w, "没有这个文件", http.StatusNotFound)
		return
	}
	path, ok := files.Path(hash)
	if !ok {
		err := errNoSource
		if free, e := freeSpace(files.Root()); e == nil && free < 1<<30 {
			err = errors.New("磁盘快满了，看不了原图")
		} else {
			err = a.viewOriginal(r.Context(), s, files, users, hash)
		}
		if path, ok = files.Path(hash); !ok {
			if err == nil {
				err = errNoSource
			}
			w.Header().Set("Cache-Control", "no-store")
			httpErr(w, err, http.StatusServiceUnavailable)
			return
		}
	}
	cacheForever(w)
	w.Header().Set("Content-Type", library.TypeOf(path))
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	serveOriginal(w, r, path)
}

// viewOriginal 取一张只是看看的原图。几项资产都用到它时，一项一项地找谁有。
func (a *App) viewOriginal(ctx context.Context, s *library.State, files *library.Files, users []string, hash string) (err error) {
	for _, id := range users {
		for _, f := range s.FilesOf(id) {
			if f.Hash != hash {
				continue
			}
			for {
				if err = a.fetchOriginal(s, files, id, f); !errors.Is(err, errBusy) {
					break
				}
				select { // 正在取，等它取完
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(200 * time.Millisecond):
				}
			}
			if err == nil {
				return nil
			}
		}
	}
	return err
}

func (a *App) apiLibraryOpen(w http.ResponseWriter, r *http.Request) {
	_, files := a.lib.now()
	if files == nil {
		httpErr(w, errNoLibrary, http.StatusServiceUnavailable)
		return
	}
	dir := filepath.Join(files.Root(), library.SavedDir)
	if id := r.PathValue("id"); id == "home" {
		dir = files.Root()
	} else if id != "all" {
		if dir = files.Folder(id); dir == "" {
			httpErr(w, errors.New("这项资产没有存在本机"), http.StatusNotFound)
			return
		}
	}
	reply(w, platform.OpenFolder(dir))
}

// ---- 登记 ----

func (a *App) libraryAPI(api *http.ServeMux) {
	// post 登记一个改动：读请求、做事、回应 {"ok":true} 或者 out 返回的东西
	post := func(path string, h func(r *http.Request, body *bytes.Reader) (any, error)) {
		api.HandleFunc("POST /api/library/"+path, func(w http.ResponseWriter, r *http.Request) {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			var out any
			if err == nil {
				out, err = h(r, bytes.NewReader(data))
			}
			switch {
			case err != nil:
				reply(w, err)
			case out != nil:
				writeJSON(w, out)
			default:
				reply(w, nil)
			}
		})
	}
	api.HandleFunc("GET /api/library", a.apiLibrary)
	api.HandleFunc("POST /api/library/home", a.apiLibraryHome) // 「资产库」文件夹放在哪，见 library_folder.go
	api.HandleFunc("POST /api/library/stage", a.apiLibraryStage)
	api.HandleFunc("GET /api/library/thumb/{hash}", a.apiLibraryThumb)
	api.HandleFunc("GET /api/library/file/{hash}", a.apiLibraryFile)
	api.HandleFunc("POST /api/library/open/{id}", a.apiLibraryOpen)
	post("assets", func(_ *http.Request, body *bytes.Reader) (any, error) {
		b, err := decode[assetBody](body)
		if err != nil {
			return nil, err
		}
		id, look, err := a.createAsset(b)
		return map[string]string{"id": id, "look": look}, err
	})
	post("assets/{id}", func(r *http.Request, body *bytes.Reader) (any, error) {
		b, err := decode[assetBody](body)
		if err != nil {
			return nil, err
		}
		return nil, a.editAsset(r.PathValue("id"), b)
	})
	post("looks", func(_ *http.Request, body *bytes.Reader) (any, error) {
		b, err := decode[lookBody](body)
		if err != nil {
			return nil, err
		}
		id, err := a.addLook(b)
		return map[string]string{"id": id}, err
	})
	post("looks-together", func(_ *http.Request, body *bytes.Reader) (any, error) {
		list, err := decode[[]lookEdit](body)
		if err == nil && len(list) != 2 {
			err = errors.New("请求不对")
		}
		if err != nil {
			return nil, err
		}
		return nil, a.editLooks(list)
	})
	post("looks/{id}", func(r *http.Request, body *bytes.Reader) (any, error) {
		b, err := decode[lookBody](body)
		if err != nil {
			return nil, err
		}
		return nil, a.editLook(r.PathValue("id"), b)
	})
	type small struct {
		On       bool `json:"on"`
		Stop     bool
		IDs      []string `json:"ids"`
		Owner    string   `json:"owner"`
		Project  string   `json:"project"`
		Add      []string `json:"add"`
		Remove   []string `json:"remove"`
		Name     string   `json:"name"`
		Gone     bool     `json:"gone"`
		Look     string   `json:"look"`
		Together bool     `json:"together"`
	}
	act := func(path string, h func(id string, b small) error) {
		post(path, func(r *http.Request, body *bytes.Reader) (any, error) {
			b, err := decode[small](body)
			if err != nil {
				return nil, err
			}
			return nil, h(r.PathValue("id"), b)
		})
	}
	act("keep/{id}", func(id string, b small) error {
		if b.Stop {
			return a.stopKeep(id)
		}
		return a.keep(id, b.On)
	})
	act("gone/{id}", func(id string, b small) error { defer a.checkInbox(); return a.answerGone(id, b.On) })
	act("purge/{id}", func(id string, _ small) error { return a.purge(id) })
	act("owner", func(_ string, b small) error { return a.giveTo(b.IDs, b.Owner) })
	act("merge/{id}", func(id string, b small) error { return a.mergeScenes(id, b.Look, b.IDs, b.Together) })
	act("picks", func(_ string, b small) error { return a.pickAssets(b.Project, b.Add, b.Remove) })
	post("old", func(_ *http.Request, body *bytes.Reader) (any, error) {
		b, err := decode[small](body)
		if err != nil {
			return nil, err
		}
		ref, err := a.editOld("", b.Name, false)
		return map[string]string{"ref": ref}, err
	})
	act("old/{id}", func(ref string, b small) error { _, err := a.editOld(ref, b.Name, b.Gone); return err })
	act("ask/{id}", func(id string, _ small) error { defer a.checkInbox(); return a.refuseName(id) })
	act("notes", func(_ string, b small) error { defer a.checkInbox(); return a.libPush.read(b.IDs) })
	a.libraryAdminAPI(api, post)
	a.sightAPI(api)
}

func decode[T any](body *bytes.Reader) (v T, err error) {
	if err = json.NewDecoder(body).Decode(&v); err != nil {
		err = errors.New("请求不对，请刷新页面再试")
	}
	return v, err
}

// folderSize 是一个文件夹里有多少文件、占多大。
func folderSize(dir string) (size int64, n int) {
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if st, err := d.Info(); err == nil {
				size, n = size+st.Size(), n+1
			}
		}
		return nil
	})
	return size, n
}
