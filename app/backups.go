package main

import (
	"cmp"
	"errors"
	"log"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 备份：从同事那里拿来、放在“备份”里的文件（记录见 internal/media/backups.go）。
// 内容和原主人的一模一样，原主人不在时同事也能从备份播放，批注按指纹对应，也是同一套。
// 发给同事的列表（/peer/videos）里，备份带着原主人（origin）；本机网页上把它归到原主人名下，不另算一个文件。
//
// “备份”里的每个媒体都要知道是谁的，记在 backups.json：
//   - 备份完的那一刻记（noteBackup）。对方的列表里有它，照列表记；还没有（刚导出、序列帧），先按“从谁那里备份的”记，
//     等在列表里见到再补全。
//   - 没记上的（自己搬进来的、记录丢了）不算自己的分享，也不发给同事（unclaimed）；
//     在哪位同事的列表里见到同样的指纹，就补记成他的（claimBackups）。

// thisDevice 是列表里“备份在谁那里”对自己这台电脑的叫法。
const thisDevice = "本机"

// inBackupDir 判断共享文件夹里的相对目录（VideoInfo.Dir）是不是“备份”或者在它里面。
func inBackupDir(dir string) bool {
	return dir == store.BackupDirName || strings.HasPrefix(dir, store.BackupDirName+"/")
}

// unclaimed 判断一个文件是不是放在“备份”里、却不知道是谁的。
// 自己的版本记录里有它的除外：那是自己的文件，从同事的备份里又拿了回来。
func (pj *Project) unclaimed(v *media.VideoInfo) bool {
	if !inBackupDir(v.Dir) || pj.getBackups().Has(v.FP) {
		return false
	}
	vs := pj.getVersions()
	if vs == nil {
		return true
	}
	_, err := vs.VersionOf(v.FP)
	return err != nil
}

// loadBackupRecords 读备份归属（backups.json）和来源文件夹的名字（sources.json）。
// 读不出来时返回错误，按共享文件夹打不开处理，过一会儿再试：当成空的话，同事的片子会不知道是谁的，还会把原来的记录盖掉。
func (pj *Project) loadBackupRecords(st *store.Store) (*media.Backups, *sources, error) {
	bk, err := media.LoadBackups(filepath.Join(st.Dir(), "backups.json"))
	if errors.Is(err, store.ErrDamaged) {
		log.Printf("备份归属的记录坏了，从空的开始：见到原主人的列表以后会重新补上")
		pj.notice.add("“备份”里哪个文件是谁的，记录坏了。同事上线以后会自动认出来，认出来之前先不列出。")
		err = nil
	}
	var src *sources
	if err == nil {
		src, err = loadSources(filepath.Join(st.Dir(), "sources.json"))
	}
	if errors.Is(err, store.ErrDamaged) {
		log.Printf("备份的来源文件夹记录坏了，从空的开始")
		err = nil
	}
	if pj.app.dl.newlySaid("读归属 "+pj.id, err) {
		log.Printf("备份归属读不出来：%v", err)
	}
	if err != nil {
		return nil, nil, errors.New("“批注”文件夹里的备份记录读不出来，可能正被别的程序占用，或者没有读取权限。程序会自动再试")
	}
	for _, old := range pj.config().OldDirs {
		bk.Moved(old, pj.config().ShareDir)
	}
	return bk, src, nil
}

// ownerOf 在同事的列表里找一个指纹是谁的，没有时返回 nil。先看 first（原主人，或者从谁那里拿的），再看别人。
func (pj *Project) ownerOf(fp, first string) *media.Backup {
	var out *media.Backup
	for _, p := range pj.peers() {
		if out != nil && p.ID != first {
			continue
		}
		for _, v := range p.Videos {
			if v.FP != fp || v.Missing {
				continue
			}
			out = &media.Backup{Origin: p.ID, OriginName: p.Name, Entry: *v}
			if v.Origin != "" { // 他也是从别人那里备份来的，沿用原来的原主人
				out.Origin, out.OriginName = v.Origin, v.OriginName
			}
			break
		}
	}
	return out
}

// noteBackup 记下刚备份来的一个文件是谁的，返回它的指纹。at 是它现在的位置：在改回原名之前调用，
// 免得扫描先看到一个不知道是谁的文件。
func (pj *Project) noteBackup(j *dlJob, f *dlFile, from, at string) (fp string) {
	bk := pj.getBackups()
	if bk == nil || !media.IsMediaName(f.Local) {
		return ""
	}
	if fp = j.FP; fp == "" { // 按指纹拿的已经核对过
		var err error
		if fp, err = fingerprintOf(at, f.Local, f.Size); err != nil {
			log.Printf("没能给 %s 算指纹，先不记是谁的：%v", f.Local, err)
			return ""
		}
	}
	if bk.Has(fp) {
		bk.Stored(fp, pj.config().ShareDir, pj.shareRel(f.Local)) // 删掉以后又备份了一次
	} else if v := pj.videos.Get(fp); v == nil || pj.unclaimed(v) { // 不然是自己本来就有的，还算自己的
		pj.claim(j, f, from, fp)
	}
	return fp
}

// claim 记下一个备份是谁的。
func (pj *Project) claim(j *dlJob, f *dlFile, from, fp string) {
	bk, rec := pj.getBackups(), pj.ownerOf(fp, from)
	if rec == nil { // 列表里还没有
		rec = &media.Backup{Origin: j.Peer, OriginName: j.PeerName, Entry: media.GuessEntry(fp, path.Dir(f.Path), path.Base(f.Path)), Guess: true}
		if parts := strings.Split(f.Path, "/"); j.FP == "" && parts[0] == store.BackupDirName && len(parts) > 2 {
			if f.Origin == "" {
				return // 对方“备份”里的，他自己也不知道是谁的，不能算成他的
			}
			rec.Origin, rec.OriginName = f.Origin, parts[1]
		}
	}
	if bk == nil || rec.Origin == pj.app.me().ID {
		return // 共享文件夹刚好打不开了；或者是自己的文件，从别人的备份又拿了回来
	}
	rec.File, rec.Share = pj.shareRel(f.Local), pj.config().ShareDir
	bk.Add(fp, *rec)
	log.Printf("%s 是 %s 的文件的备份", f.Local, rec.OriginName)
}

// shareRel 是一个文件在共享文件夹里的相对路径。
func (pj *Project) shareRel(p string) string {
	rel, err := filepath.Rel(pj.config().ShareDir, p)
	if err != nil {
		return ""
	}
	return filepath.ToSlash(rel)
}

// reusedLocked 是几项新任务里复用的本机文件，按本机路径找。
func (d *downloads) reusedLocked(jobs []*dlJob) map[string]reusedFile {
	out := map[string]reusedFile{}
	for _, j := range jobs {
		for _, f := range j.Files {
			if f.Done && media.IsMediaName(f.Local) {
				c := *f
				out[f.Local] = reusedFile{j, &c}
			}
		}
	}
	return out
}

type reusedFile struct {
	j *dlJob
	f *dlFile
}

// claimReused：复用的文件如果还不知道是谁的（记录丢过，或者是自己搬过来的），按这次的来源补记。
func (pj *Project) claimReused(files map[string]reusedFile) {
	if len(files) == 0 {
		return
	}
	for _, v := range pj.videos.List() {
		if x, ok := files[v.Path()]; ok && pj.unclaimed(v) {
			pj.claim(x.j, x.f, x.j.Peer, v.FP)
		}
	}
}

// claimBackups 更新备份现在的位置，再拿“备份”里不知道是谁的文件去对每位同事的列表，指纹对上了就补记。
// 每次扫描完、同步到新的列表时调用。
func (pj *Project) claimBackups() {
	bk := pj.getBackups()
	if bk == nil {
		return
	}
	lost, share, list := map[string]*media.VideoInfo{}, pj.config().ShareDir, pj.videos.List()
	bk.Seen(share, list)
	for _, v := range list {
		if pj.unclaimed(v) {
			lost[v.FP] = v
		}
	}
	if len(lost) == 0 {
		return
	}
	me, n, one := pj.app.me().ID, 0, ""
	for _, first := range []bool{true, false} { // 先认原主人自己的列表，再认别人转手的备份
		for _, p := range pj.peers() {
			for _, e := range p.Videos {
				v := lost[e.FP]
				if v == nil || e.Missing || first != (e.Origin == "") || e.Origin == me {
					continue
				}
				rec := media.Backup{Origin: p.ID, OriginName: p.Name, Entry: *e, File: path.Join(v.Dir, v.Name), Share: share}
				if e.Origin != "" {
					rec.Origin, rec.OriginName = e.Origin, e.OriginName
				}
				bk.Add(e.FP, rec)
				delete(lost, e.FP)
				n, one = n+1, rec.File+" 是 "+rec.OriginName+" 的"
			}
		}
	}
	if n > 0 { // 搬过来一整个文件夹时可能有几千个，只写一行
		log.Printf("认出了“备份”里 %d 个文件本来是谁的，比如 %s", n, one)
	}
}

// refreshBackups 在同步到一位同事的列表以后调用：本机存着的他的备份，名称和版本跟着他最新的走
// （比如他改了名、多了版本），还不知道是谁的也趁这时认一认。
func (pj *Project) refreshBackups(peer, name string, videos []*media.VideoEntry) {
	if bk := pj.getBackups(); bk != nil {
		bk.Refresh(peer, name, videos)
		pj.claimBackups()
	}
}

// hasCopy 判断本机是不是已经有这个文件。刚备份完、还没扫描到的，看备份记录里记着的位置。
func (pj *Project) hasCopy(fp string) bool {
	if v := pj.videos.Get(fp); v != nil && fileExists(v.Path()) {
		return true
	}
	file := pj.getBackups().File(fp)
	if file == "" {
		return false
	}
	at := filepath.Join(pj.config().ShareDir, filepath.FromSlash(file))
	for _, v := range pj.videos.List() {
		if v.Path() == at { // 那个位置后来换成了别的文件，比如原主人又导出的一版
			return false
		}
	}
	return fileExists(at)
}

// listing 是本机分享的视频列表：自己的带上版本信息，备份带上原主人。
func (pj *Project) listing() []*media.VideoEntry {
	vs, st, bk := pj.getVersions(), pj.getStore(), pj.getBackups()
	if vs == nil || st == nil {
		return []*media.VideoEntry{}
	}
	files, p := pj.videos.Look()
	own, backups := bk.Split(files)
	own = slices.DeleteFunc(own, pj.unclaimed) // “备份”里不知道是谁的，不算自己的，也不发给同事
	out := vs.Listing(own, ownAnnotated(st, bk), pj.scannedOnce() && !p.Unsure)
	if bk != nil {
		out = append(out, bk.Entries(backups)...)
	}
	return out
}

// videoView 是给本机网页看的视频列表：备份（自己的和同事的）归到原主人名下，在线的备份者记在 holders 里。
// 优先显示原主人的文件；原主人那边已经删了（文件已不在），或者原主人列表里没有、这次运行里从没见过原主人时，
// 显示备份版（backup），不替原主人复原文件。原主人用同名文件又导出过的，旧的那份是旧导出（old），不叫备份版。
// /peer/videos 和播放仍然用原始列表，不受影响。
func (pj *Project) videoView() ([]*media.VideoEntry, []Peer) {
	return pj.visibleVideos(nil, "")
}

// 折叠是每个网页自己的选择。省掉隐藏条目的复制、备份详情合并和传输，
// 仍按原主人统计份数，保留正在看的文件（包括它在其他成员处的备份）。
func (pj *Project) visibleVideos(folded map[string]int, keep string) (mine []*media.VideoEntry, peers []Peer) {
	me := pj.app.me().ID
	type fileKey struct{ owner, fp string }
	originals := make(map[string]map[string]*media.VideoEntry)
	hidden := make(map[fileKey]bool)
	hide := func(owner, fp string) bool {
		if _, ok := folded[owner]; !ok {
			return false
		}
		key := fileKey{owner, fp}
		if originals[owner][fp] == nil && !hidden[key] {
			hidden[key] = true
			folded[owner]++
		}
		return fp != keep
	}
	type held struct {
		e      *media.VideoEntry
		holder string
		online bool
		local  bool // 本机存着的
	}
	var backups []held
	full := map[string][]*media.VideoEntry{} // 每个人完整的列表，不管收没收起，认旧导出时用
	mine = []*media.VideoEntry{}
	for _, e := range pj.listing() {
		if e.Origin != "" {
			backups = append(backups, held{e, thisDevice, true, true})
			continue
		}
		full[me] = append(full[me], e)
		if !hide(me, e.FP) {
			mine = append(mine, e)
		}
	}
	peers = []Peer{}
	for _, p := range pj.peers() {
		full[p.ID] = p.Videos
		own := []*media.VideoEntry{}
		if _, skip := folded[p.ID]; skip && p.compact != nil {
			index := p.compact()
			originals[p.ID] = index.own
			folded[p.ID] = len(index.own)
			for _, e := range index.copies {
				backups = append(backups, held{e, p.Name, p.Online, false})
			}
			p.Videos = []*media.VideoEntry{} // 收起了，但列表已经取到；nil 是还没取到
			if selected := index.own[keep]; selected != nil {
				p.Videos = []*media.VideoEntry{selected}
			}
		}
		for _, e := range p.Videos {
			if e.Origin != "" {
				backups = append(backups, held{e, p.Name, p.Online, false})
				continue
			}
			if hide(p.ID, e.FP) {
				continue
			}
			c := *e // Snapshot 里的列表项是共享的，改之前先复制
			c.Holders, c.Backup, c.Old, c.Local = nil, false, false, false
			own = append(own, &c)
		}
		if p.Videos != nil {
			p.Videos = own
		}
		peers = append(peers, p)
	}
	listOf := func(origin, name string) *[]*media.VideoEntry {
		if origin == me {
			return &mine
		}
		for i := range peers {
			if peers[i].ID == origin {
				return &peers[i].Videos
			}
		}
		peers = append(peers, Peer{ID: origin, Name: name, Code: store.DeviceCode(origin), Videos: []*media.VideoEntry{}})
		return &peers[len(peers)-1].Videos
	}
	// 只在确有备份时建索引，避免对每份备份反复遍历同一位成员的长列表。
	byFile := make(map[fileKey]*media.VideoEntry)
	if len(backups) > 0 {
		for _, e := range mine {
			byFile[fileKey{me, e.FP}] = e
		}
		for _, p := range peers {
			for _, e := range p.Videos {
				byFile[fileKey{p.ID, e.FP}] = e
			}
		}
	}
	added := map[string]int{}                  // 每个人名下补进来几份备份，都排在他自己的后面
	copies := map[string][]*media.VideoEntry{} // 显示成备份版的，后面再认哪些是旧导出
	for _, b := range backups {
		owner := b.e.Origin
		list := listOf(owner, b.e.OriginName)
		if hide(owner, b.e.FP) {
			continue
		}
		key := fileKey{owner, b.e.FP}
		found := byFile[key]
		switch {
		case found == nil: // 原主人列表里没有：显示备份版
			c := *b.e
			c.Origin, c.OriginName, c.Holders, c.Backup, c.Old, c.Local = "", "", nil, true, false, false
			*list = append(*list, &c)
			found = &c
			byFile[key] = found
			added[owner]++
			copies[owner] = append(copies[owner], found)
		case found.Missing: // 原主人删了：仍然在原主人名下，换成备份版
			found.Missing, found.Backup = false, true
			copies[owner] = append(copies[owner], found)
		}
		if b.online {
			found.Holders = append(found.Holders, b.holder)
		}
		found.Local = found.Local || b.local
	}
	for owner, shown := range copies {
		var held []*media.VideoEntry
		for _, b := range backups {
			if b.e.Origin == owner {
				held = append(held, b.e)
			}
		}
		markOld(shown, full[owner], held)
		// 同一个版本号有好几次导出的，新的在前
		list := *listOf(owner, "")
		slices.SortStableFunc(list[len(list)-added[owner]:], func(a, b *media.VideoEntry) int { return cmp.Compare(b.ModTime, a.ModTime) })
	}
	return mine, peers
}

// markOld 在一个人名下显示成备份版的文件里认出旧导出：他用同名文件又导出过一次，那一份已经被盖掉了。
// own 是他自己的列表，held 是大家存着的他的备份。没见过他时，同一个位置的几份备份里最新的算备份版，更早的是旧导出。
func markOld(shown, own, held []*media.VideoEntry) {
	groups := map[string]bool{}
	for _, e := range shown {
		groups[e.Group] = true
	}
	now, kept := map[string][]*media.VideoEntry{}, map[string][]*media.VideoEntry{} // 版本组 -> 文件
	for _, e := range own {
		if groups[e.Group] && e.Origin == "" && !e.Missing {
			now[e.Group] = append(now[e.Group], e)
		}
	}
	for _, e := range held {
		if groups[e.Group] {
			kept[e.Group] = append(kept[e.Group], e)
		}
	}
	for _, e := range shown {
		// 一个版本组里的版本号不会重复，文件夹里也放不下两个同名的：占着同一个位置的两份内容，一定是一份盖掉了另一份
		same := func(x *media.VideoEntry) bool {
			return x.FP != e.FP && (x.Version == e.Version || x.Name == e.Name && x.Dir == e.Dir)
		}
		if slices.ContainsFunc(now[e.Group], same) ||
			slices.ContainsFunc(kept[e.Group], func(x *media.VideoEntry) bool { return same(x) && x.ModTime > e.ModTime }) {
			e.Backup, e.Old = false, true
		}
	}
}

var errQueued = errors.New("已经在备份了，点左上角“传输”看进度")

// startVideoBackup 把同事的一个文件备份到本机的“备份/原主人/…”里（列表上的“备份”）。
// 按指纹拿：原主人在线、文件还在就从他那里拿，不然从在线的、存着备份的同事那里拿。
// auto 是程序自动备份的（见 backup_auto.go），不是用户点的。
func (pj *Project) startVideoBackup(owner, fp string, auto bool) error {
	if !media.ValidFP(fp) || owner == "" {
		return errors.New("文件信息不完整")
	}
	if owner == pj.app.me().ID {
		return errors.New("这是你自己的文件")
	}
	return pj.fetchCopy(owner, fp, auto)
}

// fetchCopy 按指纹拿一个文件。owner 是自己时是恢复误删的（见 backup_gone.go），存回“分享”，不然存进“备份”。
func (pj *Project) fetchCopy(owner, fp string, auto bool) error {
	if err := pj.waitScan(); err != nil {
		return err
	}
	if pj.hasCopy(fp) {
		return errors.New("本机已经有这个文件了")
	}
	root, err := pj.beginBackup()
	if err != nil {
		return err
	}
	defer pj.endBackup()
	if err := pj.makeBackupDir(root); err != nil {
		return localError(root, err)
	}
	// 名称和位置：原主人列表里的优先，没有的话用备份者列表里记的（照原主人的）
	rec := pj.entryFor(owner, fp)
	if rec == nil {
		if owner == pj.app.me().ID {
			return errors.New("存着备份的同事现在不在线，等他上线再恢复")
		}
		return errors.New("原主人和存着备份的同事都不在线，暂时没法备份这个文件")
	}
	entry := &rec.Entry
	var local string
	if owner == pj.app.me().ID {
		local = restorePath(filepath.Dir(root), ownPath(entry))
	} else if local, _, err = pj.placeFor(root, Peer{ID: owner, Name: rec.OriginName}, nil, ownPath(entry)); err != nil {
		return err
	}
	f := &dlFile{
		PartID: store.RandomHex(12), Path: path.Join(entry.Dir, entry.Name), Local: local,
		Size: entry.Size, MTime: entry.ModTime, FP: fp,
	}
	if err := checkSpace(root, []*dlFile{f}); err != nil {
		return err
	}
	return pj.enqueueVideo(root, owner, rec.OriginName, f, auto)
}

// ownPath 是列表里的一项在原主人共享文件夹里的位置。先按“从谁那里备份的”记下的，位置可能还是转手那个人的
// “备份/X/”，去掉这两层。
func ownPath(e *media.VideoEntry) string {
	parts := strings.Split(path.Join(e.Dir, e.Name), "/")
	if parts[0] == store.BackupDirName && len(parts) > 2 {
		parts = parts[2:]
	}
	return path.Join(parts...)
}

// entryFor 在列表里找原主人的一个文件，原主人自己的列表优先，没有时返回 nil。
func (pj *Project) entryFor(owner, fp string) *media.Backup {
	peers := pj.peers()
	for _, own := range []bool{true, false} {
		for _, p := range peers {
			for _, v := range p.Videos {
				if v.FP != fp || v.Missing || own != (p.ID == owner && v.Origin == "") {
					continue
				}
				if own {
					return &media.Backup{Origin: owner, OriginName: p.Name, Entry: *v}
				}
				if v.Origin == owner {
					return &media.Backup{Origin: owner, OriginName: v.OriginName, Entry: *v}
				}
			}
		}
	}
	return nil
}

// enqueueVideo 把按指纹备份、恢复的一个文件排进队列。同一个文件已经在列表里的，不另建一项。
func (pj *Project) enqueueVideo(root, owner, name string, f *dlFile, auto bool) error {
	d, restore := pj.app.dl, owner == pj.app.me().ID
	d.mu.Lock()
	if err := pj.canQueueLocked(root); err != nil {
		d.mu.Unlock()
		return err
	}
	var old *dlJob
	for _, j := range d.jobs {
		if j.Project != pj.id || j.FP != f.FP || j.removing {
			continue
		}
		switch {
		case j.finished() && j.active == 0:
			if j.Restore == restore && len(j.Files) == 1 && !j.Files[0].Done && j.inRoot(pj.config().ShareDir) {
				old = j // 取消过、没成功的，没传完的部分还在
			}
		case j.Auto && !auto && !j.Canceled: // 自动备份排着队的，用户等不及自己点了：提到前面
			j.Auto = false
			d.touchLocked(j)
			d.mu.Unlock()
			d.kick()
			return unsaved(d.save())
		default:
			d.mu.Unlock()
			return errQueued
		}
	}
	if d.queuedLocked(pj.id)(owner, f) { // 选了整个文件夹的任务里有它
		d.mu.Unlock()
		return errQueued
	}
	taken := d.takenPathsLocked()
	j := old
	if j != nil && !taken[strings.ToLower(j.Files[0].Local)] {
		j.restartLocked()
		j.Auto, j.Created = auto, time.Now().UnixMilli()
		d.jobs = append(slices.DeleteFunc(d.jobs, func(x *dlJob) bool { return x == j }), j) // 挪到列表最上面
	} else {
		old, j = nil, nil
		if taken[strings.ToLower(f.Local)] || fileExists(f.Local) {
			f.Local = uniqueName(filepath.Dir(f.Local), filepath.Base(f.Local), false, taken)
		}
		j = &dlJob{
			ID: store.RandomHex(8), Project: pj.id, Peer: owner, PeerName: name, Name: filepath.Base(f.Local), Local: f.Local,
			FP: f.FP, Auto: auto, Restore: restore, Created: time.Now().UnixMilli(), Files: []*dlFile{f},
		}
		d.jobs = append(d.jobs, j)
	}
	d.touchLocked(j)
	log.Printf("开始备份 %s 的 %s（%s）到 %s", name, path.Base(f.Path), humanSize(f.Size), j.Local)
	d.mu.Unlock()
	d.kick()
	if auto { // 由 saveLoop 两秒写一次：没记下来也没关系，重新打开程序会再安排
		return nil
	}
	err := d.save()
	if err != nil && old == nil { // 记不下来的话重启以后就没了，不如现在就告诉用户
		d.drop(func(x *dlJob) bool { return x == j })
		return err
	}
	return unsaved(err)
}

func (pj *Project) apiBackupVideo(w http.ResponseWriter, r *http.Request) {
	var body struct{ Owner, FP string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, errors.New("请求不对"), http.StatusBadRequest)
		return
	}
	if err := pj.startVideoBackup(body.Owner, body.FP, false); err != nil {
		httpErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
