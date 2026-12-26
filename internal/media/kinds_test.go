package media

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestKindOf(t *testing.T) {
	cases := map[string][2]string{
		"片子.MOV":   {KindVideo, "video/mp4"},
		"海报.JPEG":  {KindImage, "image/jpeg"},
		"分镜.png":   {KindImage, "image/png"},
		"封面.webp":  {KindImage, "image/webp"},
		"配音.wav":   {KindAudio, "audio/wav"},
		"音乐.mp3":   {KindAudio, "audio/mpeg"},
		"混音.m4a":   {KindAudio, "audio/mp4"},
		"工程.psd":   {"", ""},
		"素材.mxf":   {"", ""},
		"说明.txt":   {"", ""},
		"没有扩展名":    {"", ""},
		"矢量图.svg":  {"", ""}, // SVG 能带脚本，不当图片开放
		"照片.heic":  {"", ""}, // Chrome 显示不了
		"录音.aiff":  {"", ""},
		"字幕.srt":   {"", ""},
		"图.tif":    {"", ""},
		"a.b.flac": {KindAudio, "audio/flac"},
	}
	for name, want := range cases {
		if k, m := KindOf(name), ContentType(name); k != want[0] || m != want[1] {
			t.Errorf("%s：得到 %q %q，应该是 %q %q", name, k, m, want[0], want[1])
		}
	}
}

func TestImageSequences(t *testing.T) {
	var paths []string
	add := func(dir, format string, from, to, step int) {
		for i := from; i <= to; i += step {
			paths = append(paths, filepath.Join(dir, fmt.Sprintf(format, i)))
		}
	}
	add("渲染", "shot010_%04d.png", 1001, 1100, 1) // 100 帧序列
	add("渲染", "shot020_%04d.png", 1, 60, 1)      // 另一串
	add("海报", "海报_EP%02d.png", 1, 24, 1)         // 24 张，不到 30 张，照常列出
	add("精选", "IMG_%04d.JPG", 100, 3000, 70)     // 挑出来的照片，编号不连续
	add("缺帧", "f_%d.jpg", 1, 240, 1)             // 编号不补零的，张数多也算
	paths = append(paths, filepath.Join("渲染", "参考图.png"))
	// 中间缺了几帧也还算序列
	add("缺几帧", "x.%05d.png", 1, 40, 1)
	skip := imageSequences(paths)
	count := func(dir string) (n int) {
		for p := range skip {
			if filepath.Dir(p) == dir {
				n++
			}
		}
		return
	}
	if got := count("渲染"); got != 160 {
		t.Errorf("渲染文件夹应该跳过两串共 160 帧，跳过了 %d", got)
	}
	if skip[filepath.Join("渲染", "参考图.png")] {
		t.Error("不是序列里的图片不该跳过")
	}
	if got := count("海报"); got != 0 {
		t.Errorf("24 张海报不该当成序列帧：%d", got)
	}
	if got := count("精选"); got != 0 {
		t.Errorf("编号不连续的照片不该当成序列帧：%d", got)
	}
	if got := count("缺帧"); got != 240 {
		t.Errorf("不补零的序列也要跳过：%d", got)
	}
	if got := count("缺几帧"); got != 40 {
		t.Errorf("缺几帧的序列也要跳过：%d", got)
	}
}

// 扫描时视频、图片、音频都列出来，带上类型；序列帧和别的文件不列。
func TestScanKinds(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	write := func(rel string, data string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(data), 0o644)
		os.Chtimes(p, old, old)
	}
	write("片子.mp4", "video")
	write("海报.png", "poster")
	write("配乐.wav", "music")
	write("工程.psd", "psd")
	write("矢量.svg", "<svg/>")
	for i := 1; i <= 40; i++ {
		write(fmt.Sprintf("渲染/frame_%04d.png", i), fmt.Sprint("frame", i))
	}
	l := NewVideoLib("")
	scanAll(t, l, dir)
	got := map[string]string{}
	for _, v := range l.List() {
		got[v.Name] = v.Kind
	}
	want := map[string]string{"片子.mp4": KindVideo, "海报.png": KindImage, "配乐.wav": KindAudio}
	if len(got) != len(want) {
		t.Fatalf("扫描结果：%v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s 的类型是 %q，应该是 %q", k, got[k], v)
		}
	}
}

// 名字一样的视频和图片（片子和它的海报）不提示"是不是新版本"，也不能手动归到一起。
func TestVersionsKeepKindsApart(t *testing.T) {
	vs := openVersions(t, filepath.Join(t.TempDir(), "versions.json"))
	video := &VideoInfo{FP: "v", Name: "EP03.mp4", ModTime: 1}
	vs.Update([]*VideoInfo{video}, nil, true)
	poster := &VideoInfo{FP: "p", Name: "EP03.png", ModTime: 2}
	poster2 := &VideoInfo{FP: "p2", Name: "EP03_v2.png", ModTime: 3}
	vs.Update([]*VideoInfo{video, poster}, nil, true)
	vs.Update([]*VideoInfo{video, poster, poster2}, nil, true)
	list := vs.Listing([]*VideoInfo{video, poster, poster2}, nil, true)
	sug := map[string]string{}
	for _, e := range list {
		sug[e.FP] = e.Suggest
	}
	if sug["p"] != "" {
		t.Errorf("海报不该被当成视频的新版本：%q", sug["p"])
	}
	if sug["p2"] != "EP03.png" {
		t.Errorf("EP03_v2.png 应该提示是 EP03.png 的新版本：%q", sug["p2"])
	}
	var videoGroup string
	for _, e := range list {
		if e.FP == "v" {
			videoGroup = e.Group
		}
	}
	if err := vs.Move("p", videoGroup); err == nil {
		t.Error("图片不该能归到视频下面")
	}
	if err := vs.Answer("p2", true); err != nil {
		t.Fatalf("同是图片应该能归成版本：%v", err)
	}
}
