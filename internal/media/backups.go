package media

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"path"
	"sync"

	"lanreview/internal/store"
)

// 备份：从同事那里拿来、放在“备份”里的文件。内容和原主人的一模一样（指纹相同），
// 所以原主人不在时同事也能从这里播放，批注也是同一套。列表里它归在原主人名下，
// 不算自己的文件，不进自己的版本组。记录存在批注文件夹的 backups.json，只在自己电脑上，不参与同步。

type Backup struct {
	Digest     string     `json:"sha256,omitempty"` // 刚备份时的完整校验值，移除传输记录后仍保留
	Origin     string     `json:"origin"`           // 原主人的设备 ID
	OriginName string     `json:"originName"`       // 原主人的用户名
	Entry      VideoEntry `json:"entry"`            // 原主人列表里的这一项（名称、版本组、版本号），原主人在线时会刷新
	File       string     `json:"file,omitempty"`   // 存在哪：共享文件夹里的相对路径，扫描时会更新
	Share      string     `json:"share,omitempty"`  // 存进的是哪个共享文件夹。换过以后，没搬过来的不是用户删掉的
	Guess      bool       `json:"guess,omitempty"`  // 还没在列表里见过它，先按“从谁那里备份的”记下，等见到了再补全
}

type Backups struct {
	path string

	mu    sync.Mutex
	m     map[string]*Backup // 指纹 -> 备份
	dirty bool               // 有还没写进硬盘的变化

	saveMu sync.Mutex // 写文件一次一个
}

// LoadBackups 读备份记录。文件和上一份都坏了时，返回空的和 store.ErrDamaged，可以接着用；
// 读不出来（没有权限、被占用）时只返回错误：这时不能当成空的，不然同事的片子会变成“我的分享”。
func LoadBackups(path string) (*Backups, error) {
	b := &Backups{path: path}
	err := store.LoadSafe(path, func(data []byte) error {
		b.m = nil
		return json.Unmarshal(data, &b.m)
	})
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		err = nil
	case errors.Is(err, store.ErrDamaged):
		b.m = nil
	default:
		return nil, err
	}
	if b.m == nil {
		b.m = map[string]*Backup{}
	}
	maps.DeleteFunc(b.m, func(_ string, rec *Backup) bool { return rec == nil })
	return b, err
}

// Flush 把变化写进硬盘，没有变化时什么都不做。备份几千张图时，每张都把整个文件重写一遍太慢，
// 所以改动先记在内存里，由主程序隔两秒写一次，一项备份结束、退出程序时也写。没写成的下次再试。
func (b *Backups) Flush() error {
	if b == nil {
		return nil
	}
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	b.mu.Lock()
	if !b.dirty {
		b.mu.Unlock()
		return nil
	}
	data, err := json.MarshalIndent(b.m, "", "  ")
	b.dirty = false
	b.mu.Unlock()
	if err == nil {
		err = store.SaveSafe(b.path, data) // 等硬盘时不占着锁，网页还要读列表
	}
	if err != nil {
		b.mu.Lock()
		b.dirty = true
		b.mu.Unlock()
	}
	return err
}

func (b *Backups) Has(fp string) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.m[fp] != nil
}

// Digest 读取原始校验值。只在完成传输并核对内容后更新，扫描结果不能充当原件。
func (b *Backups) Digest(fp string) string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if rec := b.m[fp]; rec != nil {
		return rec.Digest
	}
	return ""
}

func (b *Backups) Verified(fp, sum string) {
	if b == nil || sum == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if rec := b.m[fp]; rec != nil && rec.Digest != sum {
		rec.Digest, b.dirty = sum, true
	}
}

// File 是这份备份记着的位置，没有记录时是空的。
func (b *Backups) File(fp string) string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if rec := b.m[fp]; rec != nil {
		return rec.File
	}
	return ""
}

// snapshot 是存进备份记录的列表项：去掉只对原主人有意义、或者只在显示时才算的字段。
func snapshot(e VideoEntry) VideoEntry {
	e.Origin, e.OriginName, e.Holders, e.Suggest, e.Missing, e.Backup, e.Old, e.Local = "", "", nil, "", false, false, false, false
	return e
}

