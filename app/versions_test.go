package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// noteOn 让 a 在某个人的一个文件上写一条批注。
func noteOn(t *testing.T, a *App, fp, name, owner, text string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"video":   store.VideoRef{FP: fp, Name: name, Owner: owner, FPS: 25},
		"content": store.Content{Frame: 1, Seconds: 0.04, Text: text},
	})
	if w := localPost(t, a, "/annotations", string(body)); w.Code != http.StatusOK {
		t.Fatalf("写批注失败：%d %s", w.Code, w.Body.String())
	}
}

// brief 把列表写成一行，比如 "EP03.mp4:v01不在(1) EP03.mp4:v02(0)"，括号里是批注数。
func brief(pj *Project, list []*media.VideoEntry) string {
	counts := pj.getStore().AnnCounts()
	var out []string
	for _, e := range list {
		state := ""
		if e.Missing {
			state = "不在"
		}
		out = append(out, fmt.Sprintf("%s:v%02d%s(%d)", e.Name, e.Version, state, counts[e.FP]))
	}
	return strings.Join(out, " ")
}

// 导演开着第一版写批注，剪辑这时用同名文件覆盖了导出，批注才发布：两边列表里都要能找到这条批注。
func TestAnnotationAfterOverwrite(t *testing.T) {
	a, b := newTestApp(t, "剪辑"), newTestApp(t, "导演")
	serve(t, a, b)
	serve(t, b, a)
	addMedia(t, a.pj(), "EP03.mp4", "第一版")
	syncFrom(b, a)
	first := peerNamed(b.pj(), "剪辑").Videos[0].FP

	addMedia(t, a.pj(), "EP03.mp4", "第二版，字幕改了")
	syncFrom(b, a)
	if got := brief(a.pj(), a.pj().listing()); got != "EP03.mp4:v01(0)" {
		t.Fatalf("覆盖以后，还没有批注时只列新的：%s", got)
	}
	noteOn(t, b, first, "EP03.mp4", a.me().ID, "12 秒字幕错了")
	noteOn(t, b, first, "EP03.mp4", a.me().ID, "30 秒太暗")
	syncFrom(a, b)
	const want = "EP03.mp4:v01不在(2) EP03.mp4:v02(0)"
	if got := brief(a.pj(), a.pj().listing()); got != want {
		t.Fatalf("剪辑看到的：%s", got)
	}
	syncFrom(b, a)
	if got := brief(b.pj(), peerNamed(b.pj(), "剪辑").Videos); got != want {
		t.Fatalf("导演看到的：%s", got)
	}
	for _, it := range a.pj().inboxItems() {
		if it.Video.FP != first {
			t.Errorf("提醒应该指着第一版：%+v", it)
		}
	}
	a.pj().rescan()
	a = restart(t, a)
	if got := brief(a.pj(), a.pj().listing()); got != want {
		t.Fatalf("重启以后：%s", got)
	}
}

// versions.json 坏了、上一份也没有：名称没了，但有批注的旧版本还列得出来，还能接回去，并且告诉用户。
func TestVersionsLost(t *testing.T) {
	a := newTestApp(t, "剪辑")
	addMedia(t, a.pj(), "EP03_v01.mp4", "第一版")
	first := a.pj().listing()[0]
	noteOn(t, a, first.FP, first.Name, a.me().ID, "留着的意见")
	os.Remove(filepath.Join(a.pj().config().ShareDir, store.OutDirName, "EP03_v01.mp4"))
	addMedia(t, a.pj(), "EP03_v02.mp4", "第二版")
	path := filepath.Join(a.pj().getStore().Dir(), "versions.json")
	os.Remove(path + ".bak")
	if err := os.WriteFile(path, make([]byte, 900), 0o644); err != nil {
		t.Fatal(err)
	}
	a = restart(t, a)
	list := a.pj().listing()
	if got := brief(a.pj(), list); got != "EP03_v01.mp4:v01不在(1) EP03_v02.mp4:v02(0)" {
		t.Fatalf("旧版本的批注应该还有入口：%s", got)
	}
	if list[0].Group == list[1].Group || a.pj().getVersions().Notice() == "" {
		t.Errorf("各自一个组，并且要告诉用户：%q", a.pj().getVersions().Notice())
	}
	// 新文件认得出是它的新版本，点一下就接回去了；补出来的也能照常起名
	if list[1].Suggest != "EP03_v01.mp4" {
		t.Errorf("应该问是不是新版本：%q", list[1].Suggest)
	}
	if w := localPost(t, a, "/versions/answer", `{"fp":"`+list[1].FP+`","yes":true}`); w.Code != http.StatusOK {
		t.Error(w.Body.String())
	}
	if w := localPost(t, a, "/versions/rename", `{"group":"`+list[0].Group+`","name":"第三集","renameFiles":true}`); w.Code != http.StatusOK {
		t.Error(w.Body.String())
	}
	list = a.pj().listing()
	if got := brief(a.pj(), list); got != "EP03_v01.mp4:v01不在(1) 第三集_v02.mp4:v02(0)" || list[0].Title != "第三集" || list[0].Versions != 2 {
		t.Errorf("接回去以后：%s %+v", got, list[0])
	}
	// 补出来的，批注都删了就不再列，也不留在记录里
	items, _ := a.pj().getStore().Annotations(first.FP, "")
	if w := localPost(t, a, "/annotations/"+items[0].ID+"/delete", "{}"); w.Code != http.StatusOK {
		t.Error(w.Body.String())
	}
	a.pj().rescan()
	if strings.Contains(readFile(t, path), first.FP) || brief(a.pj(), a.pj().listing()) != "第三集_v02.mp4:v02(0)" {
		t.Errorf("批注都删了以后：%s", brief(a.pj(), a.pj().listing()))
	}
}

