package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"lanreview/internal/store"
)

// ---- 存到哪 ----

// backupRoot 是共享文件夹里的“备份”，从同事那里拿的东西都存在这里。共享文件夹打不开、不见了时返回原因。
func (pj *Project) backupRoot() (string, error) {
	if err := pj.checkShare(); err != nil {
		return "", err
	}
	return filepath.Join(pj.config().ShareDir, store.BackupDirName), nil
}

// makeBackupDir 建好“备份”里的一个文件夹（或者“备份”本身）；恢复自己的文件时是“分享”里的。从共享文件夹往下一级一级建，不用 MkdirAll：
// 共享文件夹被移走、改名以后，MkdirAll 会在原位置连它一起建出来，下次打开就是个空项目，看着像批注和文件全没了。
func (pj *Project) makeBackupDir(dir string) error {
	root, err := pj.backupRoot()
	if err != nil {
		return err
	}
	share := filepath.Dir(root)
	if !inside(root, dir) && !inside(filepath.Join(share, store.OutDirName), dir) {
		return errors.New(movedBackupMessage)
	}
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return nil
	}
	rel, err := filepath.Rel(share, dir)
	if err != nil {
		return err
	}
	at := share
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		at = filepath.Join(at, name)
		if err := os.Mkdir(at, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// backupPath 是从同事那里拿的文件存到本机的位置：共享文件夹/备份/来源/剩下的路径，source 是来源文件夹的名字。
// 对方“分享”里的去掉“分享”这一层；“备份/X/”里的（转手的备份）去掉前两层。每一段都清理成 Win 和 Mac 都能用的名字。
// rel 是对方共享文件夹里的相对路径。
func backupPath(root, source, rel string) string {
	parts := strings.Split(rel, "/")
	switch parts[0] {
	case store.BackupDirName:
		if len(parts) == 1 {
			return root // 选的是整个“备份”，里面已经按来源分好了
		}
		parts = parts[2:]
	case store.OutDirName:
		parts = parts[1:]
	}
	segs := []string{root, safeName(source)}
	for _, c := range parts {
		segs = append(segs, safeName(c))
	}
	return filepath.Join(segs...)
}

// placeFor 定下同事 p 的一个文件存到哪。对方自己的，存进记着的他那个文件夹（见 sources）；
// 转手的备份存进原主人的那个，origin 是原主人。owners 是对方说的“备份”里各个文件夹本来是谁的，没说的沿用他的文件夹名。
func (pj *Project) placeFor(root string, p Peer, owners map[string]string, rel string) (local, origin string, err error) {
	id, name := p.ID, p.Name
	if parts := strings.Split(rel, "/"); parts[0] == store.BackupDirName {
		if len(parts) == 1 {
			return root, "", nil
		}
		name = parts[1]
		if id = owners[name]; !store.ValidDeviceID(id) {
			id = ""
		}
		origin = id
	}
	if id != "" {
		if name, err = pj.getSources().folder(id, name); err != nil {
			return "", "", err
		}
	}
	return backupPath(root, name, rel), origin, nil
}

// Windows 不允许的文件名（不分大小写，带不带扩展名都不行）
var reservedNames = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

func init() {
	for i := 1; i <= 9; i++ {
		reservedNames[fmt.Sprintf("COM%d", i)] = true
		reservedNames[fmt.Sprintf("LPT%d", i)] = true
	}
}

// safeName 把对方的文件名改成在 Win 和 Mac 上都能用的名字：Mac 上允许的 ? * : " 等字符在 Windows 上不行，
// 结尾的句点和空格 Windows 会吞掉，CON、NUL 这类名字 Windows 不让建。
func safeName(name string) string {
	name = strings.TrimRight(reBadFileChars.ReplaceAllString(name, "_"), ". ")
	if name == "" {
		return "_"
	}
	if reservedNames[strings.ToUpper(strings.SplitN(name, ".", 2)[0])] {
		name = "_" + name
	}
	return name
}

// uniqueName 在 dir 里给 name 找一个没被占用的名字：已经有同名的就叫“名字 (1).扩展名”。
// taken 是这次已经分配出去、还没写到硬盘上的路径。
func uniqueName(dir, name string, isDir bool, taken map[string]bool) string {
	ext := ""
	if !isDir {
		ext = filepath.Ext(name)
	}
	base := strings.TrimSuffix(name, ext)
	for i := 0; ; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		p := filepath.Join(dir, n)
		if taken[strings.ToLower(p)] {
			continue
		}
		if _, err := os.Lstat(p); err == nil {
			continue
		}
		return p
	}
}

