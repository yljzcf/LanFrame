package media

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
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

// 常见的、浏览器放不了的视频格式。不列出来，但要告诉用户有几个、该怎么办，不然只会觉得文件不见了。
var unsupported = map[string]bool{
	".mkv": true, ".avi": true, ".mxf": true, ".wmv": true, ".flv": true, ".f4v": true, ".webm": true, ".3gp": true,
	".ts": true, ".mts": true, ".m2ts": true, ".mpg": true, ".mpeg": true, ".vob": true, ".rm": true, ".rmvb": true,
	".r3d": true, ".braw": true, ".ari": true,
}

// 序列帧：同一个文件夹里前缀、扩展名一样，编号大致连续的一大串图片（渲染输出、连拍）。
// 一张一张列出来没法审，还要挨个算指纹，扫描时跳过，列表里写明有多少张。
// 每集一张的封面、编了号的分镜也是连续编号，几十上百张都有，但编号一般是两三位。
// 所以编号四位以上、满 30 张的才算；编号短的，满 200 张才算。
const (
	seqMin      = 30
	seqDigits   = 4
	seqMinShort = 200
)

var reSeqNum = regexp.MustCompile(`^(.*?)(\d{1,9})$`)

// imageSequences 从图片路径里挑出属于序列帧的。
func imageSequences(paths []string) map[string]bool {
	type key struct{ dir, prefix, ext string }
	type frame struct {
		path   string
		n, len int
	}
	groups := map[key][]frame{}
	for _, p := range paths {
		name := filepath.Base(p)
		ext := filepath.Ext(name)
		m := reSeqNum.FindStringSubmatch(strings.TrimSuffix(name, ext))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		k := key{filepath.Dir(p), strings.ToLower(m[1]), strings.ToLower(ext)}
		groups[k] = append(groups[k], frame{p, n, len(m[2])})
	}
	skip := map[string]bool{}
	for _, fs := range groups {
		lo, hi, digits := fs[0].n, fs[0].n, fs[0].len
		for _, f := range fs {
			lo, hi, digits = min(lo, f.n), max(hi, f.n), min(digits, f.len)
		}
		least := seqMinShort
		if digits >= seqDigits {
			least = seqMin
		}
		// 编号大致连续才算：中间缺几帧没关系，挑出来的几张照片（IMG_0012、IMG_0347……）不算
		if len(fs) >= least && len(fs)*5 >= (hi-lo+1)*4 {
			for _, f := range fs {
				skip[f.path] = true
			}
		}
	}
	return skip
}

const fpChunk = 4 << 20

// Sampled 表示快速指纹只覆盖文件的一部分，不能用它代替完整内容核对。
func Sampled(kind string, size int64) bool { return kind == KindVideo && size > 3*fpChunk }

// Fingerprint 算一个文件的指纹，kind 是它的类型（KindOf）。
//
// 视频用“文件大小 + 开头、中间、结尾各 4MB”算 SHA-256，几十 GB 的也几乎瞬间算完：重新编码过的视频，大小和文件头一定会变。
// 音频和图片整个读一遍：WAV 有多大只看时长，换掉中间一小段，大小和三段取样都可能不变，新旧两版就分不出来了。
func Fingerprint(path, kind string, size int64) (string, error) {
	const chunk = fpChunk
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	binary.Write(h, binary.BigEndian, size)
	if !Sampled(kind, size) {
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
