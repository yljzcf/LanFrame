package library

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 「资产库」文件夹里的样子：
//
//	资产库/
//	├── 资产保存/      原图，可以直接拿去用（用户定的）
//	│   ├── 角色/      按 资产名/造型名 放
//	│   └── 场景/      按 场景名/变体名 放
//	├── 内部审片/      审片项目，见 app 的 library_folder.go
//	└── .资料/         程序用的：记录、小图、刚传上来和正在取的文件。复制整个「资产库」就是完整的备份
const (
	SavedDir  = "资产保存"
	roleDir   = "角色"
	sceneDir  = "场景"
	ReviewDir = "内部审片"
	metaDir   = ".资料"
	thumbDir  = "小图"
	stageDir  = "暂存"
	indexName = "位置.json"
	tmpName   = ".lan-正在放.tmp" // 句点开头，不会当成用户自己的文件
	voiceDir  = "声线试听"

	stageKeep = 24 * time.Hour // 传上来却没有提交的、取到一半不要了的，留这么久
)

// MetaDir 是记录放在哪。
func MetaDir(root string) string { return filepath.Join(root, metaDir) }

// spot 是一份原图放在哪。大小和修改时间没变，就当内容没变；变了要重新核对。
type spot struct {
	Hash  string `json:"hash"`
	Asset string `json:"asset"`
	At    string `json:"at"`  // 按名字该放在哪
	Rel   string `json:"rel"` // 实际放在哪。那个位置被用户自己的文件占着时，和 At 不一样
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

type index struct {
	// 资产的编号 -> 文件夹，例如“角色/林晚”；造型（场景的是变体）的编号 -> 里面的文件夹名。
	// 改名以后文件夹不跟着改，免得工程里的素材断开
	Folders map[string]string `json:"folders"`
	Spots   []spot            `json:"spots"`
}

// Files 管这台电脑上的原图和小图。
type Files struct {
	root string
	mu   sync.Mutex
	idx  index
	lost bool // 索引没了或者坏了，要按文件内容重新认一遍，见 Rebuild
}

// OpenFiles 打开「资产库」文件夹，没有就建好。
func OpenFiles(root string) (*Files, error) {
	f := &Files{root: root}
	for _, d := range []string{f.saved(), f.meta(thumbDir), f.meta(stageDir)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	err := store.LoadSafe(f.meta(indexName), func(data []byte) error {
		f.idx = index{}
		return json.Unmarshal(data, &f.idx)
	})
	if f.lost = errors.Is(err, fs.ErrNotExist) || errors.Is(err, store.ErrDamaged); err != nil && !f.lost {
		return nil, err
	}
	if f.idx.Folders == nil {
		f.idx.Folders = map[string]string{}
	}
	return f, nil
}

func (f *Files) Root() string  { return f.root }
func (f *Files) saved() string { return filepath.Join(f.root, SavedDir) }
func (f *Files) meta(names ...string) string {
	return filepath.Join(append([]string{f.root, metaDir}, names...)...)
}
func (f *Files) abs(rel string) string { return filepath.Join(f.saved(), filepath.FromSlash(rel)) }
func (f *Files) save() error {
	data, err := json.Marshal(f.idx)
	if err != nil {
		return err
	}
	return store.SaveSafe(f.meta(indexName), data)
}
func (f *Files) staged(hash string) string    { return f.meta(stageDir, hash) }
func (f *Files) ThumbPath(hash string) string { return f.meta(thumbDir, hash+".jpg") }

// PartPath 是正在从别人那里取的文件，取完核对过才算数，断了下次接着取。
func (f *Files) PartPath(hash string) string { return f.staged(hash) + ".part" }

// Sweep 清掉传上来没有提交、或者取到一半不要了的。keep 是还要用的：提交以后没来得及放好就关了机，隔几天再打开也不能丢。
func (f *Files) Sweep(keep map[string]bool) {
	list, _ := os.ReadDir(f.meta(stageDir))
	for _, e := range list {
		if keep[strings.TrimSuffix(e.Name(), ".part")] {
			continue
		}
		if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > stageKeep {
			os.Remove(f.meta(stageDir, e.Name()))
		}
	}
}

// Stage 收下一个上传的文件：算哈希、认类型、做小图，先放在暂存里，提交以后由 Place 放好。kind 是 image/ 或 audio/。
func (f *Files) Stage(r io.Reader, name, kind string, limit int64) (File, error) {
	tmp := f.meta(stageDir, "up-"+store.RandomHex(8))
	defer os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return File{}, err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(r, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return File{}, err
	case n > limit:
		return File{}, fmt.Errorf("「%s」超过 %d MB，请压缩后再传", name, limit>>20)
	case n == 0:
		return File{}, fmt.Errorf("「%s」是空的", name)
	}
	file := File{Hash: hex.EncodeToString(sum.Sum(nil)), Name: store.CleanName(name, 200), Size: n}
	if kind == "audio/" {
		head := make([]byte, 16)
		if in, err := os.Open(tmp); err == nil {
			io.ReadFull(in, head)
			in.Close()
		}
		if file.Mime = sniffAudio(head); file.Mime == "" {
			return File{}, fmt.Errorf("「%s」不是支持的音频，请用 MP3、WAV、M4A、AAC、OGG 或 FLAC", name)
		}
	} else {
		mime, w, h, thumb, err := readImage(tmp)
		if err != nil {
			return File{}, fmt.Errorf("「%s」%w", name, err)
		}
		t := sha256.Sum256(thumb)
		file.Mime, file.W, file.H, file.Thumb = mime, w, h, hex.EncodeToString(t[:])
		if err := f.PutThumb(file.Thumb, thumb); err != nil {
			return File{}, err
		}
	}
	if _, ok := f.Path(file.Hash); ok {
		return file, nil
	}
	return file, os.Rename(tmp, f.staged(file.Hash))
}

// PutThumb 存一张小图，内容和哈希对不上的不要。
func (f *Files) PutThumb(hash string, data []byte) error {
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != hash {
		return errors.New("小图的内容不对")
	}
	if f.HasThumb(hash) {
		return nil
	}
	return store.WriteFileAtomic(f.ThumbPath(hash), data)
}

func (f *Files) HasThumb(hash string) bool {
	if !reHash.MatchString(hash) {
		return false
	}
	_, err := os.Stat(f.ThumbPath(hash))
	return err == nil
}

// PutPart 核对取完的文件，对的转进暂存。
func (f *Files) PutPart(hash string) error {
	part := f.PartPath(hash)
	got, err := hashFile(part)
	if err != nil {
		return err
	}
	if got != hash {
		os.Remove(part)
		return errors.New("取到的文件内容不对")
	}
	return os.Rename(part, f.staged(hash))
}

func hashFile(path string) (string, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, in); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// Path 找一份内容没变过的原图。用户在访达里改过、删掉的不算。
func (f *Files) Path(hash string) (string, bool) {
	if !reHash.MatchString(hash) {
		return "", false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.find(hash)
}

func (f *Files) find(hash string) (string, bool) {
	for i := range f.idx.Spots {
		if s := &f.idx.Spots[i]; s.Hash == hash && f.intact(s) {
			return f.abs(s.Rel), true
		}
	}
	p := f.staged(hash)
	_, err := os.Stat(p)
	return p, err == nil
}

func (f *Files) intact(s *spot) bool {
	st, err := os.Stat(f.abs(s.Rel))
	if err != nil || st.Size() != s.Size {
		return false
	}
	if t := st.ModTime().UnixMilli(); t != s.MTime { // 被碰过，内容可能还是原来的
		if got, err := hashFile(f.abs(s.Rel)); err != nil || got != s.Hash {
			return false
		}
		s.MTime = t
	}
	return true
}

// Kept 判断一份原图是不是好好地放在「资产保存」里，只在暂存里的不算。
func (f *Files) Kept(hash string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.idx.Spots, func(sp spot) bool { return sp.Hash == hash && f.intact(&sp) })
}

// Missing 是这项资产在这台电脑上还缺的原图，不算 skip 里的造型。
func (f *Files) Missing(s *State, asset string, skip Skip) []File {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(s.FilesFor(asset, skip), func(x File) bool { _, ok := f.find(x.Hash); return ok })
}

// SweepThumbs 清掉没有用处的小图。keep 是现在用着的，刚上传、还没提交的也先留着。
func (f *Files) SweepThumbs(keep map[string]bool) {
	list, _ := os.ReadDir(f.meta(thumbDir))
	for _, e := range list {
		if keep[strings.TrimSuffix(e.Name(), ".jpg")] {
			continue
		}
		if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > stageKeep {
			os.Remove(f.meta(thumbDir, e.Name()))
		}
	}
}

// SavedFile 是放好的一份原图。Name 是在这项资产的文件夹里的路径。
type SavedFile struct{ Name, Path string }

// Saved 列出一项资产放好的原图，按名称排。complete 表示现在这一版都全了。
func (f *Files) Saved(s *State, asset string) (list []SavedFile, complete bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want, dir := map[string]bool{}, f.idx.Folders[asset]+"/"
	for _, x := range s.FilesOf(asset) {
		want[x.Hash] = true
	}
	have := map[string]bool{}
	for i := range f.idx.Spots {
		sp := &f.idx.Spots[i]
		if name, ok := strings.CutPrefix(sp.At, dir); ok && sp.Asset == asset && want[sp.Hash] && f.intact(sp) {
			list, have[sp.Hash] = append(list, SavedFile{name, f.abs(sp.Rel)}), true
		}
	}
	slices.SortFunc(list, func(a, b SavedFile) int { return strings.Compare(a.Name, b.Name) })
	return list, len(have) == len(want)
}

// Rebuild 在索引没了的时候，按内容把「资产保存」里的原图重新认出来，不然明明都在，却当成全部缺了。
func (f *Files) Rebuild(s *State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.lost {
		return nil
	}
	f.idx = index{Folders: map[string]string{}}
	// 只认名字和图位对得上的，每项资产只认图最多的那个文件夹：用户自己复制到别处的同样的图，仍然是他自己的
	found := map[string]map[string][]spot{} // 资产 -> 文件夹 -> 里面的图
	filepath.WalkDir(f.saved(), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || store.HiddenName(d.Name()) {
			return nil
		}
		rel, _ := filepath.Rel(f.saved(), p)
		rel = filepath.ToSlash(rel)
		folder, sub, file, ok := split(rel)
		st, err := d.Info()
		if err != nil || !ok {
			return nil
		}
		hash, err := hashFile(p)
		if err != nil {
			return nil
		}
		for _, asset := range s.users[hash] {
			ours := sub == voiceDir && slices.ContainsFunc(s.Assets[asset].Voices, func(v File) bool { return v.Hash == hash }) ||
				slices.ContainsFunc(s.LooksOf(asset), func(l *Look) bool { return l.has(hash, file) })
			if !ours || s.Assets[asset].Scene != strings.HasPrefix(folder, sceneDir+"/") {
				continue
			}
			if found[asset] == nil {
				found[asset] = map[string][]spot{}
			}
			found[asset][folder] = append(found[asset][folder], spot{Hash: hash, Asset: asset, At: rel, Rel: rel, Size: st.Size(), MTime: st.ModTime().UnixMilli()})
		}
		return nil
	})
	owned := map[string]bool{} // 一个文件夹只归一项资产
	for _, asset := range slices.Sorted(maps.Keys(found)) {
		best := ""
		for _, folder := range slices.Sorted(maps.Keys(found[asset])) {
			if !owned[folder] && (best == "" || len(found[asset][folder]) > len(found[asset][best])) {
				best = folder
			}
		}
		if best != "" {
			owned[best], f.idx.Folders[asset] = true, best
			f.idx.Spots = append(f.idx.Spots, found[asset][best]...)
		}
	}
	taken := map[string]bool{} // 哪个文件夹是哪套造型的，看里面的图对得上哪一套
	for asset := range f.idx.Folders {
		for _, l := range s.LooksOf(asset) {
			for _, sp := range f.idx.Spots {
				folder, sub, file, ok := split(sp.At)
				if sp.Asset == asset && ok && !taken[folder+"/"+sub] && l.has(sp.Hash, file) {
					f.idx.Folders[l.ID], taken[folder+"/"+sub] = sub, true
					break
				}
			}
		}
	}
	if err := f.save(); err != nil {
		return err
	}
	f.lost = false
	return nil
}

// 存到本机的文件叫 资产名_造型名_类型：HEAD 头部正视图，HEAD3 头部多视图，BODY、BODY3 是全身的，PIC1、PIC2… 是氛围图；
// 声线跟着资产走，叫 资产名_VOICE，第二段起是 VOICE2（用户定的）。前两段用的是文件夹名，改名以后不跟着变，免得工程里的素材断开。
// 0.8.10 以前叫“头部正视图.png”“氛围图_2.png”，见 Misnamed。
var (
	reCoded = regexp.MustCompile(`_(HEAD3?|BODY3?|PIC\d+|VOICE\d*)( \(\d+\))?$`)
	reDigit = regexp.MustCompile(`\d+$`)
)

func fileName(code string, parts ...string) string {
	for i, p := range parts { // 文件名最多 255 个字节
		for len(p) > 100 {
			_, n := utf8.DecodeLastRuneInString(p)
			p = p[:len(p)-n]
		}
		parts[i] = strings.TrimRight(p, ". ")
	}
	return strings.Join(append(parts, code), "_")
}

// slotOf 从文件名认出是哪个图位，新旧两种叫法都认，认不出来是空的。
func slotOf(file string) string {
	m := reCoded.FindStringSubmatch(strings.TrimSuffix(file, filepath.Ext(file)))
	for _, slot := range Slots {
		if m == nil && strings.HasPrefix(file, slot.Old) || m != nil && (m[1] == slot.Code || slot.Key == "mood" && reDigit.ReplaceAllString(m[1], "") == slot.Code) {
			return slot.Key
		}
	}
	return ""
}

// dir 是这项资产放在「资产保存」的哪个文件夹里。
func (a *Asset) dir() string {
	if a.Scene {
		return sceneDir
	}
	return roleDir
}

// split 把一个文件的位置拆成资产的文件夹、造型的文件夹和文件名。0.9.4 和更早的版本不分角色和场景，资产直接放在「资产保存」里。
func split(rel string) (folder, sub, file string, ok bool) {
	p := strings.Split(rel, "/")
	switch {
	case (p[0] == roleDir || p[0] == sceneDir) && len(p) == 4:
		return p[0] + "/" + p[1], p[2], p[3], true
	case len(p) == 3:
		return p[0], p[1], p[2], true
	}
	return "", "", "", false
}

func (f *Files) taken(folder string) bool {
	for _, x := range f.idx.Folders {
		if strings.EqualFold(x, folder) {
			return true
		}
	}
	return false
}

// Rehome 把 0.9.4 和更早的版本直接放在「资产保存」里的，整个文件夹挪进「角色」。用户自己放进去的文件也跟着走，文件名不变。
// 返回挪了几项。挪完就断了电、没来得及记下的，下次看到旧位置没有了、新位置有，就直接记上。
func (f *Files) Rehome(s *State) (moved int, first error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if first = f.unflat(s); first != nil {
		return 0, first
	}
	for _, id := range slices.Sorted(maps.Keys(f.idx.Folders)) {
		a, old := s.Assets[id], f.idx.Folders[id]
		if a == nil || strings.Contains(old, "/") || old == roleDir || old == sceneDir { // 资产正好叫“角色”“场景”的，留在原处
			continue
		}
		to := a.dir() + "/" + old
		_, gone := os.Lstat(f.abs(old))
		if _, err := os.Lstat(f.abs(to)); !errors.Is(gone, fs.ErrNotExist) || err != nil || f.taken(to) {
			to = a.dir() + "/" + f.free(a.dir(), old, "")
		}
		if gone == nil {
			err := os.MkdirAll(f.abs(a.dir()), 0o755)
			if err == nil {
				err = store.Rename(f.abs(old), f.abs(to), 2*time.Second)
			}
			if err != nil { // 正被别的程序占用，下次再挪
				first = cmp.Or(first, err)
				continue
			}
		}
		move := func(p *string) {
			if rest, ok := strings.CutPrefix(*p, old+"/"); ok {
				*p = to + "/" + rest
			}
		}
		for i := range f.idx.Spots {
			if sp := &f.idx.Spots[i]; sp.Asset == id {
				move(&sp.At)
				move(&sp.Rel)
			}
		}
		f.idx.Folders[id] = to
		if err := f.save(); err != nil {
			return moved, err
		}
		if gone == nil {
			moved++
		}
	}
	return moved, first
}

// unflat 改正 0.9.5 试用版的场景：那时图直接放在场景的文件夹里，同名的几个场景共用一个。
// 只忘掉文件夹的安排，图记着的位置不动，之后由 Place 挪进各自的文件夹。
func (f *Files) unflat(s *State) error {
	seen, changed := map[string]bool{}, false
	for _, id := range slices.Sorted(maps.Keys(f.idx.Folders)) {
		a, folder := s.Assets[id], f.idx.Folders[id]
		if a == nil || !a.Scene || !slices.ContainsFunc(f.idx.Spots, func(sp spot) bool { return sp.Asset == id && path.Dir(sp.At) == folder }) {
			continue
		}
		for _, l := range s.AllLooks(id) {
			delete(f.idx.Folders, l.ID)
		}
		if key := strings.ToLower(folder); seen[key] {
			delete(f.idx.Folders, id)
		} else {
			seen[key] = true
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return f.save()
}

// Misnamed 判断一项资产放好的文件里，有没有还是旧叫法、或者旧放法的。
func (f *Files) Misnamed(asset string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.idx.Spots, func(sp spot) bool {
		flat := strings.HasPrefix(sp.At, sceneDir+"/") && strings.Count(sp.At, "/") == 2 // 见 unflat
		return sp.Asset == asset && (flat || !reCoded.MatchString(strings.TrimSuffix(sp.At, filepath.Ext(sp.At))))
	})
}

// has 判断造型里有没有这张图，放在 file 这个文件名对应的图位。
func (l *Look) has(hash, file string) bool {
	return slices.ContainsFunc(l.Files[slotOf(file)], func(x File) bool { return x.Hash == hash })
}

// layout 算出这项资产的每张图该放在哪。needed 是用到的图，apart 是不归这里管的造型（skip 里的、已经删除的）的文件夹。
// naming 为真时，给还没有文件夹的造型起一个；否则 ok 是假的。
func (f *Files) layout(s *State, a *Asset, folder string, skip Skip, naming bool) (want map[string]File, needed map[string]bool, apart []string, ok bool) {
	want, needed, ok = map[string]File{}, map[string]bool{}, true
	for i, v := range a.Voices {
		needed[v.Hash] = true
		want[f.voiceAt(want, folder, i, v)] = v
	}
	for _, l := range s.AllLooks(a.ID) {
		if name := f.idx.Folders[l.ID]; name != "" && (l.Purged || skip[l.ID]) {
			apart = append(apart, folder+"/"+name+"/")
		}
	}
	for _, l := range s.LooksOf(a.ID) {
		if skip[l.ID] {
			continue
		}
		name := f.idx.Folders[l.ID]
		if name == "" && !naming {
			ok = false
			continue
		}
		if name == "" {
			name = f.lookFolder(s, l)
			f.idx.Folders[l.ID] = name
		}
		dir := folder + "/" + name
		for _, slot := range Slots {
			for i, x := range l.Files[slot.Key] {
				code := slot.Code
				if slot.Key == "mood" {
					code = fmt.Sprintf("PIC%d", i+1)
				}
				want[f.name(want, dir, fileName(code, path.Base(folder), name), mimes[x.Mime])] = x
				needed[x.Hash] = true
			}
		}
	}
	return want, needed, apart, ok
}

// voiceAt 是第 i 段声线该放在哪。
func (f *Files) voiceAt(want map[string]File, folder string, i int, v File) string {
	code := "VOICE"
	if i > 0 {
		code = fmt.Sprintf("VOICE%d", i+1)
	}
	return f.name(want, folder+"/"+voiceDir, fileName(code, path.Base(folder)), mimes[v.Mime])
}

// VoiceNames 是每段声线在网页上显示的文件名：存在本机的写本机的，没存的写存下来会叫什么。
func (f *Files) VoiceNames(a *Asset) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	folder := cmp.Or(f.idx.Folders[a.ID], SafeName(a.Name))
	want, out := map[string]File{}, []string{}
	for i, v := range a.Voices {
		at := f.voiceAt(want, folder, i, v)
		want[at] = v
		if k := slices.IndexFunc(f.idx.Spots, func(sp spot) bool { return sp.Asset == a.ID && sp.Hash == v.Hash }); k >= 0 {
			at = filepath.ToSlash(f.idx.Spots[k].Rel)
		}
		out = append(out, path.Base(at))
	}
	return out
}

// InPlace 判断现在这一版要的图是不是都已经在该在的位置，一个文件也不用动。比如创建人只是删了一套造型。
func (f *Files) InPlace(s *State, asset string, skip Skip) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, folder := s.Assets[asset], f.idx.Folders[asset]
	if a == nil || folder == "" {
		return false
	}
	want, _, apart, ok := f.layout(s, a, folder, skip, false)
	for _, sp := range f.idx.Spots {
		if sp.Asset != asset || slices.ContainsFunc(apart, func(dir string) bool { return strings.HasPrefix(sp.At, dir) }) {
			continue
		}
		x, listed := want[sp.At]
		if !listed || x.Hash != sp.Hash || !f.intact(&sp) {
			return false
		}
		delete(want, sp.At)
	}
	return ok && len(want) == 0
}