const movedBackupMessage = "共享文件夹已更换，这项不能接着备份了。请重新备份一次，原来位置的文件还在"

// inRoot 判断一项任务要写、写下的东西是不是都在这个共享文件夹的“备份”里（恢复自己的文件是“分享”里）。复用的文件可能在别处，任务不动它们，不算。
func (j *dlJob) inRoot(dir string) bool {
	root := filepath.Join(dir, store.BackupDirName)
	if j.Restore {
		root = filepath.Join(dir, store.OutDirName)
	}
	if dir == "" || j.Dir && !inside(root, j.Local) {
		return false
	}
	return !slices.ContainsFunc(j.Files, func(f *dlFile) bool { return (f.Wrote || !f.Done) && !inside(root, f.Local) })
}

// ---- 排队之前 ----

// 在读取远端清单、检查已有副本之前就登记。网络请求不持有项目锁。
func (pj *Project) beginBackup() (string, error) {
	a := pj.app
	a.projMu.Lock()
	defer a.projMu.Unlock()
	if a.project(pj.id) != pj {
		return "", errors.New("项目已退出")
	}
	root, err := pj.backupRoot()
	if err == nil {
		pj.preparing++
	}
	return root, err
}

func (pj *Project) endBackup() {
	pj.app.projMu.Lock()
	pj.preparing--
	pj.app.projMu.Unlock()
}

// canQueueLocked 入队前再看一次：准备的时候项目可能已经退出、共享文件夹可能已经更换。
func (pj *Project) canQueueLocked(root string) error {
	switch {
	case pj.app.dl.broken != nil:
		return errors.New("备份任务的记录暂时读不出来，请过几秒再试")
	case pj.app.project(pj.id) != pj || filepath.Join(pj.config().ShareDir, store.BackupDirName) != root:
		return errors.New(movedBackupMessage)
	}
	return nil
}

// 只保留最外层选项，按原先的勾选顺序排队。路径按段比较，避免把“素材2”当成“素材”的子项。
func selectedPaths(paths []string) ([]string, error) {
	selected := map[string]bool{}
	unique := make([]string, 0, len(paths))
	for _, raw := range paths {
		rel := path.Clean(raw)
		if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
			return nil, errors.New("请选择具体的文件或文件夹")
		}
		if !selected[rel] {
			selected[rel] = true
			unique = append(unique, rel)
		}
	}
	out := unique[:0]
next:
	for _, rel := range unique {
		for parent := path.Dir(rel); parent != "."; parent = path.Dir(parent) {
			if selected[parent] {
				continue next
			}
		}
		out = append(out, rel)
	}
	return out, nil
}

// 每次准备只读取同一文件夹一次。即使清过历史记录，也能找到“名字 (1)”等候选。
type copyIndex map[string]map[string][]string

func (index copyIndex) candidates(local string) []string {
	dir, name := filepath.Dir(local), filepath.Base(local)
	if _, ok := index[dir]; !ok {
		files := map[string][]string{}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := e.Name()
			ext := filepath.Ext(n)
			base := strings.TrimSuffix(n, ext)
			i := strings.LastIndex(base, " (")
			if i < 0 || !strings.HasSuffix(base, ")") {
				continue
			}
			if num, err := strconv.Atoi(base[i+2 : len(base)-1]); err == nil && num > 0 {
				k := base[:i] + ext
				files[k] = append(files[k], filepath.Join(dir, n))
			}
		}
		index[dir] = files
	}
	return append([]string{local}, index[dir][name]...)
}

