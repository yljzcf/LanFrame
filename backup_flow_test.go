package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// ---- 测试用的小工具 ----

// spy 记下同事收到的请求，还能让某些请求走别的处理。
type spy struct {
	cut  func() // 断开现在的所有连接，相当于网断了一下
	mu   sync.Mutex
	urls []string
	hook func(w http.ResponseWriter, r *http.Request) bool // 返回 true 表示已经处理了
}

func (s *spy) count(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, u := range s.urls {
		if strings.HasPrefix(u, prefix) {
			n++
		}
	}
	return n
}

func (s *spy) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.urls = nil
}

func (s *spy) set(hook func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = hook
}

// spyOn 让 b 能连上 a，并记下 a 收到的请求。
func spyOn(t *testing.T, a, b *App) *spy {
	t.Helper()
	s := &spy{}
	h := a.routes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.urls = append(s.urls, r.URL.String())
		hook := s.hook
		s.mu.Unlock()
		if hook == nil || !hook(w, r) {
			h.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	s.cut = srv.CloseClientConnections
	introduce(a, b, srv.URL)
	syncFrom(b, a)
	return s
}

// quick 把测试里会等的几个时间改短。
func quick(t *testing.T) {
	t.Helper()
	oldRetry, oldGone, oldStall, oldCheck, oldBeat, oldFree := retryBase, goneAfter, stallTimeout, checkingFrom, beatEvery, freeSpace
	retryBase, goneAfter = 10*time.Millisecond, 50*time.Millisecond
	freeSpace = func(string) (uint64, error) { return 100 << 30, nil }
	t.Cleanup(func() {
		retryBase, goneAfter, stallTimeout, checkingFrom, beatEvery, freeSpace = oldRetry, oldGone, oldStall, oldCheck, oldBeat, oldFree
	})
}

func offline(b, a *App) {
	b.peers.update(a.me().ID, func(p *Device) { p.LastSeen = 0 })
}

// until 一边安排传输一边等，直到 ok 返回真。
func until(t *testing.T, b *App, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("一直没等到：%s；%+v", what, b.downloadsView())
		}
		b.scheduleDownloads()
	}
}