// Place 把这项资产的原图按名字放进「资产保存」。手上还没有的先跳过；换下来的不留，交给 trash 移到废纸篓。
// 不管 skip 里的和已经删除的造型：它们放好的文件留在原处，要不要清掉由 DropLook、ForgetLook 来做。
func (f *Files) Place(s *State, asset string, skip Skip, trash func(path string) error) error {
	a := s.Assets[asset]
	if a == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	folder := f.idx.Folders[asset]
	if folder == "" {
		if folder = f.orphan(s, a); folder == "" {
			folder = a.dir() + "/" + f.free(a.dir(), SafeName(a.Name), "")
		}
		f.idx.Folders[asset] = folder
	}
	want, needed, apart, _ := f.layout(s, a, folder, skip, true)
	complete := true
	for _, x := range want {
		if _, ok := f.find(x.Hash); !ok {
			complete = false
		}
	}
	// 先拿走换下来的，再放新的，位置才空得出来。新的还没收全时先不动旧的，免得两头都没有
	var stay []spot
	for _, sp := range f.idx.Spots {
		if x, ok := want[sp.At]; sp.Asset != asset || slices.ContainsFunc(apart, func(dir string) bool { return strings.HasPrefix(sp.At, dir) }) || ok && x.Hash == sp.Hash && f.intact(&sp) {
			stay = append(stay, sp)
			continue
		}
		if !f.intact(&sp) {
			continue // 用户挪走了、删了或者改过，以后就是他自己的
		}
		if !complete {
			stay = append(stay, sp)
			continue
		}
		var err error
		switch {
		case needed[sp.Hash] || s.usedElsewhere(sp.Hash, asset): // 只是换了图位、改了叫法，或者别的资产还在用：先放回暂存，再放到该在的位置
			err = store.Rename(f.abs(sp.Rel), f.staged(sp.Hash), 2*time.Second)
		default:
			err = trash(f.abs(sp.Rel))
		}
		if err != nil {
			return err
		}
	}
	f.idx.Spots = stay
	for at, x := range want {
		if slices.ContainsFunc(f.idx.Spots, func(sp spot) bool { return sp.Asset == asset && sp.At == at }) {
			continue
		}
		if got, err := hashFile(f.abs(at)); err == nil && got == x.Hash { // 上次放好了，还没记下就断了电
			if err := f.record(asset, at, at, x.Hash); err != nil {
				return err
			}
			continue
		}
		from, ok := f.find(x.Hash)
		if !ok {
			continue
		}
		rel := at
		if _, err := os.Lstat(f.abs(rel)); err == nil { // 用户自己的文件占着这个名字，不盖掉
			ext, dir := filepath.Ext(at), at[:strings.LastIndex(at, "/")]
			rel = dir + "/" + f.free(dir, strings.TrimSuffix(at[len(dir)+1:], ext), ext)
		}
		if err := f.put(from, rel, x); err != nil {
			return err
		}
		if err := f.record(asset, at, rel, x.Hash); err != nil {
			return err
		}
	}
	if err := f.save(); err != nil {
		return err
	}
	for _, x := range want { // 记下以后暂存的才不再需要，在这之前断电也找得到
		if slices.ContainsFunc(f.idx.Spots, func(sp spot) bool { return sp.Hash == x.Hash }) {
			os.Remove(f.staged(x.Hash))
		}
	}
	return nil
}