// planFile 定下一个文件要不要传、传到哪。只看本机硬盘，不问对方，几万个文件也很快：
//   - 大小和毫秒修改时间都一样的复用。仅粗略对得上的还要验证，避免漏掉短时间内连续保存的同名新版；
//   - 指纹一样的本机已经有了，只是改过名、换过位置，也直接用；
//   - 只有大小一样的拿不准，先排队，轮到时再和对方核对内容（见 findAlike）。
func (pj *Project) planFile(index copyIndex, local, origin string, e fileEntry) *dlFile {
	f := &dlFile{Path: e.Path, Local: local, Size: e.Size, MTime: e.MTime, FP: e.FP, Origin: origin, PartID: store.RandomHex(12)}
	used := false // 想用的名字已经有文件了
	for i, p := range index.candidates(local) {
		st, err := os.Lstat(p)
		if err != nil {
			continue
		}
		used = used || i == 0
		if st.Mode().IsRegular() && st.Size() == e.Size && st.ModTime().UnixMilli() == e.MTime {
			f.use(p)
			return f
		}
		if st.Mode().IsRegular() && st.Size() == e.Size {
			f.Alike = append(f.Alike, p)
		}
	}
	if v := pj.videos.Get(e.FP); e.FP != "" && v != nil {
		if st, err := os.Lstat(v.Path()); err == nil && st.Mode().IsRegular() && st.Size() == e.Size {
			f.use(v.Path())
			return f
		}
	}
	if used { // 同名但不一样，另起名字，不覆盖
		f.Local = uniqueName(filepath.Dir(local), filepath.Base(local), false, nil)
	}
	return f
}

// jobPlan 是选中的一项打算怎么备份。
type jobPlan struct {
	rel, local string
	dir        bool
	files      []*dlFile
	skipped    []string // 对方读不了的子文件夹
}

func (pj *Project) planJob(root string, p Peer, rel string, index copyIndex) (*jobPlan, error) {
	tree, err := pj.listTree(context.Background(), supplyFrom(&p), rel)
	if err != nil {
		return nil, fmt.Errorf("%s：%v", path.Base(rel), err)
	}
	plan := &jobPlan{rel: rel, dir: len(tree.Files) != 1 || tree.Files[0].Path != rel, skipped: tree.Skipped}
	if plan.local, _, err = pj.placeFor(root, p, tree.Owners, rel); err != nil {
		return nil, err
	}
	for _, e := range tree.Files {
		local, origin, err := pj.placeFor(root, p, tree.Owners, e.Path)
		if err != nil {
			return nil, err
		}
		if local == root || !inside(root, local) {
			continue // 不会发生：每一段都清理过了。保险起见，跳出“备份”的一律不要
		}
		plan.files = append(plan.files, pj.planFile(index, local, origin, e))
	}
	return plan, nil
}

// checkSpace 看看磁盘放不放得下。大小一样、还没核对的不算在内：多半不用传。
func checkSpace(root string, files []*dlFile) error {
	var need int64
	for _, f := range files {
		if !f.Done && len(f.Alike) == 0 {
			need += f.Size
		}
	}
	if free, err := freeSpace(root); err == nil && uint64(need) > free {
		return fmt.Errorf("%s 所在的磁盘剩余空间不够：要备份 %s，只剩 %s", root, humanSize(need), humanSize(int64(free)))
	}
	return nil
}

// ---- 入队 ----

// takenPathsLocked 是还没传完的文件占着的本机路径（不分大小写，Win 和 Mac 的磁盘默认都不分）。
func (d *downloads) takenPathsLocked() map[string]bool {
	taken := map[string]bool{}
	for _, j := range d.jobs {
		if j.finished() {
			continue
		}
		for _, f := range j.Files {
			if !f.ended() {
				taken[strings.ToLower(f.Local)] = true
			}
		}
	}
	return taken
}

// queuedLocked 是同一个项目里还没传完的文件，再选一次时跳过，返回的函数用来判断。
// 按路径备份的，轮到时传的是对方那时的文件，路径一样就是同一个；按指纹备份的，要是同一次导出的才算。
func (d *downloads) queuedLocked(project string) func(peer string, f *dlFile) bool {
	seen := map[string]bool{}
	byPath := func(peer string, f *dlFile) string { return "路径|" + peer + "|" + f.Path }
	export := func(peer string, f *dlFile) string {
		return fmt.Sprintf("导出|%s|%s|%d|%d", peer, f.Path, f.Size, f.MTime)
	}
	for _, j := range d.jobs {
		if j.Project != project || j.finished() {
			continue
		}
		for _, f := range j.Files {
			switch {
			case f.ended():
				continue
			case j.FP != "":
				seen[export(j.Peer, f)] = true
			default:
				seen[byPath(j.Peer, f)] = true
			}
			if f.FP != "" {
				seen["指纹|"+f.FP] = true
			}
		}
	}
	return func(peer string, f *dlFile) bool {
		return seen[byPath(peer, f)] || seen[export(peer, f)] || f.FP != "" && seen["指纹|"+f.FP]
	}
}