// tree 列出“备份”里的所有文件（相对路径，不含隐藏文件）。
func tree(pj *Project) string {
	root := filepath.Join(pj.config().ShareDir, store.BackupDirName)
	out := []string{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return strings.Join(out, " ")
}

// parts 列出“备份”里没传完的临时文件。
func parts(pj *Project) []string {
	var out []string
	filepath.WalkDir(filepath.Join(pj.config().ShareDir, store.BackupDirName), func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, partExt) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func setTime(t *testing.T, p string, at time.Time) {
	t.Helper()
	regressionCheck(t, os.Chtimes(p, at, at))
}

// ownNames 是“我的分享”里的文件名；under 是 pj 眼里 owner 名下的列表。
func ownNames(pj *Project) string {
	mine, _ := pj.videoView()
	out := []string{}
	for _, v := range mine {
		out = append(out, v.Name)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func under(pj *Project, owner string) []*media.VideoEntry {
	_, peers := pj.videoView()
	for _, p := range peers {
		if p.ID == owner {
			return p.Videos
		}
	}
	return nil
}

// ---- 自动备份不被等上线的任务挡住（#27） ----

func TestWaitingJobDoesNotBlockAutoBackup(t *testing.T) {
	for _, manual := range []bool{false, true} {
		t.Run(fmt.Sprintf("手动=%v", manual), func(t *testing.T) {
			quick(t)
			a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
			serve(t, a, b)
			serve(t, c, b)
			localPost(t, b, "/autobackup", `{"on":true}`)
			addMedia(t, a.pj(), "A的镜头.mp4", "a")
			writeShareFile(t, a, "工程.zip", "zip")
			syncFrom(b, a)
			if manual {
				startBackup(t, b, a.me().ID, "工程.zip")
			} else {
				b.pj().autoBackup()
			}
			offline(b, a) // 还没传完，A 就关机了
			v := b.downloadsView()
			if len(v) != 1 || v[0].State != "waiting" || v[0].Wait != "在等 A 上线" || v[0].Err != "" {
				t.Fatalf("应该在等 A 上线：%+v", v)
			}
			addMedia(t, c.pj(), "C的一.mp4", "c1")
			addMedia(t, c.pj(), "C的二.mp4", "c2")
			syncFrom(b, c)
			b.pj().autoBackup()
			until(t, b, "C 的两个文件都自动备份好", func() bool { return tree(b.pj()) == "C/C的一.mp4 C/C的二.mp4" })
			if v := b.downloadsView(); v[len(v)-1].State != "waiting" {
				t.Errorf("A 的那项应该还在等：%+v", v[len(v)-1])
			}

			// 换共享文件夹仍然要等它，并说清楚是哪一项、在等什么
			_, err := b.pj().changeFolder(t.TempDir())
			name := map[bool]string{true: "工程.zip", false: "A的镜头.mp4"}[manual]
			if want := "还有 1 项备份没结束（「" + name + "」，在等 A 上线）。点左上角“传输”取消，或者等它完成后再更换"; err == nil || err.Error() != want {
				t.Errorf("还有没结束的备份，不能换共享文件夹：%v\n应该是：%s", err, want)
			}
		})
	}
}

// ---- 原文件换掉了、对方退出项目（#29、#56） ----

func TestReplacedFileGivesUp(t *testing.T) {
	quick(t)
	goneAfter = 200 * time.Millisecond
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "X.mp4", "第一次导出")
	addMedia(t, a.pj(), "Y.mp4", "第一次导出的 Y")
	syncFrom(b, a)
	manual := findName(t, under(b.pj(), a.me().ID), "X.mp4").FP
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, manual, false))
	localPost(t, b, "/autobackup", `{"on":true}`)
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, findName(t, under(b.pj(), a.me().ID), "Y.mp4").FP, true))

	// 还没轮到，A 用同名文件又导出了一次
	addMedia(t, a.pj(), "X.mp4", "第二次导出，内容不一样")
	addMedia(t, a.pj(), "Y.mp4", "第二次导出的 Y，内容不一样")
	syncFrom(b, a)
	for range 3 {
		b.scheduleDownloads()
	}
	if v := b.downloadsView(); len(v) != 2 || v[1].State != "waiting" || !strings.Contains(v[1].Wait, "正在确认") || v[1].DoneAt != 0 {
		t.Fatalf("对方的列表可能还没扫描完，不能马上判定：%+v", v)
	}
	until(t, b, "两项都不再等", func() bool { v := b.downloadsView(); return len(v) == 1 && v[0].State == "failed" })
	v := b.downloadsView()[0]
	if v.FP != manual || v.Err != "「X.mp4」已经被替换或删除，请在左侧选最新的文件重新备份" || v.DoneAt == 0 {
		t.Errorf("手动的应该标成失败、说清怎么办，自动的撤掉：%+v", v)
	}
	b.pj().autoBackup()
	until(t, b, "新导出的自动备份好", func() bool { return tree(b.pj()) == "A/X.mp4 A/Y.mp4" })
	if got := readFile(t, filepath.Join(b.pj().config().ShareDir, store.BackupDirName, "A", "Y.mp4")); got != "第二次导出的 Y，内容不一样" {
		t.Errorf("自动备份的应该是新导出的：%q", got)
	}
}