// 批注里记错了主人的备份（以前有几种情况会把同事的片子当成自己的）：不能因为有批注，又补成自己的旧文件。
func TestAdoptSkipsBackups(t *testing.T) {
	a := newTestApp(t, "A")
	pj := a.pj()
	kept := filepath.Join(pj.config().ShareDir, store.BackupDirName, "小王", "x.mp4")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("同事的"), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	os.Chtimes(kept, past, past)
	fp, err := media.Fingerprint(kept, media.KindVideo, int64(len("同事的")))
	if err != nil {
		t.Fatal(err)
	}
	noteOn(t, a, fp, "x.mp4", a.me().ID, "主人记成了自己")
	backups := `{"` + fp + `":{"origin":"` + stranger + `","originName":"小王","entry":{"name":"x.mp4","group":"0123456789abcdef","version":1,"versions":1}}}`
	if err := os.WriteFile(filepath.Join(pj.getStore().Dir(), "backups.json"), []byte(backups), 0o644); err != nil {
		t.Fatal(err)
	}
	a = restart(t, a)
	if _, err := a.pj().getVersions().VersionOf(fp); err == nil {
		t.Error("同事的备份不该进自己的版本组")
	}
	if list := a.pj().listing(); len(list) != 1 || list[0].Origin != stranger {
		t.Errorf("应该只有一份小王的备份：%+v", list)
	}
	// 也不能每次扫描都补一遍、删一遍，一直写硬盘
	path := filepath.Join(a.pj().getStore().Dir(), "versions.json")
	os.Remove(path)
	a.pj().rescan()
	if fileExists(path) {
		t.Error("什么都没变，不该再写 versions.json")
	}
}

// versions.json 暂时读不出来：按共享文件夹打不开处理，不往回写；能读了自己恢复，名称还在。
func TestVersionsUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件权限模拟读不出来")
	}
	a := newTestApp(t, "剪辑")
	addMedia(t, a.pj(), "EP03.mp4", "片子")
	if failed, err := a.pj().renameVideo(a.pj().listing()[0].Group, "LAX43_EP03", false); err != nil || len(failed) > 0 {
		t.Fatal(err, failed)
	}
	path := filepath.Join(a.pj().getStore().Dir(), "versions.json")
	before := readFile(t, path)
	os.Chmod(path, 0)
	a = restart(t, a)
	msg := a.pj().shareError()
	if a.pj().getStore() != nil || !strings.Contains(msg, "versions.json") || strings.Contains(msg, "系统设置") {
		t.Fatalf("应该按打不开处理，并且说清楚是哪个文件：%q", msg)
	}
	a.pj().work(0)
	os.Chmod(path, 0o644)
	if readFile(t, path) != before {
		t.Fatal("读不出来的时候不能往回写")
	}
	a.pj().work(3)
	if a.pj().shareError() != "" || len(a.pj().listing()) != 1 || a.pj().listing()[0].Title != "LAX43_EP03" {
		t.Fatalf("能读了应该自己恢复，名称还在：%q %+v", a.pj().shareError(), a.pj().listing())
	}
}