// notQueued 去掉已经在备份的，算要多少空间时不能再算一遍。
func (d *downloads) notQueued(project, peer string, files []*dlFile) []*dlFile {
	d.mu.Lock()
	defer d.mu.Unlock()
	queued := d.queuedLocked(project)
	return slices.DeleteFunc(files, func(f *dlFile) bool { return queued(peer, f) })
}

// partOf 是一个没传完的文件和它所在的任务。
type partOf struct {
	j *dlJob
	f *dlFile
}

// leftPartsLocked 是取消、失败过的任务里没传完的部分，按对方的路径找。
func (d *downloads) leftPartsLocked(project, peer string) map[string]partOf {
	out := map[string]partOf{}
	for _, j := range d.jobs {
		if j.Project != project || j.Peer != peer || j.FP != "" || !j.finished() || j.active > 0 || j.removing {
			continue
		}
		for _, f := range j.Files {
			if !f.Done && f.got > 0 {
				out[f.Path] = partOf{j, f}
			}
		}
	}
	return out
}

// placeLocked 给定好的文件排上最后的位置：正在备份的跳过；名字已经分给别人的另起一个；
// 以前取消或者失败时留下过没传完的部分的，接着用那一份，不从头传，也不多占一份硬盘。
func (d *downloads) placeLocked(project, peer string, files []*dlFile, taken map[string]bool) (out []*dlFile, skipped int) {
	queued, parts := d.queuedLocked(project), d.leftPartsLocked(project, peer)
	for _, f := range files {
		if f.Done {
			out = append(out, f)
			continue
		}
		if queued(peer, f) {
			skipped++
			continue
		}
		if taken[strings.ToLower(f.Local)] {
			f.Local = uniqueName(filepath.Dir(f.Local), filepath.Base(f.Local), false, taken)
		}
		taken[strings.ToLower(f.Local)] = true
		old := parts[f.Path]
		if old.f != nil && old.f.Size == f.Size && old.f.MTime == f.MTime && filepath.Dir(old.f.Local) == filepath.Dir(f.Local) {
			f.PartID, old.f.PartID = old.f.PartID, f.PartID
			f.got, old.f.got, f.started = old.f.got, 0, true
			d.touchLocked(old.j)
		}
		out = append(out, f)
	}
	return out, skipped
}

// startDownloads 从同事那里备份选中的文件和文件夹，每一项是一个任务，返回要告诉用户的一句话（没有就是空的）。
// 存到“备份/来源/”里，和已有的合并：已经有一样的就不再传，同名但不一样的存成“名字 (1)”，不覆盖。
// 再备份一次同一个文件夹，等于把备份补全。
func (pj *Project) startDownloads(peerID string, paths []string) (string, error) {
	p, ok := pj.onlinePeer(peerID)
	if !ok {
		return "", errors.New("对方不在线")
	}
	if len(paths) == 0 {
		return "", errors.New("没有选中文件")
	}
	paths, err := selectedPaths(paths)
	if err != nil {
		return "", err
	}
	if err := pj.waitScan(); err != nil {
		return "", err
	}
	root, err := pj.beginBackup()
	if err != nil {
		return "", err
	}
	defer pj.endBackup()
	if err := pj.makeBackupDir(root); err != nil {
		return "", localError(root, err)
	}
	var plans []*jobPlan
	var files []*dlFile
	index := copyIndex{}
	for _, rel := range paths {
		plan, err := pj.planJob(root, p, rel, index)
		if err != nil {
			return "", err
		}
		plans, files = append(plans, plan), append(files, plan.files...)
	}
	if err := checkSpace(root, pj.app.dl.notQueued(pj.id, p.ID, files)); err != nil {
		return "", err
	}
	return pj.enqueue(root, p, plans)
}

