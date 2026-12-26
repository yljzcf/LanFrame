package main

import (
	"context"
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

// webState 是网页拿到的状态里，这里要看的部分。
type webState struct {
	Notice   string
	Projects []struct {
		ID             string
		Opening, Error bool
	}
	Project struct {
		Opening    bool
		ShareError string
		Notice     string
		Scan       *struct{ Done, Total int }
		Skipped    *struct {
			Seq                  int
			Unsupported, Folders *media.Names
		}
		Mine []media.VideoEntry
	}
}

func stateOf(t *testing.T, a *App) (s webState) {
	t.Helper()
	w := localDo(a, "GET", "/api/state?p="+a.pj().id, "")
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || w.Code != http.StatusOK {
		t.Fatalf("取不到状态：%d %v %s", w.Code, err, w.Body.String())
	}
	return s
}

func (s webState) names() string {
	var out []string
	for _, v := range s.Project.Mine {
		n := v.Name
		if v.Missing {
			n += "(不在)"
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

// drop 直接放一个文件进“分享”，不扫描。
func drop(t *testing.T, pj *Project, name, content string) string {
	t.Helper()
	p := filepath.Join(pj.config().ShareDir, store.OutDirName, name)
	regressionCheck(t, os.WriteFile(p, []byte(content), 0o644))
	setTime(t, p, time.Now().Add(-time.Hour))
	return p
}

// 程序刚打开：界面马上能用，共享文件夹在后台打开，文件边查边列出来；没查完时不说谁“文件已不在”，同事也先不取列表。
func TestOpenInBackground(t *testing.T) {
	a := newTestApp(t, "剪辑")
	pj := a.pj()
	addMedia(t, pj, "EP00.mp4", "删掉的")
	noteOn(t, a, pj.listing()[0].FP, "EP00.mp4", a.me().ID, "这条还在")
	regressionCheck(t, os.Remove(filepath.Join(pj.config().ShareDir, store.OutDirName, "EP00.mp4")))
	for i := 1; i <= 3; i++ {
		drop(t, pj, fmt.Sprintf("EP%02d.mp4", i), fmt.Sprint("内容", i))
	}

	b, err := newApp(a.dataDir, 0) // 还没轮到后台
	regressionCheck(t, err)
	settleAfter(t, b)
	s := stateOf(t, b)
	if !s.Project.Opening || !s.Projects[0].Opening || s.Projects[0].Error || s.Project.ShareError != "" || s.names() != "" {
		t.Fatalf("刚打开时应该说明正在打开：%+v", s)
	}
	for path, body := range map[string]string{"/annotations": `{}`, "/versions/rename": `{"group":"x","name":"y"}`, "/versions/move": `{}`, "/info": `{"name":"新名字"}`} {
		if w := localPost(t, b, path, body); w.Code != http.StatusBadRequest || strings.TrimSpace(w.Body.String()) != errShareOpening.Error() {
			t.Errorf("%s：%d %s", path, w.Code, w.Body.String())
		}
	}

	setVar(t, &scanBudget, 0) // 一片只查一个
	regressionCheck(t, b.pj().tryOpen())
	if s = stateOf(t, b); s.Project.Opening || s.Project.Scan == nil {
		t.Fatalf("打开了、一个都还没查，也要说正在检查：%+v", s)
	}
	c := newTestApp(t, "导演")
	serve(t, b, c)
	for i, want := range []string{"EP03.mp4", "EP03.mp4 EP02.mp4"} { // 新的先查
		if !b.pj().scanSlice(0) {
			t.Fatal("应该还没查完")
		}
		s = stateOf(t, b)
		if s.Project.Opening || s.Project.Scan == nil || s.Project.Scan.Done != i+1 || s.Project.Scan.Total != 3 || !sameNames(s.names(), want) {
			t.Fatalf("查了 %d 个：%+v %s", i+1, s.Project.Scan, s.names())
		}
		if strings.Contains(s.names(), "不在") {
			t.Fatalf("没查完，不能说谁不在了：%s", s.names())
		}
		syncFrom(c, b)
		if p := peerNamed(c.pj(), "剪辑"); !p.Scanning || p.Videos != nil {
			t.Fatalf("没查完，同事不该取列表：%+v", p)
		}
	}
	b.pj().rescan()
	if s = stateOf(t, b); s.Project.Scan != nil || !sameNames(s.names(), "EP00.mp4(不在) EP01.mp4 EP02.mp4 EP03.mp4") {
		t.Fatalf("查完了：%+v %s", s.Project.Scan, s.names())
	}
	syncFrom(c, b)
	if p := peerNamed(c.pj(), "剪辑"); p.Scanning || len(p.Videos) != 4 {
		t.Errorf("查完以后同事应该拿到列表：%+v", p)
	}
}

func sameNames(a, b string) bool {
	x, y := map[string]bool{}, map[string]bool{}
	for _, n := range strings.Fields(a) {
		x[n] = true
	}
	for _, n := range strings.Fields(b) {
		y[n] = true
	}
	return fmt.Sprint(x) == fmt.Sprint(y)
}

// 用着的时候又放进来一批：原来的都还在，同事照样能取；整个文件夹改了名的，没认完之前先不给同事，也不说谁不在了。
func TestScanMoreFilesLater(t *testing.T) {
	a, b := newTestApp(t, "剪辑"), newTestApp(t, "导演")
	serve(t, a, b)
	pj := a.pj()
	for i := 1; i <= 3; i++ {
		addMedia(t, pj, fmt.Sprintf("旧%d.mp4", i), fmt.Sprint("旧", i))
	}
	for _, e := range pj.listing() {
		noteOn(t, a, e.FP, e.Name, a.me().ID, "批注")
	}
	setVar(t, &scanBudget, 0)
	drop(t, pj, "新1.mp4", "新1")
	drop(t, pj, "新2.mp4", "新2")
	if !pj.scanSlice(0) || pj.scanning() {
		t.Fatal("还剩一个没查，但原来的都在，不算在整理")
	}
	syncFrom(b, a)
	if p := peerNamed(b.pj(), "剪辑"); p.Scanning || len(p.Videos) != 4 {
		t.Fatalf("查好的应该先给同事：%+v", p)
	}
	if w := localPost(t, a, "/versions/rename", fmt.Sprintf(`{"group":%q,"name":"起个名","renameFiles":true}`, pj.listing()[0].Group)); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "正在检查文件") {
		t.Errorf("没查完时改文件名会漏改，应该等一下：%d %s", w.Code, w.Body.String())
	}
	pj.rescan()

	dir := filepath.Join(pj.config().ShareDir, store.OutDirName)
	regressionCheck(t, os.Mkdir(filepath.Join(dir, "第一季"), 0o755))
	for i := 1; i <= 3; i++ {
		regressionCheck(t, os.Rename(filepath.Join(dir, fmt.Sprintf("旧%d.mp4", i)), filepath.Join(dir, "第一季", fmt.Sprintf("旧%d.mp4", i))))
	}
	for pj.scanSlice(0) {
		if s := stateOf(t, a); !pj.scanning() || strings.Contains(s.names(), "不在") {
			t.Fatalf("挪了地方还没认完：%v %s", pj.scanning(), s.names())
		}
		syncFrom(b, a)
		if p := peerNamed(b.pj(), "剪辑"); len(p.Videos) != 4 && len(p.Videos) != 5 {
			t.Fatalf("同事那边应该还是原来的：%+v", p.Videos)
		}
	}
	if s := stateOf(t, a); pj.scanning() || len(s.Project.Mine) != 5 || strings.Contains(s.names(), "不在") {
		t.Errorf("认完了：%s", s.names())
	}
}

// 程序开着的时候共享文件夹被改名、拔掉：马上说出来，不在原来的位置建空文件夹，不把文件当成被删了；回来以后自动恢复。
func TestShareGoneWhileRunning(t *testing.T) {
	a, b := newTestApp(t, "剪辑"), newTestApp(t, "导演")
	serve(t, a, b)
	serve(t, b, a)
	pj := a.pj()
	addMedia(t, pj, "EP03.mp4", "片子")
	noteOn(t, a, pj.listing()[0].FP, "EP03.mp4", a.me().ID, "批注")
	addMedia(t, b.pj(), "导演的.mp4", "导演的")
	syncFrom(b, a)
	syncFrom(a, b)

	dir := pj.config().ShareDir
	regressionCheck(t, os.Rename(dir, dir+"-改名了"))
	pj.work(1)
	s := stateOf(t, a)
	if !strings.Contains(s.Project.ShareError, "不见了") || !s.Projects[0].Error || s.Project.Opening || s.names() != "" {
		t.Fatalf("应该说明共享文件夹不见了：%+v", s)
	}
	fp := peerNamed(pj, "导演").Videos[0].FP
	for path, body := range map[string]string{"/annotations": `{}`, "/rescan": ``, "/open-share": ``, "/open-backup": ``, "/backup": fmt.Sprintf(`{"owner":%q,"fp":%q}`, b.me().ID, fp)} {
		if w := localPost(t, a, path, body); w.Code != http.StatusBadRequest || !hasChinese(w.Body.String()) {
			t.Errorf("%s 应该说明用不了：%d %s", path, w.Code, w.Body.String())
		}
	}
	pj.work(3) // 每 15 秒再试一次
	syncFrom(a, b)
	syncFrom(b, a)
	if fileExists(dir) {
		t.Fatal("不能在原来的位置建一个空文件夹")
	}
	if p := peerNamed(b.pj(), "剪辑"); len(p.Videos) != 1 || p.Videos[0].Missing {
		t.Errorf("同事那边应该还是原来的列表：%+v", p.Videos)
	}

	regressionCheck(t, os.Rename(dir+"-改名了", dir))
	pj.work(4)
	if pj.getStore() != nil {
		t.Error("15 秒才试一次，这次还没轮到")
	}
	pj.work(6)
	if s := stateOf(t, a); s.Project.ShareError != "" || s.names() != "EP03.mp4" || pj.getStore().AnnCounts()[pj.listing()[0].FP] != 1 {
		t.Errorf("回来以后应该恢复：%+v", s)
	}
}

// 里面有读不了的子文件夹：重启以后照样能打开，说明是哪个；共享文件夹自己没有权限时，不把人支到系统的隐私设置里去。
func TestOpenWithUnreadableSubfolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件夹权限模拟")
	}
	a := newTestApp(t, "剪辑")
	addMedia(t, a.pj(), "EP03.mp4", "片子")
	private := filepath.Join(a.pj().config().ShareDir, store.OutDirName, "从旧硬盘拷来的")
	regressionCheck(t, os.Mkdir(private, 0))
	defer os.Chmod(private, 0o755)
	a = restart(t, a)
	s := stateOf(t, a)
	if s.Project.ShareError != "" || s.names() != "EP03.mp4" || s.Project.Skipped == nil || s.Project.Skipped.Folders == nil || s.Project.Skipped.Folders.Names[0] != "分享/从旧硬盘拷来的" {
		t.Fatalf("应该能打开，并说明哪个文件夹读不了：%+v", s.Project)
	}
	// 重新选同一个文件夹、新加一个项目用这样的文件夹，也都可以
	other := newTestApp(t, "导演")
	dir := t.TempDir()
	regressionCheck(t, os.Mkdir(filepath.Join(dir, "读不了"), 0))
	defer os.Chmod(filepath.Join(dir, "读不了"), 0o755)
	if _, _, err := other.addProject(context.Background(), newProject{Code: "另一个项目 2", Name: "二", Dir: dir}); err != nil {
		t.Errorf("里面有读不了的子文件夹也应该能用：%v", err)
	}
	os.Chmod(filepath.Join(dir, store.OutDirName, "读不了"), 0o755)

	share := a.pj().config().ShareDir
	os.Chmod(share, 0)
	defer os.Chmod(share, 0o755)
	a.pj().work(1)
	if msg := a.pj().shareError(); !strings.Contains(msg, "权限") || strings.Contains(msg, "隐私与安全性") {
		t.Errorf("是文件夹自己的权限不够：%s", msg)
	}
	os.Chmod(share, 0o755)
	a.pj().work(3)
	if a.pj().shareError() != "" || len(a.pj().listing()) != 1 {
		t.Errorf("放开权限以后应该恢复：%s", a.pj().shareError())
	}
}

// 起名、改文件名以后马上就在列表里，刚导出不到一分钟的也一样。
func TestRenameFreshFile(t *testing.T) {
	a := newTestApp(t, "剪辑")
	pj := a.pj()
	p := filepath.Join(pj.config().ShareDir, store.OutDirName, "粗剪.mp4")
	regressionCheck(t, os.WriteFile(p, []byte("刚导出"), 0o644))
	setTime(t, p, time.Now().Add(-20*time.Second))
	pj.videos.Written(p) // 已经等过了
	pj.rescan()
	if failed, err := pj.renameVideo(pj.listing()[0].Group, "LAX43_EP03", true); err != nil || len(failed) > 0 {
		t.Fatal(failed, err)
	}
	if l := pj.listing(); len(l) != 1 || l[0].Name != "LAX43_EP03_v01.mp4" {
		t.Errorf("改名以后应该马上列出来：%+v", l)
	}
}

// 记录坏了、用上一份恢复了，要告诉用户；看过就收起来，不再提。
func TestNotices(t *testing.T) {
	a := newTestApp(t, "剪辑")
	addMedia(t, a.pj(), "EP03.mp4", "片子")
	group := a.pj().listing()[0].Group
	for _, name := range []string{"一", "LAX43_EP03"} {
		if _, err := a.pj().renameVideo(group, name, false); err != nil {
			t.Fatal(err)
		}
	}
	regressionCheck(t, a.setNickname("剪辑二"))
	regressionCheck(t, os.WriteFile(filepath.Join(a.pj().getStore().Dir(), "versions.json"), make([]byte, 100), 0o644))
	regressionCheck(t, os.WriteFile(filepath.Join(a.dataDir, "config.json"), nil, 0o644))
	regressionCheck(t, os.WriteFile(filepath.Join(a.dataDir, "identity.key"), nil, 0o600))
	me := a.me().ID
	a = restart(t, a)
	s := stateOf(t, a)
	if a.config().Nickname != "剪辑" || !strings.Contains(s.Notice, "设置的记录坏了") || strings.Contains(s.Notice, "身份") {
		t.Errorf("设置应该用上一份：%q %q", a.config().Nickname, s.Notice)
	}
	if a.me().ID != me {
		t.Error("身份有两份一样的，坏了一份应该还是原来的身份")
	}
	if a.pj().listing()[0].Title != "一" || !strings.Contains(s.Project.Notice, "名称和版本分组") {
		t.Errorf("名称应该用上一份：%q", s.Project.Notice)
	}
	for _, path := range []string{"/api/notice/ok", "/api/p/" + a.pj().id + "/notice/ok"} {
		if w := localDo(a, "POST", path, ""); w.Code != http.StatusOK {
			t.Fatalf("%s：%d", path, w.Code)
		}
	}
	if s := stateOf(t, a); s.Notice != "" || s.Project.Notice != "" {
		t.Errorf("看过就收起来：%q %q", s.Notice, s.Project.Notice)
	}
	if s := stateOf(t, restart(t, a)); s.Notice != "" || s.Project.Notice != "" {
		t.Errorf("已经修好了，不该再提：%q %q", s.Notice, s.Project.Notice)
	}

	// 两份都坏了：从头开始，也打得开
	for _, name := range []string{"config.json", "config.json.bak", "identity.key", "identity.key.bak"} {
		regressionCheck(t, os.WriteFile(filepath.Join(a.dataDir, name), []byte("\x00\x00"), 0o600))
	}
	b, err := newApp(a.dataDir, 0)
	if err != nil || b.me().ID == me || b.config().Nickname != "" || !strings.Contains(b.notice.text(), "重新加入") || !strings.Contains(b.notice.text(), "换了一个新的") {
		t.Fatalf("应该从头开始，并且说清楚：%v %q", err, b.notice.text())
	}
	if c, err := newApp(a.dataDir, 0); err != nil || c.me().ID != b.me().ID || c.notice.text() != "" {
		t.Errorf("新的身份应该存下来了：%v", err)
	}
}

// 用户正在看的项目先查，别的等它；卡住了也不会一直等。
func TestViewedProjectFirst(t *testing.T) {
	a := newTestApp(t, "剪辑")
	first, second := a.pj(), addTestProject(t, a, "第二个项目 2", "二")
	setVar(t, &turnWait, 300*time.Millisecond)
	localDo(a, "GET", "/api/state?p="+second.id, "")
	second.mu.Lock()
	second.scanned = nil // 正在查
	second.mu.Unlock()
	begin := time.Now()
	second.turn()()
	if d := time.Since(begin); d > 200*time.Millisecond {
		t.Errorf("正在看的不用等：%v", d)
	}
	begin = time.Now()
	first.turn()()
	if d := time.Since(begin); d < 200*time.Millisecond || d > 2*time.Second {
		t.Errorf("别的等一会儿，但不会一直等：%v", d)
	}
	second.rescan()
	begin = time.Now()
	first.turn()()
	if d := time.Since(begin); d > 200*time.Millisecond {
		t.Errorf("它查完了就不用等：%v", d)
	}
}

// 正在查文件时，用户把里面的文件夹改了名：不能误报“文件已不在”，也不能这样告诉同事。
func TestRenameFolderWhileScanning(t *testing.T) {
	a, b := newTestApp(t, "剪辑"), newTestApp(t, "导演")
	pj := a.pj()
	out := filepath.Join(pj.config().ShareDir, store.OutDirName)
	regressionCheck(t, os.Mkdir(filepath.Join(out, "第一季"), 0o755))
	for i := range 5 {
		drop(t, pj, fmt.Sprintf("第一季/EP%02d.mp4", i), fmt.Sprint("片子", i))
	}
	pj.rescan()
	for _, e := range pj.listing() {
		noteOn(t, a, e.FP, e.Name, a.me().ID, "意见")
	}
	serve(t, a, b)
	syncFrom(b, a)
	missing := func() (self, peer int) {
		return strings.Count(brief(pj, pj.listing()), "不在"), strings.Count(brief(b.pj(), peerNamed(b.pj(), "剪辑").Videos), "不在")
	}

	// 没有查过的记录，全部重新查。最先查的是一个很大的音频，查它的时候后面几个所在的文件夹改了名
	big := filepath.Join(out, "全集混音.wav")
	regressionCheck(t, os.WriteFile(big, []byte("混音"), 0o644))
	regressionCheck(t, os.Truncate(big, 1<<30))
	setTime(t, big, time.Now().Add(-2*time.Minute))
	pj.mu.Lock()
	pj.videos, pj.scanned = media.NewVideoLib(""), nil
	pj.mu.Unlock()
	time.AfterFunc(50*time.Millisecond, func() { os.Rename(filepath.Join(out, "第一季"), filepath.Join(out, "第1季")) })
	if more := pj.scanSlice(time.Minute); !more {
		t.Error("改了名的还没看到，不能算查完")
	}
	syncFrom(b, a)
	if self, peer := missing(); self+peer > 0 || !pj.scanning() {
		t.Errorf("只是改了文件夹的名字，自己看到 %d 个不在，同事看到 %d 个", self, peer)
	}
	pj.rescan()
	syncFrom(b, a)
	if self, peer := missing(); self+peer > 0 || pj.scanning() || len(peerNamed(b.pj(), "剪辑").Videos) != 6 {
		t.Errorf("查完以后：自己看到 %d 个不在，同事看到 %d 个，正在查=%v", self, peer, pj.scanning())
	}
}