func findName(t *testing.T, list []*media.VideoEntry, name string) *media.VideoEntry {
	t.Helper()
	for _, v := range list {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("列表里没有 %s：%+v", name, list)
	return nil
}

// 对方还在整理文件、列表还没取到、或者不在线的同事存着一份时，都不能判定“没了”。
func TestSourceOf(t *testing.T) {
	b := newTestApp(t, "B")
	pj := b.pj()
	const fp = "0123456789abcdef0123456789abcdef"
	have := []*media.VideoEntry{{VideoInfo: media.VideoInfo{FP: fp}}}
	none := []*media.VideoEntry{}
	owner := Peer{ID: "a", Name: "小王", Addr: "1.1.1.1:1", Online: true, Files: true, Videos: none}
	with := func(edit func(p *Peer)) Peer { p := owner; edit(&p); return p }
	other := func(online bool, videos []*media.VideoEntry) Peer {
		return Peer{ID: "c", Name: "小李", Addr: "2.2.2.2:2", Online: online, Files: true, Videos: videos}
	}
	video := &dlJob{Peer: "a", PeerName: "小王", Name: "X.mp4", FP: fp, Files: []*dlFile{{}}}
	folder := &dlJob{Peer: "a", PeerName: "小王", Name: "素材", Dir: true}
	for name, c := range map[string]struct {
		j          *dlJob
		peers      []Peer
		from, wait string
		gone       bool
	}{
		"原主人在线、文件还在":   {video, []Peer{with(func(p *Peer) { p.Videos = have })}, "a", "", false},
		"原主人不在，同事存着":   {video, []Peer{other(true, have)}, "c", "", false},
		"原主人不在线":       {video, []Peer{with(func(p *Peer) { p.Online = false; p.Videos = have })}, "", "在等 小王 上线", false},
		"没见过原主人":       {video, nil, "", "在等 小王 上线", false},
		"两个存着的都不在线":    {video, []Peer{with(func(p *Peer) { p.Online = false }), other(false, have)}, "", "在等 小王 或 小李 上线", false},
		"原主人换掉了，谁都没有":  {video, []Peer{owner, other(true, none)}, "", "正在确认 小王 那边还有没有这个文件", true},
		"换掉了，但小李存着":    {video, []Peer{owner, other(false, have)}, "", "在等 小李 上线", false},
		"原主人还在整理":      {video, []Peer{with(func(p *Peer) { p.Scanning = true })}, "", "小王 正在整理文件，稍等", false},
		"列表还没取到":       {video, []Peer{with(func(p *Peer) { p.Videos = nil })}, "", "小王 正在整理文件，稍等", false},
		"原主人的文件夹打不开":   {video, []Peer{with(func(p *Peer) { p.Files = false })}, "", "小王 的共享文件夹暂时打不开", false},
		"文件夹：在线就能拿":    {folder, []Peer{with(func(p *Peer) { p.Videos = nil })}, "a", "", false},
		"文件夹：别人在线也没用":  {folder, []Peer{with(func(p *Peer) { p.Online = false }), other(true, have)}, "", "在等 小王 上线", false},
		"文件夹：对方文件夹打不开": {folder, []Peer{with(func(p *Peer) { p.Files = false })}, "", "小王 的共享文件夹暂时打不开", false},
	} {
		got := pj.sourceOf(c.j, c.peers)
		if got.id != c.from || got.wait != c.wait || (got.gone != "") != c.gone {
			t.Errorf("%s：%+v", name, got)
		}
	}
	// 第一个人那里没成功，换下一个
	peers := []Peer{with(func(p *Peer) { p.Videos = have }), other(true, have)}
	video.Files[0].fails = 1
	if got := pj.sourceOf(video, peers); got.id != "c" {
		t.Errorf("原主人那里没成功，应该换小李：%+v", got)
	}

	// 对方开着程序，但版本不能互通（没有 proto 的是 0.7.6 及以前）：不能写成“在等他上线”
	id := mustIdentity(t).ID
	b.peers.seen(id, "小王", "1.1.1.1:1")
	waiting := &dlJob{Peer: id, PeerName: "小王", Dir: true}
	for _, c := range []struct {
		version string
		proto   int
		want    string
	}{
		{"", 0, "在等 小王 上线"}, // 刚发现，还没问到
		{"0.7.6", 0, "小王 的程序版本不一样，两边都更新到最新版以后接着备份"},
		{"9.0.0", protocol + 1, "小王 的程序版本不一样，两边都更新到最新版以后接着备份"},
		{"0.8.0", protocol, "在等 小王 上线"},
	} {
		b.peers.update(id, func(p *Device) { p.Version, p.Proto = c.version, c.proto })
		if got := pj.sourceOf(waiting, nil); got.wait != c.want || got.gone != "" {
			t.Errorf("版本 %q：%+v，应该是 %s", c.version, got, c.want)
		}
	}
}

func TestPeerLeavesProject(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	writeShareFile(t, a, "素材/一.txt", "1")
	addMedia(t, a.pj(), "片子.mp4", "x")
	syncFrom(b, a)
	startBackup(t, b, a.me().ID, "素材")
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, under(b.pj(), a.me().ID)[0].FP, false))
	regressionCheck(t, a.removeProject(a.pj().id))
	syncFrom(b, a)
	until(t, b, "两项都标成失败", func() bool {
		return !slices.ContainsFunc(b.downloadsView(), func(v dlView) bool { return v.State != "failed" })
	})
	for _, v := range b.downloadsView() {
		if v.Err != "对方已经不在这个项目里了" || v.DoneAt == 0 {
			t.Errorf("应该说对方已经不在项目里了：%+v", v)
		}
	}
}