func (pj *Project) enqueue(root string, p Peer, plans []*jobPlan) (string, error) {
	d := pj.app.dl
	d.mu.Lock()
	if err := pj.canQueueLocked(root); err != nil {
		d.mu.Unlock()
		return "", err
	}
	var added []*dlJob
	skipped, taken, now := 0, d.takenPathsLocked(), time.Now().UnixMilli()
	for _, plan := range plans {
		files, n := d.placeLocked(pj.id, p.ID, plan.files, taken)
		skipped += n
		if n > 0 && len(files) == 0 {
			continue // 全都在备份了，不加一项空的
		}
		j := &dlJob{
			ID: store.RandomHex(8), Project: pj.id, Peer: p.ID, PeerName: p.Name, Dir: plan.dir, Local: plan.local,
			Files: files, Skipped: plan.skipped, Created: now,
		}
		if !j.Dir && len(files) == 1 {
			j.Local = files[0].Local
		}
		j.Name = filepath.Base(j.Local)
		if j.finished() { // 全都已经有了，或者整个文件夹对方都读不了
			j.DoneAt = now
		}
		d.jobs, added = append(d.jobs, j), append(added, j)
		d.touchLocked(j)
		log.Printf("开始从 %s 备份 %s（%d 个文件，%s）到 %s", p.Name, plan.rel, len(files), humanSize(j.tallyLocked().size), j.Local)
	}
	reused := d.reusedLocked(added)
	d.mu.Unlock()
	if err := d.save(); err != nil { // 记不下来的话重启以后就没了，不如现在就告诉用户
		d.drop(func(j *dlJob) bool { return slices.Contains(added, j) })
		return "", err
	}
	for _, j := range added {
		if j.Dir && len(j.Files) == 0 && len(j.Skipped) == 0 {
			pj.makeBackupDir(j.Local) // 空文件夹也建出来，免得用户以为没备份
		}
	}
	pj.claimReused(reused)
	d.kick()
	switch {
	case skipped > 0 && len(added) == 0:
		return "选中的文件都已经在备份了", nil
	case skipped > 0:
		return fmt.Sprintf("其中 %d 个正在备份，已跳过", skipped), nil
	}
	return "", nil
}

// relisted 是重试时重新问到的内容。
type relisted struct {
	files   []*dlFile
	skipped []string // 还是读不了的
}

// relist 把一项备份里对方读不了的子文件夹再问一次，他可能已经放开了权限。没有这样的文件夹时返回 nil。
func (a *App) relist(id string) (*relisted, error) {
	d := a.dl
	d.mu.Lock()
	j := d.find(id)
	if err := a.retryableLocked(j); err != nil || len(j.Skipped) == 0 {
		d.mu.Unlock()
		return nil, err
	}
	pj, peer, skipped := a.project(j.Project), j.Peer, slices.Clone(j.Skipped)
	rest := slices.ContainsFunc(j.Files, func(f *dlFile) bool { return !f.Done })
	d.mu.Unlock()

	root, err := pj.beginBackup()
	if err != nil {
		return nil, err
	}
	defer pj.endBackup()
	out, index := &relisted{}, copyIndex{}
	why := errors.New("对方不在线")
	p, online := pj.onlinePeer(peer)
	for _, rel := range skipped {
		var plan *jobPlan
		if online {
			plan, why = pj.planJob(root, p, rel, index)
		}
		if plan == nil {
			out.skipped = append(out.skipped, rel)
			continue
		}
		out.files, out.skipped = append(out.files, plan.files...), append(out.skipped, plan.skipped...)
	}
	switch {
	case len(out.files) > 0 || rest || len(out.skipped) == 0:
		return out, checkSpace(root, out.files)
	case why != nil:
		return nil, why
	}
	return nil, fmt.Errorf("对方的「%s」文件夹还是读不了，请他检查一下这个文件夹的权限", path.Base(out.skipped[0]))
}

// onlinePeer 返回项目里在线的同事。
func (pj *Project) onlinePeer(id string) (Peer, bool) {
	for _, p := range pj.peers() {
		if p.ID == id && p.Online {
			return p, true
		}
	}
	return Peer{}, false
}

// listFolder 向同事要共享文件夹里一层的文件列表，浏览用。展开整个文件夹见 listTree。
func (pj *Project) listFolder(ctx context.Context, peerID, rel string) ([]fileEntry, error) {
	p, ok := pj.onlinePeer(peerID)
	if !ok {
		return nil, errors.New("对方不在线")
	}
	resp, err := pj.peerDo(ctx, pj.app.client, p.ID, p.Addr, "/peer/files?path="+url.QueryEscape(rel), nil)
	if errors.Is(err, errNotMember) {
		return nil, err
	}
	if err != nil {
		log.Printf("没要到 %s 的文件列表：%v", p.Name, err)
		return nil, errors.New("连不上对方，请确认对方的程序开着")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(refusedText(resp.Body))
	}
	var list []fileEntry
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&list); err != nil {
		log.Printf("%s 的文件列表不完整：%v", p.Name, err)
		return nil, errors.New("对方的文件列表没有传完整，请再试一次")
	}
	return list, nil
}
