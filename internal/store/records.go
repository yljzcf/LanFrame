package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	reRecordID  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	reImageName = regexp.MustCompile(`^[0-9a-f]{64}\.(png|jpg|gif|webp)$`)
	reTempName  = regexp.MustCompile(`\.[0-9a-f]{8}\.tmp$`) // 见 writeFile
)

const (
	draftKeep = 7 * 24 * time.Hour // 传上来还没发布的图片留这么久：写到一半去开会、隔几天再接着写，都还在
	tempKeep  = 24 * time.Hour     // 写到一半留下的临时文件，超过这么久一定没有人在写了
)

// Stroke 是画在画面上的一笔，坐标是相对画面宽高的 0~1。
type Stroke struct {
	Kind   string       `json:"kind"` // pen | arrow | rect | text
	Color  string       `json:"color"`
	Width  float64      `json:"width"` // 相对 1000 像素宽画面的线宽
	Points [][2]float64 `json:"points"`
	Text   string       `json:"text,omitempty"`
}

type Content struct {
	Frame       int      `json:"frame"`
	Seconds     float64  `json:"seconds"`
	Text        string   `json:"text"`
	Strokes     []Stroke `json:"strokes,omitempty"`
	Shot        string   `json:"shot,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	Mentions    []string `json:"mentions,omitempty"` // @ 了谁：设备 ID
}

type VideoRef struct {
	FP        string  `json:"fp"`
	Name      string  `json:"name"`
	Owner     string  `json:"owner"`
	OwnerName string  `json:"ownerName"`
	FPS       float64 `json:"fps"`
}

// Record 是同步的最小单位，一条记录一个文件，只增不改。
// 删除批注也是新增一条 delete 记录。
type Record struct {
	ID         string    `json:"id"`
	Project    string    `json:"project"` // 属于哪个项目（项目标记，见 project.go），别的项目的记录不收
	Type       string    `json:"type"`    // create | edit | delete
	Ann        string    `json:"ann"`     // 批注 ID，等于 create 记录的 ID
	Clock      int64     `json:"clock"`
	Time       int64     `json:"time"`
	Author     string    `json:"author"`
	AuthorName string    `json:"authorName"`
	Video      *VideoRef `json:"video,omitempty"`
	Content    *Content  `json:"content,omitempty"`
	ReplyTo    string    `json:"replyTo,omitempty"` // 回复：被回复的批注 ID（只在 create 记录里）
	Quote      *Quote    `json:"quote,omitempty"`   // 回复时带上被回复的内容，原批注删了也有上下文
	Sig        string    `json:"sig,omitempty"`
}

type Quote struct {
	Author     string `json:"author"`
	AuthorName string `json:"authorName"`
	Text       string `json:"text"`
}

type RecordStub struct {
	ID   string `json:"id"`
	Ann  string `json:"ann"`
	Type string `json:"type"`
}

type HistItem struct {
	Time    int64   `json:"time"`
	Content Content `json:"content"`
}

type AnnView struct {
	ID         string     `json:"id"`
	Author     string     `json:"author"`
	AuthorName string     `json:"authorName"`
	Owner      string     `json:"owner"`
	Created    int64      `json:"created"`
	Content    Content    `json:"content"`
	History    []HistItem `json:"history"`
	CanEdit    bool       `json:"canEdit"`
	ReplyTo    string     `json:"replyTo,omitempty"`
	Quote      *Quote     `json:"quote,omitempty"`
}

type DeletedView struct {
	Ann        string `json:"ann"`
	AuthorName string `json:"authorName"`
	Time       int64  `json:"time"`
}

type Store struct {
	notice string // 打开时修过坏掉的文件，要告诉用户的话
	frozen bool   // 正在换共享文件夹，不再收新的，见 Freeze

	mu       sync.Mutex
	unread   map[string]bool // 读不出来、或者坏了的记录文件（ID）。不知道它们用到哪些图片，补回来之前不清理图片
	drafts   map[string]bool // 传上来还没发布的图片，只记这次运行里的
	dir      string
	project  string // 项目标记
	boot     string // 每次打开都不同，见 Boot
	info     *ProjectInfo
	recs     map[string]*Record
	deleted  map[string]*Record // 批注 ID -> 有效的删除记录
	order    []string           // 按收下的先后排的记录 ID，第 n 条收下以后就是第 n 版，见 Since
	maxClock int64

	imgMu   sync.Mutex
	checked map[string]time.Time // 内容核对过的图片 -> 核对时文件的修改时间，见 CheckImage
}

// Notice 是打开时修过坏掉的文件以后，要告诉用户的话；没有时是空的。
func (s *Store) Notice() string { return s.notice }

// Open 打开一个项目的共享文件夹里的批注。project 是项目标记，只加载、只收下这个项目的记录。
func Open(shareDir, project string) (*Store, error) {
	// 共享文件夹本身不存在时不能替用户建（比如移动硬盘没接上，会在本机建出一个同名空文件夹）
	if st, err := os.Stat(shareDir); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fs.ErrNotExist
	}
	dir := syncDirOf(shareDir)
	info, err := ReadProjectInfo(shareDir)
	if err != nil && !errors.Is(err, ErrDamaged) {
		return nil, err
	}
	if info != nil && info.Project != project {
		return nil, &OtherProjectError{info.Name}
	}
	if info == nil {
		if err := CheckRecords(shareDir, project); err != nil {
			return nil, err
		}
	}
	info, notice, err := openInfo(dir)
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{"records", "images"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, err
		}
	}
	s := &Store{
		dir: dir, project: project, boot: RandomHex(8), info: info,
		recs: map[string]*Record{}, deleted: map[string]*Record{}, checked: map[string]time.Time{},
	}
	entries, err := os.ReadDir(filepath.Join(dir, "records"))
	if err != nil {
		return nil, err
	}
	s.notice, s.unread, s.drafts = notice, map[string]bool{}, map[string]bool{}
	var loaded []*Record
	var bad error
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		var r Record
		data, err := os.ReadFile(filepath.Join(dir, "records", e.Name()))
		if err == nil {
			err = json.Unmarshal(data, &r)
		}
		if err != nil {
			if ValidRecordID(id) {
				s.unread[id], bad = true, err
			}
			continue
		}
		if validateRecord(&r, project) != nil || id != r.ID {
			log.Printf("忽略无效的批注记录：%s", e.Name())
			continue
		}
		loaded = append(loaded, &r)
	}
	if n := len(s.unread); n > 0 {
		log.Printf("有 %d 条批注记录读不出来（%v），补回来之前不清理图片", n, bad)
	}
	// 先登记删除记录，再放其他记录，被删的批注不会再被加载回来
	sort.SliceStable(loaded, func(i, j int) bool { return loaded[i].Type == "delete" && loaded[j].Type != "delete" })
	for _, r := range loaded {
		if ok, _ := s.addLocked(r, false); !ok && s.deleted[r.Ann] != nil {
			os.Remove(s.RecordPath(r.ID))
		}
	}
	return s, nil
}

func validateRecord(r *Record, project string) error {
	if r.Project != project {
		return errors.New("不是这个项目的批注")
	}
	if !reRecordID.MatchString(r.ID) || !reRecordID.MatchString(r.Ann) {
		return errors.New("ID 格式不对")
	}
	if r.ReplyTo != "" && (r.Type != "create" || !reRecordID.MatchString(r.ReplyTo)) {
		return errors.New("回复记录不对")
	}
	switch r.Type {
	case "create":
		if r.ID != r.Ann || r.Video == nil || r.Content == nil || AuthorTag(r.Author) != r.Ann[:16] {
			return errors.New("create 记录不完整")
		}
	case "edit", "delete":
		// 只有作者本人能修改和删除，批注 ID 前半段就是作者标记
		if AuthorTag(r.Author) != r.Ann[:16] {
			return errors.New("只有作者本人能修改或删除批注")
		}
		if r.Type == "edit" && r.Content == nil {
			return errors.New("edit 记录没有内容")
		}
	default:
		return errors.New("未知的记录类型")
	}
	if r.Content != nil {
		for _, name := range append([]string{r.Content.Shot}, r.Content.Attachments...) {
			if name != "" && !reImageName.MatchString(name) {
				return errors.New("图片名不对")
			}
		}
		for _, id := range r.Content.Mentions {
			if !ValidDeviceID(id) {
				return errors.New("@ 的人不对")
			}
		}
	}
	if !verifyRecord(r) {
		return errors.New("签名无效")
	}
	return nil
}

// Validate 检查一条记录是不是这个项目的、完整的、由作者本人签名的。
func (r *Record) Validate(project string) error { return validateRecord(r, project) }

// ErrFrozen 表示正在换共享文件夹，写进来的带不过去。
var ErrFrozen = errors.New("正在更换共享文件夹，请稍等几秒再试")

// Freeze 让批注库停止或者恢复收新的记录和图片。返回以后，之前开始写的都已经写完了。
func (s *Store) Freeze(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = on
}

func (s *Store) isFrozen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frozen
}

// Add 校验并保存一条记录。返回 false 表示已存在或被拒绝（比如批注已被删除）。
func (s *Store) Add(r *Record) (bool, error) {
	if err := validateRecord(r, s.project); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return false, ErrFrozen
	}
	return s.addLocked(r, true)
}

func (s *Store) addLocked(r *Record, persist bool) (bool, error) {
	if _, ok := s.recs[r.ID]; ok {
		return false, nil
	}
	isDelete := r.Type == "delete"
	if s.deleted[r.Ann] != nil && !isDelete {
		return false, nil
	}
	if persist {
		data, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return false, err
		}
		if err := WriteFileAtomic(filepath.Join(s.dir, "records", r.ID+".json"), data); err != nil {
			return false, err
		}
		delete(s.unread, r.ID) // 坏掉的那份换成了好的
		for _, name := range r.images() {
			delete(s.drafts, name)
		}
	}
	s.recs[r.ID] = r
	if r.Clock > s.maxClock {
		s.maxClock = r.Clock
	}
	s.order = append(s.order, r.ID)
	if isDelete && s.deleted[r.Ann] == nil {
		s.deleted[r.Ann] = r
		if persist {
			s.purgeLocked(r.Ann)
		}
	}
	return true, nil
}

// images 是一条记录用到的图片：画面截图和附图。
func (r *Record) images() []string {
	if r.Content == nil {
		return nil
	}
	out := slices.Clone(r.Content.Attachments)
	if r.Content.Shot != "" {
		out = append(out, r.Content.Shot)
	}
	return out
}

// purgeLocked 清掉被删批注的所有版本，只留下删除记录。它用过的图片，没有别的批注在用的也马上删掉。
func (s *Store) purgeLocked(ann string) {
	var images []string
	for id, r := range s.recs {
		if r.Ann == ann && r.Type != "delete" {
			images = append(images, r.images()...)
			os.Remove(filepath.Join(s.dir, "records", id+".json"))
			delete(s.recs, id)
		}
	}
	if len(images) == 0 || len(s.unread) > 0 {
		return
	}
	used := s.referencedImagesLocked()
	for _, name := range images {
		if !used[name] && !s.drafts[name] {
			os.Remove(s.ImagePath(name))
		}
	}
}

// GC 定期清理写到一半留下的临时文件，和没有批注在用的图片。传上来还没发布的图片留 7 天。
// 翻文件夹时不占着锁：图片多、硬盘慢的时候，网页还要读批注。
func (s *Store) GC() {
	images := filepath.Join(s.dir, "images")
	for _, dir := range []string{s.dir, filepath.Join(s.dir, "records"), images} {
		for _, name := range oldFiles(dir, tempKeep, reTempName.MatchString) {
			os.Remove(filepath.Join(dir, name))
		}
	}
	s.reread()
	s.mu.Lock()
	unsure, used := len(s.unread) > 0, s.referencedImagesLocked()
	s.mu.Unlock()
	if unsure {
		return
	}
	idle := oldFiles(images, draftKeep, func(name string) bool { return ValidImageName(name) && !used[name] })
	if len(idle) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	used = s.referencedImagesLocked()
	for _, name := range idle { // 翻文件夹的时候可能又有人用上了，再看一眼
		if st, err := os.Stat(s.ImagePath(name)); err == nil && !used[name] && time.Since(st.ModTime()) > draftKeep {
			os.Remove(s.ImagePath(name))
		}
	}
}

// oldFiles 是一个文件夹里名字符合、超过 keep 没有动过的文件。
func oldFiles(dir string, keep time.Duration, match func(name string) bool) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !match(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > keep {
			out = append(out, e.Name())
		}
	}
	return out
}

// reread 再读一次打开时读不出来的记录：多半是那一刻正被别的程序占着，不用等重启就能补回来。
func (s *Store) reread() {
	s.mu.Lock()
	ids := slices.Collect(maps.Keys(s.unread))
	s.mu.Unlock()
	for _, id := range ids {
		var r Record
		data, err := os.ReadFile(s.RecordPath(id))
		if err == nil {
			err = json.Unmarshal(data, &r)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) { // 不在了的是用户自己删掉的，不用再等
			continue
		}
		s.mu.Lock()
		delete(s.unread, id)
		if r.ID == id && validateRecord(&r, s.project) == nil {
			switch ok, _ := s.addLocked(&r, false); {
			case ok && r.Type == "delete":
				s.purgeLocked(r.Ann)
			case !ok && s.deleted[r.Ann] != nil: // 这条批注已经删了
				os.Remove(s.RecordPath(id))
			}
		}
		s.mu.Unlock()
	}
}

func (s *Store) referencedImagesLocked() map[string]bool {
	used := map[string]bool{}
	for _, r := range s.recs {
		for _, name := range r.images() {
			used[name] = true
		}
	}
	return used
}

// MissingImages 是批注里用到、本机还没有的图片，新写的批注用到的在前。
func (s *Store) MissingImages() []string {
	s.mu.Lock()
	newest := map[string]int64{} // 图片 -> 用到它的最新一条记录
	for _, r := range s.recs {
		if r.Content == nil {
			continue
		}
		for _, name := range append([]string{r.Content.Shot}, r.Content.Attachments...) {
			if name != "" {
				newest[name] = max(newest[name], r.Clock)
			}
		}
	}
	s.mu.Unlock()
	if len(newest) == 0 {
		return nil
	}
	// 一次列出整个文件夹，比挨个看在不在快得多：每个同事每 10 秒都会来问一次还缺几张
	dir := filepath.Join(s.dir, "images")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		err = os.Mkdir(dir, 0o755) // 只是图片文件夹被删了，建回来再补。整个共享文件夹都不见了的话，这里建不成
	}
	if err != nil {
		return nil
	}
	for _, e := range entries {
		delete(newest, e.Name())
	}
	missing := slices.Collect(maps.Keys(newest))
	sort.Slice(missing, func(i, j int) bool {
		if a, b := newest[missing[i]], newest[missing[j]]; a != b {
			return a > b
		}
		return missing[i] < missing[j]
	})
	return missing
}

// NeedsImage 判断一张图片是不是批注里用到、本机还没有的。
func (s *Store) NeedsImage(name string) bool {
	if !ValidImageName(name) {
		return false
	}
	s.mu.Lock()
	used := false
	for _, r := range s.recs {
		if r.Content != nil && (r.Content.Shot == name || slices.Contains(r.Content.Attachments, name)) {
			used = true
			break
		}
	}
	s.mu.Unlock()
	if !used {
		return false
	}
	_, err := os.Stat(s.ImagePath(name))
	return errors.Is(err, fs.ErrNotExist)
}

// CheckImage 核对本机的一张图片：图片名就是内容的哈希，对不上说明存的时候断了电，或者被别的软件动过。
// 坏的删掉，当成缺的，程序会从同事那里补一份好的。读不出来的不算坏，原样留着。
// 核对过的记着，文件没变就不再读一遍。
func (s *Store) CheckImage(name string) error {
	if !ValidImageName(name) {
		return fs.ErrNotExist
	}
	path := s.ImagePath(name)
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	s.imgMu.Lock()
	at, ok := s.checked[name]
	s.imgMu.Unlock()
	if ok && at.Equal(st.ModTime()) {
		return nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != imageHash(name) {
		f.Close() // Windows 上开着的文件删不掉
		if now, err := os.Stat(path); err == nil && os.SameFile(st, now) {
			os.Remove(path)
			log.Printf("图片 %s 坏了，删掉重新从同事那里拿", name)
		}
		return ErrBadImage
	}
	s.imgMu.Lock()
	s.checked[name] = st.ModTime()
	s.imgMu.Unlock()
	return nil
}

func (s *Store) NextClock() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxClock++
	return s.maxClock
}

// Version 是记录的版本号，每收下一条加 1。
func (s *Store) Version() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.order))
}

// Boot 每次打开都不同。版本号只在同一次打开里说得通，同事问"第几版以后新增了哪些"时要带上它。
func (s *Store) Boot() string { return s.boot }

// Since 是第 ver 版以后收下、现在还在的记录，按收下的先后排，和现在的版本号。ver 是 0 时是全部。
func (s *Store) Since(ver int64) ([]RecordStub, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := int64(len(s.order))
	out := make([]RecordStub, 0, max(now-ver, 0))
	for _, id := range s.order[min(max(ver, 0), now):] {
		if r := s.recs[id]; r != nil { // 后来被删掉的批注不在了
			out = append(out, RecordStub{r.ID, r.Ann, r.Type})
		}
	}
	return out, now
}

func (s *Store) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.recs[id]
	return ok
}

func (s *Store) IsDeleted(ann string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleted[ann] != nil
}

func (s *Store) Get(id string) *Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recs[id]
}

func (s *Store) RecordPath(id string) string {
	return filepath.Join(s.dir, "records", id+".json")
}

func (s *Store) ImagePath(name string) string {
	return filepath.Join(s.dir, "images", name)
}

// PutImage 按内容哈希保存网页传上来的图片，相同的图片只存一份。已经有了的刷新一下时间，从现在起再留 7 天。
func (s *Store) PutImage(data []byte, ext string) (string, error) {
	if s.isFrozen() {
		return "", ErrFrozen
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:]) + "." + ext
	path, now := s.ImagePath(name), time.Now()
	good := s.CheckImage(name) == nil // 坏的会删掉，照样重新写一份
	s.mu.Lock()
	s.drafts[name] = true
	good = good && os.Chtimes(path, now, now) == nil // 拿着锁改，免得 GC 刚好在这时把它当成旧的删掉
	s.mu.Unlock()
	if good {
		return name, nil
	}
	return name, WriteFileAtomic(path, data)
}

// ErrBadImage 表示图片内容和名字对不上，是坏的。
var ErrBadImage = errors.New("图片内容和名字对不上")

// imageHash 是图片名里的哈希。
func imageHash(name string) string { return strings.SplitN(name, ".", 2)[0] }

// AddImage 保存从同事那里来的图片。图片名就是内容的哈希，对不上的不收。
func (s *Store) AddImage(name string, data []byte) error {
	sum := sha256.Sum256(data)
	if !ValidImageName(name) || hex.EncodeToString(sum[:]) != imageHash(name) {
		return ErrBadImage
	}
	if s.isFrozen() {
		return ErrFrozen
	}
	return WriteFileAtomic(s.ImagePath(name), data)
}

func sortRecords(rs []*Record) {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Clock != rs[j].Clock {
			return rs[i].Clock < rs[j].Clock
		}
		return rs[i].ID < rs[j].ID
	})
}

// Annotations 算出某个视频当前的批注：每条批注取作者最新的一次修改。
func (s *Store) Annotations(fp, me string) ([]AnnView, []DeletedView) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := []AnnView{}
	deleted := []DeletedView{}
	for ann, d := range s.deleted {
		if d.Video != nil && d.Video.FP == fp {
			deleted = append(deleted, DeletedView{ann, d.AuthorName, d.Time})
		}
	}
	byAnn := map[string][]*Record{}
	for _, r := range s.recs {
		if r.Type != "delete" {
			byAnn[r.Ann] = append(byAnn[r.Ann], r)
		}
	}
	// 回复记录保留原始签名。网页只收到仍有可见来源的引文，删除后不通过回复还原原文。
	type source struct{ root, author, text string }
	visible := make(map[source]bool)
	for ann, rs := range byAnn {
		c := s.recs[ann]
		if c == nil || c.Type != "create" || c.Video.FP != fp {
			continue
		}
		root := ann
		if c.ReplyTo != "" {
			root = c.ReplyTo
		}
		for _, r := range rs {
			if r.Author == c.Author && r.Content != nil {
				visible[source{root, c.Author, r.Content.Text}] = true
			}
		}
	}
	for ann, rs := range byAnn {
		create := s.recs[ann]
		if create == nil || create.Type != "create" || create.Video.FP != fp {
			continue
		}
		sortRecords(rs)
		v := AnnView{
			ID: ann, Author: create.Author, AuthorName: create.AuthorName,
			Owner: create.Video.Owner, Created: create.Time, Content: *create.Content,
			History: []HistItem{{create.Time, *create.Content}},
			ReplyTo: create.ReplyTo, Quote: create.Quote,
		}
		for _, r := range rs {
			if r.Type != "edit" || r.Author != create.Author {
				continue
			}
			c := *r.Content
			c.Frame, c.Seconds, c.Shot = create.Content.Frame, create.Content.Seconds, create.Content.Shot
			v.Content = c
			v.History = append(v.History, HistItem{r.Time, c})
		}
		if q := v.Quote; q != nil && (s.recs[v.ReplyTo] == nil || !visible[source{v.ReplyTo, q.Author, q.Text}]) {
			v.Quote = nil
		}
		v.CanEdit = me == create.Author
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Content.Frame != items[j].Content.Frame {
			return items[i].Content.Frame < items[j].Content.Frame
		}
		return items[i].Created < items[j].Created
	})
	sort.Slice(deleted, func(i, j int) bool { return deleted[i].Time < deleted[j].Time })
	return items, deleted
}

// AnnotatedFPs 是有批注（不算已删除的）的视频指纹。
func (s *Store) AnnotatedFPs() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for _, r := range s.recs {
		if r.Type == "create" {
			out[r.Video.FP] = true
		}
	}
	return out
}

// AnnotatedOf 是主人是 owner 的、有批注的文件：指纹 -> 批注里记的信息。
// 主人改过文件名的，几条批注里记的不一样，取最后写的那条。
func (s *Store) AnnotatedOf(owner string) map[string]VideoRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := map[string]*Record{}
	for _, r := range s.recs {
		if r.Type != "create" || r.Video.Owner != owner {
			continue
		}
		if old := last[r.Video.FP]; old == nil || r.Clock > old.Clock || (r.Clock == old.Clock && r.ID > old.ID) {
			last[r.Video.FP] = r
		}
	}
	out := make(map[string]VideoRef, len(last))
	for fp, r := range last {
		out[fp] = *r.Video
	}
	return out
}

// AnnCounts 是每个视频的批注和回复一共有多少条（不算已删除的）。
func (s *Store) AnnCounts() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[string]int{}
	for _, r := range s.recs {
		if r.Type == "create" {
			counts[r.Video.FP]++
		}
	}
	return counts
}