// ---- 再备份一次（#28） ----

func TestBackupAgainTrustsSizeAndTime(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	old := time.Now().Add(-time.Hour)
	for i := range 40 {
		setTime(t, writeShareFile(t, a, fmt.Sprintf("镜头/镜头%d.mov", i), fmt.Sprintf("第 %02d 个", i)), old)
	}
	startBackup(t, b, a.me().ID, "镜头")
	waitDownloads(t, b)
	s.clear()
	note := startBackup(t, b, a.me().ID, "镜头")
	v := waitDownloads(t, b)[0]
	if v.State != "done" || v.Done != 40 || v.Saved != 0 || v.DoneAt == 0 || note != "" {
		t.Errorf("都已经备份过了，应该直接算完成：%+v %q", v, note)
	}
	if n := s.count("/peer/check/") + s.count("/peer/file?"); n != 0 {
		t.Errorf("大小和时间都一样的不用核对、不用传，却发了 %d 个请求", n)
	}
	if strings.Contains(tree(b.pj()), "(1)") {
		t.Errorf("不应该多出副本：%s", tree(b.pj()))
	}
}

// 时间变了、内容没变的：排队时不问对方，轮到它时才核对；核对的请求失败一次，也不能当成没有副本又传一份。
func TestBackupAgainChecksWhenItsTurn(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	old := time.Now().Add(-time.Hour)
	var src []string
	for i := range 5 {
		src = append(src, writeShareFile(t, a, fmt.Sprintf("素材/%d.txt", i), fmt.Sprintf("内容 %d", i)))
		setTime(t, src[i], old)
	}
	startBackup(t, b, a.me().ID, "素材")
	waitDownloads(t, b)
	for _, p := range src {
		setTime(t, p, old.Add(10*time.Minute))
	}
	regressionCheck(t, os.WriteFile(src[4], []byte("改过 4"), 0o644)) // 一样长，内容不同
	setTime(t, src[4], old.Add(10*time.Minute))

	s.clear()
	freeSpace = func(string) (uint64, error) { return 1, nil } // 多半不用传的，不能算进要用的空间
	startBackup(t, b, a.me().ID, "素材")
	if n := s.count("/peer/check/"); n != 0 {
		t.Errorf("排队时不应该核对内容，却问了 %d 次", n)
	}
	if v := b.downloadsView()[0]; v.State != "queued" || v.Done != 0 {
		t.Errorf("应该先排队：%+v", v)
	}
	var once sync.Once
	s.set(func(w http.ResponseWriter, r *http.Request) (failed bool) {
		if strings.HasPrefix(r.URL.Path, "/peer/check/") {
			once.Do(func() { failed = true; http.Error(w, "网断了", http.StatusBadGateway) })
		}
		return failed
	})
	v := waitDownloads(t, b)[0]
	if v.State != "done" || v.Saved != 1 {
		t.Errorf("只有改过的那个要传：%+v", v)
	}
	if got := tree(b.pj()); got != "A/素材/0.txt A/素材/1.txt A/素材/2.txt A/素材/3.txt A/素材/4 (1).txt A/素材/4.txt" {
		t.Errorf("内容没变的不应该多出副本：%s", got)
	}
}