// orphan 找这项资产以前放好、却没有记下来的文件夹：刚放好就断了电，或者索引退回了上一份。
func (f *Files) orphan(s *State, a *Asset) string {
	name := SafeName(a.Name)
	folder := a.dir() + "/" + name
	if f.taken(folder) {
		return ""
	}
	for _, l := range s.LooksOf(a.ID) {
		for _, slot := range Slots {
			for _, x := range l.Files[slot.Key] {
				look := SafeName(l.Name)
				code := slot.Code
				if slot.Key == "mood" {
					code = "PIC1"
				}
				for _, base := range []string{fileName(code, name, look), slot.Old} {
					if got, err := hashFile(f.abs(path.Join(folder, look, base+mimes[x.Mime]))); err == nil && got == x.Hash {
						return folder
					}
				}
			}
		}
	}
	return ""
}

func (f *Files) record(asset, at, rel, hash string) error {
	st, err := os.Stat(f.abs(rel))
	if err != nil {
		return err
	}
	f.idx.Spots = append(f.idx.Spots, spot{Hash: hash, Asset: asset, At: at, Rel: rel, Size: st.Size(), MTime: st.ModTime().UnixMilli()})
	return nil
}

// lookFolder 是一套造型的文件夹名。同一项资产里两套同名的，各用各的文件夹。
func (f *Files) lookFolder(s *State, l *Look) string {
	base := SafeName(l.Name)
	if base == voiceDir {
		base += "_"
	}
	name := base
	for n := 2; ; n++ {
		if !slices.ContainsFunc(s.AllLooks(l.Asset), func(x *Look) bool { return x.ID != l.ID && strings.EqualFold(f.idx.Folders[x.ID], name) }) {
			return name
		}
		name = fmt.Sprintf("%s (%d)", base, n)
	}
}

