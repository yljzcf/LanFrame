package main

import (
	"fmt"
	"slices"
	"testing"

	"lanreview/internal/media"
)

// 新文件的标记：第一次见到的人已有的不算，后来放的算；打开过就没有了，重启以后还记得；不影响提醒的数字。
func TestUnopened(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	put := func(name, content string) string {
		t.Helper()
		if code, body := upload(t, a, name, content, 0); code != 200 {
			t.Fatal(code, body)
		}
		a.pj().rescan()
		syncFrom(b, a)
		b.pj().noteFiles()
		return findName(t, a.pj().listing(), name).FP
	}
	marked := func(x *App) []string { return x.pj().unopened()[a.me().ID] }
	open := func(fp string) {
		t.Helper()
		if w := localPost(t, b, "/opened", fmt.Sprintf(`{"owner":%q,"fp":%q}`, a.me().ID, fp)); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}

	put("早就有的.mp4", "旧")
	if got := marked(b); len(got) != 0 {
		t.Fatal("第一次见到他时已有的不算新：", got)
	}
	v1, other := put("片子_v01.mp4", "一"), put("海报.png", "图")
	if got := marked(b); len(got) != 2 || !slices.Contains(got, v1) || !slices.Contains(got, other) {
		t.Fatal("后来放的都算新：", got)
	}
	if n, _ := b.pj().inboxSummary(); n != 0 {
		t.Error("新文件不能算进提醒：", n)
	}
	if got := a.pj().unopened(); len(got) != 0 {
		t.Error("自己的文件不标：", got)
	}
	v2 := put("片子_v02.mp4", "二")
	if w := localPost(t, a, "/versions/answer", fmt.Sprintf(`{"fp":%q,"yes":true}`, v2)); w.Code != 200 { // A 确认是同一个片子的新版本
		t.Fatal(w.Body.String())
	}
	syncFrom(b, a)
	if open(v2); !slices.Equal(marked(b), []string{other}) {
		t.Error("看了新版本，旧版本也不用标了：", marked(b))
	}

	c := restart(t, b)
	serve(t, a, c)
	syncFrom(c, a)
	c.pj().noteFiles()
	if got := marked(c); !slices.Equal(got, []string{other}) {
		t.Error("重启以后还记得：", got)
	}
}

// 他的共享文件夹打不开时列表是空的，不能当成“他什么都没有”，不然好了以后所有文件都成了新的。
func TestUnopenedWaitsForList(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	syncFrom(b, a)
	ms, id := b.pj().members, a.me().ID
	b.pj().opened.change(func(m map[string]bool) { clear(m) })
	ms.setVideos(id, nil)
	ms.noVideos(id)
	b.pj().noteFiles()
	fp := "0123456789abcdef0123456789abcdef"
	ms.setVideos(id, []*media.VideoEntry{{VideoInfo: media.VideoInfo{FP: fp, Name: "旧.mp4"}}})
	b.pj().noteFiles()
	if got := b.pj().unopened(); len(got) != 0 {
		t.Error("文件夹打不开那会儿不算见过他的文件：", got)
	}
}
