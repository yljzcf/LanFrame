package media

import (
	"strings"
	"testing"

	"lanreview/internal/store"
)

func TestCleanEntries(t *testing.T) {
	fp, group := strings.Repeat("0a", 16), strings.Repeat("0b", 8)
	id, _, err := store.LoadIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entry := func(f func(e *VideoEntry)) *VideoEntry {
		e := &VideoEntry{VideoInfo: VideoInfo{FP: fp, Name: "x.mp4", Kind: KindVideo}, Group: group, Version: 1, Versions: 1}
		f(e)
		return e
	}
	bad := map[string]*VideoEntry{
		"空项":     nil,
		"指纹":     entry(func(e *VideoEntry) { e.FP = `"><i>` }),
		"大写的指纹":  entry(func(e *VideoEntry) { e.FP = strings.ToUpper(fp) }),
		"版本组":    entry(func(e *VideoEntry) { e.Group = `"><b>` }),
		"没有版本组":  entry(func(e *VideoEntry) { e.Group = "" }),
		"原主人":    entry(func(e *VideoEntry) { e.Origin = "x" }),
		"没有名字":   entry(func(e *VideoEntry) { e.Name = "\n" }),
		"名字太长":   entry(func(e *VideoEntry) { e.Name = strings.Repeat("长", 256) + ".mp4" }),
		"视频名称太长": entry(func(e *VideoEntry) { e.Title = strings.Repeat("长", 101) }),
		"大小是负的":  entry(func(e *VideoEntry) { e.Size = -1 }),
	}
	for name, e := range bad {
		if out := CleanEntries([]*VideoEntry{e}); len(out) != 0 {
			t.Errorf("%s 不对的应该丢掉：%+v", name, out[0])
		}
	}
	good := entry(func(e *VideoEntry) {
		e.Origin, e.OriginName = id.ID, strings.Repeat("名", 50)
		e.Dir = "分享/第1集"
		e.Suggest, e.Holders, e.Backup, e.Old, e.Local = "x", []string{"x"}, true, true, true
	})
	out := CleanEntries([]*VideoEntry{nil, good, nil})
	if len(out) != 1 || out[0].Name != "x.mp4" || out[0].Dir != "分享/第1集" || len([]rune(out[0].OriginName)) != store.MaxPersonName {
		t.Fatalf("好的应该留下：%+v", out)
	}
	if e := out[0]; e.Suggest != "" || e.Holders != nil || e.Backup || e.Old || e.Local {
		t.Errorf("只给本机网页用的字段不听对方的：%+v", e)
	}
	if out := CleanEntries(nil); out == nil {
		t.Error("空列表不能是 nil，nil 表示还没取到")
	}
	// 类型按文件名定；这里认不出的格式才听对方的，而且只能是三种之一
	for _, c := range [][3]string{{"a.png", "video", KindImage}, {"a.mkv", "audio", KindAudio}, {"a.mkv", "<b>", KindVideo}} {
		if got := cleanKind(c[1], c[0]); got != c[2] {
			t.Errorf("%s 说是 %s：%s，应该是 %s", c[0], c[1], got, c[2])
		}
	}
}