// name 是一个文件放在哪，名字被占了就加编号。
func (f *Files) name(taken map[string]File, dir, base, ext string) string {
	rel := dir + "/" + base + ext
	for n := 2; ; n++ {
		if _, ok := taken[rel]; !ok {
			return rel
		}
		rel = fmt.Sprintf("%s/%s (%d)%s", dir, base, n, ext) // 两套造型同名
	}
}

// free 是文件夹里没被占用的名字。
func (f *Files) free(dir, base, ext string) string {
	name := base + ext
	for n := 2; ; n++ {
		_, err := os.Lstat(f.abs(dir + "/" + name))
		if errors.Is(err, fs.ErrNotExist) && !f.taken(dir+"/"+name) {
			return name
		}
		name = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
}

// put 放一份，先写成临时名字，写完再改名。暂存的那份先留着，等记下以后再删，见 Place。
func (f *Files) put(from, rel string, x File) error {
	to := f.abs(rel)
	dir := filepath.Dir(to)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, tmpName)
	os.Remove(tmp)
	switch {
	case platform.Clone(from, tmp) == nil: // 沿用的头部等同样的图，硬盘上只占一份
	case from == f.staged(x.Hash) && os.Link(from, tmp) == nil: // 暂存的马上会删掉，不用真的复制
	default:
		if err := copyFile(from, tmp); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, to)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// Folder 是这项资产在这台电脑上的文件夹，没有存过时是空的。
func (f *Files) Folder(asset string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := f.idx.Folders[asset]; n != "" {
		return f.abs(n)
	}
	return ""
}

// Drop 清理这台电脑上存着的一项资产。trash 把文件移到废纸篓。用户自己放进去的文件不动；别的资产还在用的图先放回暂存。
func (f *Files) Drop(s *State, asset string, trash func(path string) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	folder := f.idx.Folders[asset]
	if folder == "" {
		return nil
	}
	mine := func(sp *spot) bool { return sp.Asset == asset }
	if err := f.spare(s, asset, mine); err != nil {
		return err
	}
	if err := f.discard(folder, mine, trash); err != nil {
		return err
	}
	return f.leave(s, asset)
}

// discard 把 folder 里 mine 认得的文件移到废纸篓，没有别的东西时整个文件夹一起移。用户自己放进去的不动。
func (f *Files) discard(folder string, mine func(*spot) bool, trash func(path string) error) error {
	ours := map[string]bool{}
	for _, sp := range f.idx.Spots {
		if mine(&sp) && f.intact(&sp) {
			ours[filepath.Clean(f.abs(sp.Rel))] = true
		}
	}
	others := false
	filepath.WalkDir(f.abs(folder), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !ours[p] && !store.HiddenName(d.Name()) {
			others = true
		}
		return nil
	})
	gone := []string{f.abs(folder)}
	if others {
		gone = slices.Collect(maps.Keys(ours))
	}
	for _, p := range gone {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue // 用户自己先删掉了
		}
		if err := trash(p); err != nil {
			return err
		}
	}
	return nil
}