// Add 记下一个备份。
func (b *Backups) Add(fp string, rec Backup) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rec.Entry = snapshot(rec.Entry)
	b.m[fp] = &rec
	b.dirty = true
}

// Stored 更新一个备份存在哪，比如删掉以后又备份了一次。
func (b *Backups) Stored(fp, share, file string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.storedLocked(fp, share, file)
}

// Seen 按扫描到的更新位置：用户自己挪过、改过名，或者换了共享文件夹以后把“备份”搬过来了。
func (b *Backups) Seen(share string, present []*VideoInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, v := range present {
		b.storedLocked(v.FP, share, path.Join(v.Dir, v.Name))
	}
}

func (b *Backups) storedLocked(fp, share, file string) {
	if rec := b.m[fp]; rec != nil && (rec.File != file || rec.Share != share) {
		rec.File, rec.Share, b.dirty = file, share, true
	}
}

// Moved 是整个共享文件夹从 from 挪到了 to，里面的东西没有变。
func (b *Backups) Moved(from, to string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, rec := range b.m {
		if rec.Share == from {
			rec.Share, b.dirty = to, true
		}
	}
}

// StoredIn 判断一个文件是不是在这个共享文件夹里备份过。备份过、现在却不在的，是用户自己删的；
// 在换掉的那个文件夹里备份过的不算。
func (b *Backups) StoredIn(fp, share string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	rec := b.m[fp]
	return rec != nil && rec.Share == share
}

// Refresh 用一位同事最新的列表更新备份记录：他自己的文件，名称和版本跟着他走，比如他改了名、多了版本。
// 先按“从谁那里备份的”记下的（Guess），在那个人、或者存着同一份备份的人的列表里见到，也补全；
// 那个人其实也是从别人那里备份来的，就改记成真正的原主人。
func (b *Backups) Refresh(peer, peerName string, entries []*VideoEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range entries {
		rec := b.m[e.FP]
		if rec == nil || e.Missing {
			continue
		}
		fresh := Backup{Digest: rec.Digest, Origin: peer, OriginName: peerName, Entry: snapshot(*e), File: rec.File, Share: rec.Share}
		ok := rec.Origin == peer
		if e.Origin != "" {
			fresh.Origin, fresh.OriginName = e.Origin, e.OriginName
			ok = rec.Guess && (rec.Origin == peer || rec.Origin == e.Origin)
		}
		if !ok {
			continue
		}
		old, _ := json.Marshal(rec)
		now, _ := json.Marshal(&fresh)
		if string(old) != string(now) {
			*rec = fresh
			b.dirty = true
		}
	}
}

// Split 把扫描到的文件分成自己的和备份。
func (b *Backups) Split(videos []*VideoInfo) (own, backups []*VideoInfo) {
	if b == nil {
		return videos, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, v := range videos {
		if b.m[v.FP] != nil {
			backups = append(backups, v)
		} else {
			own = append(own, v)
		}
	}
	return own, backups
}

// Entries 是本机有文件的备份的列表项：名称和版本照原主人的，文件信息用本机文件的（内容一样）。
func (b *Backups) Entries(present []*VideoInfo) []*VideoEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []*VideoEntry{}
	for _, v := range present {
		rec := b.m[v.FP]
		if rec == nil {
			continue
		}
		e := rec.Entry
		e.VideoInfo = *v
		e.Name, e.Dir = rec.Entry.Name, rec.Entry.Dir
		e.Origin, e.OriginName = rec.Origin, rec.OriginName
		out = append(out, &e)
	}
	return out
}

// GuessEntry 是还没在原主人的列表里见到这个文件时，先用文件名拼出来的列表项。dir 是它在对方共享文件夹里的哪个文件夹。
// 自己一个版本组，免得几个不相干的文件被当成同一个片子的几个版本。
func GuessEntry(fp, dir, name string) VideoEntry {
	n := FileVersion(name)
	return VideoEntry{
		VideoInfo: VideoInfo{FP: fp, Kind: KindOf(name), Name: name, Dir: dir},
		Group:     fp[:min(16, len(fp))], Version: max(n, 1), Versions: 1, FileVer: n,
	}
}

// IsMediaName 判断文件名是不是程序能审的文件（视频、图片、音频）。
func IsMediaName(name string) bool { return KindOf(name) != "" }