func TestSameTime(t *testing.T) {
	base := time.Date(2026, 12, 25, 18, 3, 7, 0, time.UTC).UnixMilli()
	for _, c := range []struct {
		name          string
		local, remote int64
		want          bool
	}{
		{"完全一样", base + 123, base + 123, true},
		{"差几毫秒", base + 123, base + 128, true},
		{"本机的磁盘只存到秒", base, base + 640, true},
		{"本机的磁盘只存到偶数秒", base - 1000, base + 640, true},
		{"本机带着毫秒，差了一秒：对方又改过", base + 123, base + 1123, false},
		{"差得多", base, base + 5000, false},
	} {
		if got := sameTime(c.local, c.remote); got != c.want {
			t.Errorf("%s：%v", c.name, got)
		}
	}
}

// 对方要忙很久时一直在送空行，不算断了；真的没声音了才断开。
func TestSlowAnswersAreNotCutOff(t *testing.T) {
	quick(t)
	stallTimeout, beatEvery = 150*time.Millisecond, 0
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	s := spyOn(t, a, b)
	writeShareFile(t, a, "素材/一.txt", "1")
	slow := func(prefix string, silent bool) func(w http.ResponseWriter, r *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasPrefix(r.URL.String(), prefix) {
				return false
			}
			for range 10 { // 一共 500 毫秒，早就超过 stallTimeout
				if !silent {
					io.WriteString(w, "\n")
					http.NewResponseController(w).Flush()
				}
				select {
				case <-time.After(50 * time.Millisecond):
				case <-r.Context().Done():
					return true
				}
			}
			return false
		}
	}
	s.set(slow("/peer/files?deep=1", false))
	startBackup(t, b, a.me().ID, "素材") // 列清单慢
	s.set(slow("/peer/check/", false))
	if v := waitDownloads(t, b)[0]; v.State != "done" { // 核对慢
		t.Fatalf("对方一直在忙，不应该当成断了：%+v", v)
	}
	s.set(slow("/peer/files?deep=1", true))
	start := time.Now()
	if _, err := b.pj().startDownloads(a.me().ID, []string{"素材"}); err == nil || err.Error() != "素材："+errStalled.Error() || time.Since(start) > 450*time.Millisecond {
		t.Errorf("对方没声音了应该很快断开、说清楚：%v，等了 %v", err, time.Since(start))
	}
	// 开头送过一点，后来没声音了
	s.set(func(w http.ResponseWriter, r *http.Request) bool {
		io.WriteString(w, "\n")
		http.NewResponseController(w).Flush()
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
		return true
	})
	start = time.Now()
	if _, err := b.pj().startDownloads(a.me().ID, []string{"素材"}); err == nil || err.Error() != "素材："+errStalled.Error() || time.Since(start) > time.Second {
		t.Errorf("中途没声音了也应该很快断开：%v，等了 %v", err, time.Since(start))
	}
}

// ---- 重复选择、刚备份完（#30） ----