// HasLook 判断这台电脑上有没有放着这套造型的文件，删除了的造型也能问。
func (f *Files) HasLook(l *Look) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, mine := f.lookSpots(l)
	return mine != nil && slices.ContainsFunc(f.idx.Spots, func(sp spot) bool { return mine(&sp) })
}

// lookSpots 是一套造型的文件夹，和怎么认出里面是我们放的文件。没有放过时是空的。
func (f *Files) lookSpots(l *Look) (dir string, mine func(*spot) bool) {
	folder, name := f.idx.Folders[l.Asset], f.idx.Folders[l.ID]
	if folder == "" || name == "" {
		return "", nil
	}
	dir = folder + "/" + name
	return dir, func(sp *spot) bool { return sp.Asset == l.Asset && strings.HasPrefix(sp.At, dir+"/") }
}

// DropLook 清理这台电脑上存着的一套造型，移到废纸篓。
func (f *Files) DropLook(s *State, l *Look, trash func(path string) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	dir, mine := f.lookSpots(l)
	if mine == nil {
		return nil
	}
	if err := f.spare(s, l.Asset, mine); err != nil {
		return err
	}
	if err := f.discard(dir, mine, trash); err != nil {
		return err
	}
	return f.leaveLook(l, mine)
}

// ForgetLook 不再管这套造型的文件，文件留在原处，以后是用户自己的。
func (f *Files) ForgetLook(s *State, l *Look) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, mine := f.lookSpots(l)
	if mine == nil {
		return nil
	}
	if err := f.spare(s, l.Asset, mine); err != nil {
		return err
	}
	return f.leaveLook(l, mine)
}