// 起名：同名文件已经有了的跳过，别人的内容不变；没存成时要报错，文件也不改名；名称不能让文件藏起来。
func TestRenameVideoGuards(t *testing.T) {
	a := newTestApp(t, "剪辑")
	pj := a.pj()
	dir := filepath.Join(pj.config().ShareDir, store.OutDirName)
	addMedia(t, pj, "粗剪.mp4", "要改名的")
	group := pj.listing()[0].Group
	if err := os.WriteFile(filepath.Join(dir, "LAX_v01.mp4"), []byte("别的片子"), 0o644); err != nil {
		t.Fatal(err)
	}
	rename := func(name string) (int, string) {
		w := localPost(t, a, "/versions/rename", fmt.Sprintf(`{"group":%q,"name":%q,"renameFiles":true}`, group, name))
		return w.Code, w.Body.String()
	}
	if code, body := rename("LAX"); code != http.StatusOK || !strings.Contains(body, "已经有 LAX_v01.mp4") {
		t.Errorf("同名的应该跳过并说明：%d %s", code, body)
	}
	if readFile(t, filepath.Join(dir, "LAX_v01.mp4")) != "别的片子" || readFile(t, filepath.Join(dir, "粗剪.mp4")) != "要改名的" {
		t.Error("两个文件的内容都不该变")
	}
	for _, name := range []string{".第三集", "第三集.", "a/b", " "} {
		if code, _ := rename(name); code != http.StatusBadRequest {
			t.Errorf("%q 不应该能用", name)
		}
	}
	if len(pj.listing()) != 1 {
		t.Error("文件不该从列表里消失")
	}

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	notes := pj.getStore().Dir()
	os.Chmod(notes, 0o555)
	code, body := rename("没存成的")
	os.Chmod(notes, 0o755)
	if code != http.StatusBadRequest || strings.Contains(body, "permission") {
		t.Errorf("没存成应该用中文报错：%d %s", code, body)
	}
	if !fileExists(filepath.Join(dir, "粗剪.mp4")) || pj.listing()[0].Title != "LAX" {
		t.Errorf("没存成时文件和名称都不该变：%q", pj.listing()[0].Title)
	}
}

// 版本号往后顺延以后一起改名：X_v01 要变成 X_v02、X_v02 要变成 X_v03，不能因为名字还占着就改不成。
func TestRenameShiftedVersions(t *testing.T) {
	a := newTestApp(t, "剪辑")
	pj := a.pj()
	addMedia(t, pj, "X_v01.mp4", "旧的第一版")
	old := pj.listing()[0]
	addMedia(t, pj, "X_v01.mp4", "新的第一版")
	addMedia(t, pj, "X_v02.mp4", "第二版")
	second := pj.listing()[1]
	if err := pj.getVersions().Answer(second.FP, true); err != nil {
		t.Fatal(err)
	}
	noteOn(t, a, old.FP, old.Name, a.me().ID, "晚到的批注")
	if got := brief(pj, pj.listing()); got != "X_v01.mp4:v01不在(1) X_v01.mp4:v02(0) X_v02.mp4:v03(0)" {
		t.Fatalf("前提不成立：%s", got)
	}
	if _, err := pj.fixVersionName(pj.listing()[1].FP); err == nil || !strings.Contains(err.Error(), "X_v02.mp4") {
		t.Errorf("单独改正第一个，名字还占着，要说明先改哪个：%v", err)
	}
	failed, err := pj.renameVideo(old.Group, "X", true)
	if err != nil || len(failed) > 0 {
		t.Fatalf("应该都改得成：%v %v", err, failed)
	}
	if got := brief(pj, pj.listing()); got != "X_v01.mp4:v01不在(1) X_v02.mp4:v02(0) X_v03.mp4:v03(0)" {
		t.Errorf("改名以后：%s", got)
	}
	if _, err := pj.fixVersionName(old.FP); err == nil {
		t.Error("文件已经不在的不能改正")
	}
}

// 贴了图片，写到一半去开会，回来照样能发布。
func TestPublishAfterLongDraft(t *testing.T) {
	a := newTestApp(t, "导演")
	st := a.pj().getStore()
	w := localPost(t, a, "/annotations/"+annotate(t, a, "先删掉一条，项目里就有删过的批注", "")+"/delete", "{}")
	if w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	w = localPost(t, a, "/images", string(testPNG))
	var up struct{ Name string }
	if json.Unmarshal(w.Body.Bytes(), &up); up.Name == "" {
		t.Fatalf("上传失败：%s", w.Body.String())
	}
	past := time.Now().Add(-26 * time.Hour)
	os.Chtimes(st.ImagePath(up.Name), past, past)
	a.pj().work(0)
	body := `{"video":{"fp":"0123456789abcdef0123456789abcdef","name":"x.mp4","owner":"x"},"content":{"text":"写了很久","attachments":["` + up.Name + `"]}}`
	if w = localPost(t, a, "/annotations", body); w.Code != http.StatusOK {
		t.Fatalf("第二天接着写也应该能发布：%d %s", w.Code, w.Body.String())
	}
	os.Remove(st.ImagePath(up.Name))
	if w = localPost(t, a, "/annotations", body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "过期") {
		t.Errorf("图片真的没了，要说怎么办：%s", w.Body.String())
	}
}