func TestSelectingAgainWhileQueued(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	addMedia(t, a.pj(), "EP01.mp4", "片子")
	for i := range 5 {
		writeShareFile(t, a, fmt.Sprintf("分享/素材/子/镜头%d.mov", i), fmt.Sprint("镜头", i))
	}
	writeShareFile(t, a, "分享/素材/说明.txt", "说明")
	syncFrom(b, a)
	peer := a.me().ID

	startBackup(t, b, peer, "分享/素材/子")
	if note := startBackup(t, b, peer, "分享/素材/子"); note != "选中的文件都已经在备份了" || len(b.downloadsView()) != 1 {
		t.Errorf("再选一次应该全部跳过：%q", note)
	}
	if note := startBackup(t, b, peer, "分享/素材"); note != "其中 5 个正在备份，已跳过" || b.downloadsView()[0].Files != 1 {
		t.Errorf("选上一级文件夹，应该只补没在备份的：%q %+v", note, b.downloadsView()[0])
	}
	// 自动备份排着的，又勾选了包含它的文件夹
	fp := findName(t, under(b.pj(), peer), "EP01.mp4").FP
	regressionCheck(t, b.pj().startVideoBackup(peer, fp, true))
	if note := startBackup(t, b, peer, "分享"); note != "选中的文件都已经在备份了" {
		t.Errorf("分享里的都在备份了：%q", note)
	}
	// 反过来，文件夹里有它的时候又单独点“备份”
	waitDownloads(t, b)
	if got := tree(b.pj()); strings.Contains(got, "(1)") || len(strings.Fields(got)) != 7 {
		t.Errorf("每个文件应该只有一份：%s", got)
	}
}

// 刚导出不久的文件备份完，不用等下一次扫描、也不用等“写完再过 10 秒”，马上算本机已有；还没扫描到时再点一次也不会重传。
func TestJustBackedUpCountsAtOnce(t *testing.T) {
	quick(t)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	src := writeShareFile(t, a, "分享/海报.png", "图")
	setTime(t, src, time.Now().Add(-15*time.Second))
	a.pj().videos.Written(src) // A 那边已经等它写完了
	a.pj().rescan()
	syncFrom(b, a)
	fp := under(b.pj(), a.me().ID)[0].FP

	b.pj().rescanning.Store(true) // 先拦住备份完以后的那次扫描
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, fp, false))
	waitDownloads(t, b)
	if b.pj().videos.Get(fp) != nil {
		t.Fatal("测试前提不成立：已经扫描到了")
	}
	if err := b.pj().startVideoBackup(a.me().ID, fp, false); err == nil || err.Error() != "本机已经有这个文件了" {
		t.Errorf("还没扫描到，也应该知道已经有了：%v", err)
	}
	b.pj().rescanning.Store(false)

	src = writeShareFile(t, a, "分享/海报2.png", "图二")
	setTime(t, src, time.Now().Add(-15*time.Second))
	a.pj().videos.Written(src) // A 那边已经等它写完了
	a.pj().rescan()
	syncFrom(b, a)
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, findName(t, under(b.pj(), a.me().ID), "海报2.png").FP, false))
	waitDownloads(t, b)
	if e := findName(t, under(b.pj(), a.me().ID), "海报2.png"); !e.Local {
		t.Error("备份完应该自动扫描一次，按钮马上变成对勾")
	}
	if tree(b.pj()) != "A/海报.png A/海报2.png" {
		t.Errorf("不应该多出副本：%s", tree(b.pj()))
	}
	// 自己在访达里删掉了，再点“备份”要能再来一次
	regressionCheck(t, os.Remove(filepath.Join(b.pj().config().ShareDir, store.BackupDirName, "A", "海报.png")))
	regressionCheck(t, b.pj().startVideoBackup(a.me().ID, fp, false))
	waitDownloads(t, b)
	if tree(b.pj()) != "A/海报.png A/海报2.png" {
		t.Errorf("删掉以后应该能重新备份：%s", tree(b.pj()))
	}
}