func (f *Files) leaveLook(l *Look, mine func(*spot) bool) error {
	f.idx.Spots = slices.DeleteFunc(f.idx.Spots, func(sp spot) bool { return mine(&sp) })
	delete(f.idx.Folders, l.ID)
	return f.save()
}

// spare 给别的资产还在用、别处又没有的图，在暂存里留一份。mine 是要清掉的那些。
func (f *Files) spare(s *State, asset string, mine func(*spot) bool) error {
	for _, sp := range f.idx.Spots {
		if !mine(&sp) || !s.usedElsewhere(sp.Hash, asset) || !f.intact(&sp) ||
			slices.ContainsFunc(f.idx.Spots, func(o spot) bool { return !mine(&o) && o.Hash == sp.Hash && f.intact(&o) }) {
			continue
		}
		if _, err := os.Stat(f.staged(sp.Hash)); err == nil {
			continue
		}
		tmp := f.PartPath(sp.Hash)
		os.Remove(tmp)
		if platform.Clone(f.abs(sp.Rel), tmp) != nil {
			if err := copyFile(f.abs(sp.Rel), tmp); err != nil {
				return err
			}
		}
		if err := os.Rename(tmp, f.staged(sp.Hash)); err != nil {
			return err
		}
	}
	return nil
}

// leave 从索引里去掉一项资产。造型的文件夹名也不再记着。
func (f *Files) leave(s *State, asset string) error {
	delete(f.idx.Folders, asset)
	for _, l := range s.looks[asset] {
		delete(f.idx.Folders, l.ID)
	}
	f.idx.Spots = slices.DeleteFunc(f.idx.Spots, func(sp spot) bool { return sp.Asset == asset })
	return f.save()
}

// Forget 不再管这项资产的文件，文件留在原处，以后是用户自己的。
func (f *Files) Forget(s *State, asset string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.spare(s, asset, func(sp *spot) bool { return sp.Asset == asset }); err != nil {
		return err
	}
	return f.leave(s, asset)
}

// SafeName 是 Windows 和 macOS 都能用的文件名。
func SafeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimSpace(strings.TrimRight(s, ". "))
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	base, _, _ := strings.Cut(strings.ToLower(s), ".")
	if s == "" || strings.HasPrefix(s, ".") {
		return "未命名" + s
	}
	if len(base) >= 3 && (slices.Contains([]string{"con", "prn", "aux", "nul"}, base) || (len(base) == 4 && (base[:3] == "com" || base[:3] == "lpt") && base[3] >= '0' && base[3] <= '9')) {
		return "_" + s
	}
	return s
}
