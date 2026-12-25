package media

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

// VideoInfo 是共享文件夹里一个能审的文件：视频、图片或音频（Kind）。名字沿用最早只有视频的时候。
type VideoInfo struct {
	FP       string  `json:"fp"`
	Kind     string  `json:"kind"` // video | image | audio，按扩展名定（KindOf）
	Name     string  `json:"name"`
	Dir      string  `json:"dir"` // 共享文件夹里的相对目录
	Size     int64   `json:"size"`
	ModTime  int64   `json:"modTime"`
	FPS      float64 `json:"fps"`
	Frames   int     `json:"frames"`
	Duration float64 `json:"duration"`
	VFR      bool    `json:"vfr"`
	Codec    string  `json:"codec"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	path     string
}

type VideoLib struct {
	mu   sync.Mutex
	list []*VideoInfo
	byFP map[string]*VideoInfo

	// 下面两个只在扫描时用，由 scanMu 保护
	scanMu  sync.Mutex
	cache   map[string]*VideoInfo // 路径+大小+修改时间 -> 已算好的信息，避免重复算指纹；只留最近一次扫描到的
	pending map[string]string     // 还没确认写完的文件：路径 -> 上次看到的大小+修改时间
}

func NewVideoLib() *VideoLib {
	return &VideoLib{byFP: map[string]*VideoInfo{}, cache: map[string]*VideoInfo{}, pending: map[string]string{}}
}

// 文件还在导出或拷贝时不能算指纹，否则每个写到一半的状态都会被当成一个新版本。
// 修改时间超过一分钟的直接认为写完了；更新的文件要连续两次扫描大小和修改时间都不变，并且 10 秒内没再改动。
func (l *VideoLib) settled(path string, info fs.FileInfo, next map[string]string) bool {
	if info.Size() == 0 {
		return false
	}
	age := time.Since(info.ModTime())
	if age > time.Minute {
		return true
	}
	sig := fmt.Sprintf("%d|%d", info.Size(), info.ModTime().UnixNano())
	next[path] = sig
	return l.pending[path] == sig && age > 10*time.Second
}

// 能审的文件按扩展名分成三类，只收浏览器能直接播放、显示的格式（程序不转码）。
const (
	KindVideo = "video"
	KindImage = "image"
	KindAudio = "audio"
)

var (
	mediaTypes = map[string]struct{ kind, mime string }{
		// MOV 里的 H.264 浏览器也能放，统一按 mp4 告诉浏览器
		".mp4": {KindVideo, "video/mp4"},
		".m4v": {KindVideo, "video/mp4"},
		".mov": {KindVideo, "video/mp4"},

		".jpg":  {KindImage, "image/jpeg"},
		".jpeg": {KindImage, "image/jpeg"},
		".png":  {KindImage, "image/png"},
		".gif":  {KindImage, "image/gif"},
		".webp": {KindImage, "image/webp"},
		".bmp":  {KindImage, "image/bmp"},
		".avif": {KindImage, "image/avif"},

		".mp3":  {KindAudio, "audio/mpeg"},
		".wav":  {KindAudio, "audio/wav"},
		".m4a":  {KindAudio, "audio/mp4"},
		".aac":  {KindAudio, "audio/aac"},
		".flac": {KindAudio, "audio/flac"},
		".ogg":  {KindAudio, "audio/ogg"},
		".oga":  {KindAudio, "audio/ogg"},
		".opus": {KindAudio, "audio/ogg"},
	}
	reFP = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// KindOf 是文件名对应的类型（KindVideo、KindImage、KindAudio）；不是程序能审的文件时是空的。
func KindOf(name string) string { return mediaTypes[strings.ToLower(filepath.Ext(name))].kind }

// ContentType 是播放、显示这个文件时告诉浏览器的类型。
func ContentType(name string) string { return mediaTypes[strings.ToLower(filepath.Ext(name))].mime }

// 序列帧：同一个文件夹里前缀、扩展名一样，编号大致连续的一大串图片（渲染输出、连拍）。
// 一张一张列出来没法审，还要挨个算指纹，扫描时跳过。几十张以内的（比如每集一张海报）照常列出。
const seqMin = 30

var reSeqNum = regexp.MustCompile(`^(.*?)(\d{1,9})$`)

// imageSequences 从图片路径里挑出属于序列帧的。
func imageSequences(paths []string) map[string]bool {
	type key struct{ dir, prefix, ext string }
	groups := map[key][]string{}
	nums := map[string]int{}
	for _, p := range paths {
		name := filepath.Base(p)
		ext := filepath.Ext(name)
		m := reSeqNum.FindStringSubmatch(strings.TrimSuffix(name, ext))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		k := key{filepath.Dir(p), strings.ToLower(m[1]), strings.ToLower(ext)}
		groups[k] = append(groups[k], p)
		nums[p] = n
	}
	skip := map[string]bool{}
	for _, ps := range groups {
		if len(ps) < seqMin {
			continue
		}
		lo, hi := nums[ps[0]], nums[ps[0]]
		for _, p := range ps {
			lo, hi = min(lo, nums[p]), max(hi, nums[p])
		}
		// 编号大致连续才算：中间缺几帧没关系，挑出来的几张照片（IMG_0012、IMG_0347……）不算
		if len(ps)*5 >= (hi-lo+1)*4 {
			for _, p := range ps {
				skip[p] = true
			}
		}
	}
	return skip
}

func (l *VideoLib) Scan(root string) {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	type cand struct {
		path, kind string
		d          fs.DirEntry
	}
	var cands []cand
	var images []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			// 批注文件夹只在共享文件夹根目录下；别的地方叫"批注"的是用户自己的文件夹
			if path != root && ((filepath.Dir(path) == root && store.IsSyncDir(name)) || strings.HasPrefix(name, ".") || store.NestedProject(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		kind := KindOf(name)
		if strings.HasPrefix(name, ".") || kind == "" || !d.Type().IsRegular() {
			return nil
		}
		cands = append(cands, cand{path, kind, d})
		if kind == KindImage {
			images = append(images, path)
		}
		return nil
	})
	seq := imageSequences(images)
	var list []*VideoInfo
	seen := map[string]bool{}
	nextCache := map[string]*VideoInfo{}
	nextPending := map[string]string{}
	for _, c := range cands {
		if seq[c.path] {
			continue
		}
		info, err := c.d.Info()
		if err != nil {
			continue
		}
		key := fmt.Sprintf("%s|%d|%d", c.path, info.Size(), info.ModTime().UnixNano())
		v := l.cache[key]
		if v == nil {
			if !l.settled(c.path, info, nextPending) {
				continue
			}
			fp, err := Fingerprint(c.path, info.Size())
			if err != nil {
				log.Printf("算指纹失败 %s：%v", c.path, err)
				continue
			}
			rel, _ := filepath.Rel(root, filepath.Dir(c.path))
			v = &VideoInfo{FP: fp, Kind: c.kind, Name: c.d.Name(), Dir: filepath.ToSlash(rel), Size: info.Size(),
				ModTime: info.ModTime().UnixMilli(), path: c.path}
			// 只有视频要读帧表；图片的尺寸、音频的时长由浏览器读
			if c.kind == KindVideo {
				if m, err := probeMP4(c.path); err == nil {
					v.FPS, v.Frames, v.Duration, v.VFR = m.fps, m.frames, m.duration, m.vfr
					v.Codec, v.Width, v.Height = m.codec, m.width, m.height
				} else {
					log.Printf("读取视频信息失败 %s：%v", c.path, err)
				}
			}
		}
		nextCache[key] = v
		// 内容完全相同的两个文件只列一个
		if !seen[v.FP] {
			seen[v.FP] = true
			list = append(list, v)
		}
	}
	l.cache, l.pending = nextCache, nextPending
	sort.Slice(list, func(i, j int) bool {
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].ModTime < list[j].ModTime
	})
	byFP := map[string]*VideoInfo{}
	for _, v := range list {
		byFP[v.FP] = v
	}
	l.mu.Lock()
	l.list, l.byFP = list, byFP
	l.mu.Unlock()
}

func (l *VideoLib) List() []*VideoInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*VideoInfo{}, l.list...)
}

func (l *VideoLib) Get(fp string) *VideoInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byFP[fp]
}

// Fingerprint 用"文件大小 + 开头、中间、结尾各 4MB"算 SHA-256，大文件也几乎瞬间算完。
func Fingerprint(path string, size int64) (string, error) {
	const chunk = 4 << 20
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	binary.Write(h, binary.BigEndian, size)
	if size <= 3*chunk {
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
	} else {
		for _, off := range []int64{0, size/2 - chunk/2, size - chunk} {
			if _, err := io.Copy(h, io.NewSectionReader(f, off, chunk)); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:32], nil
}

// Formats 返回扫描器实际支持的扩展名，供网页分类和帮助使用。
func Formats() map[string][]string {
	formats := map[string][]string{}
	for ext, info := range mediaTypes {
		formats[info.kind] = append(formats[info.kind], strings.TrimPrefix(ext, "."))
	}
	for _, list := range formats {
		sort.Strings(list)
	}
	return formats
}
