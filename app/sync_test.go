package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// traffic 记下别人来要了哪些东西、网线上一共走了多少字节。
type traffic struct {
	mu    sync.Mutex
	hits  []string
	bytes atomic.Int64
}

func (tr *traffic) reset() {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.hits = nil
	tr.bytes.Store(0)
}

// asked 是来要过的东西（方法和路径，不带参数），按先后排。
func (tr *traffic) asked() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]string{}, tr.hits...)
}

func (tr *traffic) count(what string) (n int) {
	for _, h := range tr.asked() {
		if strings.HasPrefix(h, what) {
			n++
		}
	}
	return n
}

type countedConn struct {
	net.Conn
	n *atomic.Int64
}

func (c countedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.Add(int64(n))
	return n, err
}

func (c countedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.n.Add(int64(n))
	return n, err
}

type countedListener struct {
	net.Listener
	n *atomic.Int64
}

func (l countedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	return countedConn{c, l.n}, err
}

// watch 开一个能数流量的 a，extra 里的接口换成测试自己的。
func watch(t *testing.T, a *App, extra map[string]http.HandlerFunc) (*httptest.Server, *traffic) {
	t.Helper()
	tr, h := &traffic{}, a.routes()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tr.mu.Lock()
		tr.hits = append(tr.hits, r.Method+" "+r.URL.Path)
		tr.mu.Unlock()
		for prefix, f := range extra {
			if strings.HasPrefix(r.Method+" "+r.URL.Path, prefix) {
				f(w, r)
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	srv.Listener = countedListener{srv.Listener, &tr.bytes}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, tr
}

// goLive 让后台的同步真的跑起来（测试里平时不跑），测试结束时等它们都停下。
func goLive(t *testing.T, apps ...*App) {
	t.Helper()
	for _, a := range apps {
		a.live.Store(true)
		t.Cleanup(func() {
			a.live.Store(false)
			waitFor(t, "后台的同步停下", func() bool {
				for _, d := range a.peers.Snapshot() {
					if d.running {
						return false
					}
				}
				return true
			})
		})
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("5 秒内没有等到：%s", what)
		}
	}
}

func setVar[T any](t *testing.T, v *T, to T) {
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

// 什么都没变时，一轮只问两次版本号，不到 1 KB；写了一条新批注，只取这一条。
func TestQuietRoundIsSmall(t *testing.T) {
	setVar(t, &pushWait, time.Hour) // 两边都连得通，不用送
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	srv, tr := watch(t, a, nil)
	introduce(a, b, srv.URL)
	for i := range 300 {
		writeNote(t, a.pj(), fmt.Sprintf("第 %d 条", i))
	}
	for i := range 20 {
		addMedia(t, a.pj(), fmt.Sprintf("片段%d.mp4", i), fmt.Sprint("内容", i))
	}
	syncFrom(b, a)
	if n := len(peerNamed(b.pj(), "A").Videos); n != 20 || b.pj().getStore().Version() != 300 {
		t.Fatalf("第一轮应该都拿到：%d 个文件、%d 条批注", n, b.pj().getStore().Version())
	}

	tr.reset()
	syncFrom(b, a)
	if got := strings.Join(tr.asked(), "，"); got != "GET /peer/info，GET /peer/project" {
		t.Errorf("什么都没变，应该只问两次：%s", got)
	}
	if n := tr.bytes.Load(); n > 2000 {
		t.Errorf("什么都没变的一轮（来回加上请求头）走了 %d 字节", n)
	} else {
		t.Logf("什么都没变的一轮，网线上来回一共 %d 字节", n)
	}

	id := writeNote(t, a.pj(), "新写的")
	tr.reset()
	syncFrom(b, a)
	if got := strings.Join(tr.asked(), "，"); got != "GET /peer/info，GET /peer/project，GET /peer/records，GET /peer/record/"+id {
		t.Errorf("应该只取新写的一条：%s", got)
	}
	if n := tr.bytes.Load(); n > 5000 {
		t.Errorf("只多了一条批注，却走了 %d 字节", n)
	}
	if !b.pj().getStore().Has(id) {
		t.Error("新写的应该同步到了")
	}

	// 文件列表变了才取文件列表
	addMedia(t, a.pj(), "新的.mp4", "新的")
	tr.reset()
	syncFrom(b, a)
	if tr.count("GET /peer/videos") != 1 || tr.count("GET /peer/records") != 0 || len(peerNamed(b.pj(), "A").Videos) != 21 {
		t.Errorf("只有文件变了，应该只取文件列表：%v", tr.asked())
	}
	// 对方重新打开过（重启、换文件夹），版本号对不上了，重新对一遍清单，已经有的不再下载
	reopen(t, a.pj())
	tr.reset()
	syncFrom(b, a)
	if tr.count("GET /peer/records") != 1 || tr.count("GET /peer/record/") != 0 {
		t.Errorf("重新打开后只应该重新对清单：%v", tr.asked())
	}
	tr.reset()
	syncFrom(b, a)
	if len(tr.asked()) != 2 {
		t.Errorf("对过一遍以后又该安静了：%v", tr.asked())
	}
}

// 要清单时说"第几版以后的"，只在同一次打开里算数；对不上、乱写的，给全部。清单长的时候压缩。
func TestPeerRecordsSince(t *testing.T) {
	a := newTestApp(t, "A")
	for i := range 100 {
		writeNote(t, a.pj(), fmt.Sprint("第", i))
	}
	boot := a.pj().getStore().Boot()
	for query, want := range map[string]int{
		"": 100, "?boot=" + boot + "&since=98": 2, "?boot=" + boot + "&since=100": 0, "?boot=" + boot: 100,
		"?since=98": 100, "?boot=别的&since=98": 100, "?boot=" + boot + "&since=101": 100, "?boot=" + boot + "&since=-1": 100, "?boot=" + boot + "&since=x": 100,
	} {
		w := peerGet(a, "/peer/records"+query, map[string]string{"Accept-Encoding": "gzip"})
		body, zipped := io.Reader(w.Body), w.Header().Get("Content-Encoding") == "gzip"
		if zipped != (want == 100) {
			t.Errorf("%q：长的才压缩：%v", query, zipped)
		}
		if zipped {
			z, err := gzip.NewReader(body)
			regressionCheck(t, err)
			body = z
		}
		var out recordList
		if err := json.NewDecoder(body).Decode(&out); err != nil || out.Boot != boot || out.Ver != 100 || len(out.List) != want {
			t.Errorf("%q：应该给 %d 条：%v %s %d %d", query, want, err, out.Boot, out.Ver, len(out.List))
		}
	}
	if w := peerGet(a, "/peer/records", nil); w.Header().Get("Content-Encoding") != "" || !json.Valid(w.Body.Bytes()) {
		t.Error("没说能解压的，原样给")
	}
}

// 本机的批注库重新打开过（重启、换了文件夹），里面少了东西：对方的版本号没变，也要从头对一遍。
func TestResyncAfterReopen(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	id := writeNote(t, a.pj(), "都要有")
	syncFrom(b, a)
	regressionCheck(t, os.Remove(b.pj().getStore().RecordPath(id))) // 有人误删了
	reopen(t, b.pj())
	if b.pj().getStore().Has(id) {
		t.Fatal("重新打开以后应该少了这一条")
	}
	syncFrom(b, a)
	if !b.pj().getStore().Has(id) {
		t.Fatal("少了的应该重新拿回来")
	}
}

// 写完批注马上告诉同事，他自己来取，1 秒左右就有；这边不再送一遍。网络上没有多余的传输。
func TestNewsArrivesAtOnce(t *testing.T) {
	setVar(t, &pushWait, 25*time.Second)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	sa, ta := watch(t, a, nil)
	sb, tb := watch(t, b, nil)
	introduce(a, b, sa.URL)
	introduce(b, a, sb.URL)
	goLive(t, a, b)
	a.syncAll()
	b.syncAll()
	waitFor(t, "两边互相看到", func() bool {
		x, y := peerNamed(a.pj(), "B"), peerNamed(b.pj(), "A")
		return x != nil && x.Online && y != nil && y.Online
	})
	settle(t, a, b)
	ta.reset()
	tb.reset()

	shot, _ := a.pj().getStore().PutImage(testPNG, "png")
	start := time.Now()
	id := annotate(t, a, "刚写的", shot)
	waitFor(t, "B 拿到批注和截图", func() bool {
		return b.pj().getStore().Has(id) && len(b.pj().getStore().MissingImages()) == 0
	})
	if d := time.Since(start); d > 3*time.Second { // 平时 0.4 秒左右，留点余量给慢的机器；等下一轮的话要 10 秒
		t.Errorf("应该 1 秒左右就到：%v", d)
	} else {
		t.Logf("写完到同事拿到截图用了 %v", d)
	}
	settle(t, a, b)
	if n := tb.count("POST /peer/poke"); n != 1 {
		t.Errorf("应该告诉 B 一次：%v", tb.asked())
	}
	if tb.count("POST /peer/record") != 0 || tb.count("POST /peer/image") != 0 {
		t.Errorf("B 自己会来取，不用再送一遍：%v", tb.asked())
	}
	if ta.count("GET /peer/record/") != 1 || ta.count("GET /peer/image/") != 1 {
		t.Errorf("批注和截图应该各取一次：%v", ta.asked())
	}
	// 从同事那里收到的不再转告，不会来回嚷
	if n := ta.count("POST /peer/poke"); n != 0 {
		t.Errorf("B 只是收到，不应该再告诉别人：%v", ta.asked())
	}
	// 改了项目名、自己的文件变了，也是马上告诉。平时 10 秒一轮的同步在测试里不跑，不告诉的话等不到
	regressionCheck(t, a.pj().editInfo("新的名字"))
	waitFor(t, "B 看到新的项目名", func() bool { return b.pj().config().Name == "新的名字" })
	addMedia(t, a.pj(), "刚导出的.mp4", "刚导出的")
	waitFor(t, "B 看到新的文件", func() bool { return len(peerNamed(b.pj(), "A").Videos) == 1 })
}

// settle 等后台的同步都歇下来。
func settle(t *testing.T, apps ...*App) {
	t.Helper()
	quiet := 0
	waitFor(t, "同步歇下来", func() bool {
		for _, a := range apps {
			for _, d := range a.peers.Snapshot() {
				if d.running || d.again {
					quiet = 0
					return false
				}
			}
			for _, pj := range a.active() {
				if pj.telling.Load() {
					quiet = 0
					return false
				}
			}
		}
		quiet++
		return quiet > 20 // 接连 100 毫秒都没有动静
	})
}

// 一连串改动只告诉一次；一台电脑同时只有一轮在跑，期间又被要求的合并成一次。
func TestNewsAreBatched(t *testing.T) {
	setVar(t, &pushWait, 25*time.Second)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	var running, most atomic.Int32
	slow := func(w http.ResponseWriter, r *http.Request) {
		most.Store(max(most.Load(), running.Add(1)))
		time.Sleep(50 * time.Millisecond)
		a.peerInfo(w, r)
		running.Add(-1)
	}
	sa, ta := watch(t, a, map[string]http.HandlerFunc{"GET /peer/info": slow})
	sb, tb := watch(t, b, nil)
	introduce(a, b, sa.URL)
	introduce(b, a, sb.URL)
	syncFrom(a, b)
	syncFrom(b, a)
	goLive(t, a, b)
	ta.reset()
	for i := range 10 {
		writeNote(t, a.pj(), fmt.Sprint("连着写", i))
	}
	waitFor(t, "B 都拿到", func() bool { return b.pj().getStore().Version() == 10 })
	settle(t, a, b)
	if n := tb.count("POST /peer/poke"); n != 1 {
		t.Errorf("一连串改动应该只告诉一次：%d", n)
	}
	ta.reset()
	b.syncNow(a.me().ID)
	waitFor(t, "第一轮在跑", func() bool { return running.Load() == 1 })
	for range 20 {
		b.syncNow(a.me().ID)
	}
	settle(t, a, b)
	if n := ta.count("GET /peer/info"); n != 2 || most.Load() != 1 {
		t.Errorf("跑着的时候又要求了 20 次，应该跑完再来一次，不同时跑：一共 %d 轮，最多同时 %d", n, most.Load())
	}
}

// 只有 A 连得上 B：刚连上时先等等（B 可能马上就自己来取），一直没来才由 A 送。
func TestPushOnlyWhenPeerCannotCome(t *testing.T) {
	setVar(t, &pushWait, 25*time.Second)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	srv, tr := watch(t, b, nil) // B 不知道 A
	introduce(b, a, srv.URL)
	shot, _ := a.pj().getStore().PutImage(testPNG, "png")
	id := annotate(t, a, "A 写的", shot)
	syncFrom(a, b)
	if tr.count("POST") != 1 { // 只有握手
		t.Fatalf("刚连上，应该先等 B 自己来取：%v", tr.asked())
	}
	longAgo := func(p *Device) { p.since = time.Now().Add(-time.Minute) }
	a.peers.update(b.me().ID, longAgo)
	a.peers.came(b.me().ID, "127.0.0.1")
	syncFrom(a, b)
	if b.pj().getStore().Has(id) {
		t.Fatal("B 刚来过，说明他连得过来，不应该送")
	}
	a.peers.update(b.me().ID, func(p *Device) { p.cameAt = time.Now().Add(-time.Minute) })
	tr.reset()
	syncFrom(a, b)
	st := b.pj().getStore()
	if !st.Has(id) || len(st.MissingImages()) != 0 {
		t.Fatal("B 一直没来过，应该把批注和截图送过去")
	}
	syncFrom(a, b) // 他的版本号变了，会再对一次清单
	tr.reset()
	syncFrom(a, b)
	if len(tr.asked()) != 2 {
		t.Errorf("都送过了，应该安静下来：%v", tr.asked())
	}
	next := writeNote(t, a.pj(), "再写一条")
	tr.reset()
	syncFrom(a, b)
	if !st.Has(next) || tr.count("POST /peer/record") != 1 || tr.count("GET /peer/records") != 0 {
		t.Errorf("之后只送新增的，不用再要一次清单：%v", tr.asked())
	}
}

// 新成员第一次同步，两个同事手里都有全部的批注和图片：分头拿，每样只传一遍。
func TestPullFromSeveralPeers(t *testing.T) {
	setVar(t, &pushWait, time.Hour)
	a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
	for i := range 30 {
		img := append([]byte(fmt.Sprint("图", i)), testPNG...)
		shot, err := a.pj().getStore().PutImage(append([]byte("\x89PNG\r\n\x1a\n"), img...), "png")
		regressionCheck(t, err)
		annotate(t, a, fmt.Sprint("第", i), shot)
	}
	serve(t, a, b)
	syncFrom(b, a)
	sa, ta := watch(t, a, nil)
	sb, tb := watch(t, b, nil)
	introduce(a, c, sa.URL)
	introduce(b, c, sb.URL)
	var wg sync.WaitGroup
	for _, d := range c.peers.Snapshot() {
		wg.Go(func() { c.syncPeer(d) })
	}
	wg.Wait()
	for _, d := range c.peers.Snapshot() { // 别人占着的，下一轮补上
		c.syncPeer(d)
	}
	st := c.pj().getStore()
	if st.Version() != 30 || len(st.MissingImages()) != 0 {
		t.Fatalf("应该都拿到：%d 条批注，还缺 %d 张图", st.Version(), len(st.MissingImages()))
	}
	for _, what := range []string{"GET /peer/record/", "GET /peer/image/"} {
		if x, y := ta.count(what), tb.count(what); x+y != 30 || x == 0 || y == 0 {
			t.Errorf("%s 应该两边分头拿、一共 30 次：%d + %d", what, x, y)
		}
	}
}

// 正在从一个人那里试的图片，他其实没有：别人那边不能因为"有人在拿"就算了，要马上接着拿。
func TestBusyElsewhereIsRetried(t *testing.T) {
	setVar(t, &pushWait, time.Hour)
	a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
	shot, _ := a.pj().getStore().PutImage(testPNG, "png")
	annotate(t, a, "带截图", shot)
	serve(t, a, b)
	syncFrom(b, a)
	os.Remove(b.pj().getStore().ImagePath(shot)) // B 只有批注，没有图
	trying, enough := make(chan struct{}), make(chan struct{})
	hb := b.routes()
	sb, _ := watch(t, b, map[string]http.HandlerFunc{"GET /peer/image/": func(w http.ResponseWriter, r *http.Request) {
		close(trying)
		<-enough
		hb.ServeHTTP(w, r)
	}})
	introduce(b, c, sb.URL)
	serve(t, a, c)
	var fromA, fromB Device
	for _, d := range c.peers.Snapshot() {
		if d.ID == a.me().ID {
			fromA = d
		} else {
			fromB = d
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() { c.syncPeer(fromB) })
	<-trying
	time.AfterFunc(300*time.Millisecond, func() { close(enough) })
	if !c.syncPeer(fromA) {
		t.Error("跳过了正在拿的，应该马上再来一轮")
	}
	c.syncPeer(fromA)
	wg.Wait()
	if n := len(c.pj().getStore().MissingImages()); n != 0 {
		t.Errorf("应该从 A 那里拿到，还缺 %d 张", n)
	}
}

// 东西很多时一轮传不完，接着来；期间对方新写的排在前面，不用等旧的都传完。
func TestBacklogDoesNotBlockNews(t *testing.T) {
	setVar(t, &roundBudget, time.Duration(0)) // 每轮只传一样
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)
	for i := range 4 {
		shot, _ := a.pj().getStore().PutImage([]byte(fmt.Sprint("图", i)), "png")
		annotate(t, a, "带截图", shot)
	}
	st, d := b.pj().getStore(), b.peers.Snapshot()[0]
	if !b.syncPeer(d) || st.Version() != 1 {
		t.Fatalf("一轮传不完应该说还有：%d 条", st.Version())
	}
	fresh := writeNote(t, a.pj(), "刚写的")
	if !b.syncPeer(d) || !st.Has(fresh) || st.Version() != 2 {
		t.Error("刚写的应该先到")
	}
	for n := 0; b.syncPeer(d); n++ {
		if n > 20 {
			t.Fatal("没完没了")
		}
	}
	if st.Version() != 5 || len(st.MissingImages()) != 0 {
		t.Errorf("最后应该都有：%d 条，还缺 %d 张图", st.Version(), len(st.MissingImages()))
	}
}

// 传到一半出了错：下一轮从剩下的接着来，已经拿到的不重下，清单也不用再要一遍。
func TestResumeRecords(t *testing.T) {
	setVar(t, &pushWait, time.Hour) // 不算上送过去之前要的那份清单
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	var n atomic.Int32
	h := a.routes()
	srv, tr := watch(t, a, map[string]http.HandlerFunc{"GET /peer/record/": func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 3 {
			http.Error(w, "忙不过来", http.StatusInternalServerError)
			return
		}
		h.ServeHTTP(w, r)
	}})
	introduce(a, b, srv.URL)
	for i := range 6 {
		writeNote(t, a.pj(), fmt.Sprint("第", i))
	}
	syncFrom(b, a)
	if v := b.pj().getStore().Version(); v != 2 {
		t.Fatalf("断的时候应该有 2 条：%d", v)
	}
	syncFrom(b, a)
	if v := b.pj().getStore().Version(); v != 6 || tr.count("GET /peer/record/") != 7 || tr.count("GET /peer/records") != 1 {
		t.Errorf("应该接着拿完：%d 条，%v", v, tr.asked())
	}
}

// 拿到一半停下了（项目暂时不能用）：没拿完的要记着，恢复以后接着拿，不能因为版本号没变就再也不问。
func TestInterruptedRecordsAreKept(t *testing.T) {
	setVar(t, &pushWait, time.Hour)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	pj, h := b.pj(), a.routes()
	var n atomic.Int32
	srv, _ := watch(t, a, map[string]http.HandlerFunc{"GET /peer/record/": func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 2 {
			b.detach(pj.id)
		}
		h.ServeHTTP(w, r)
	}})
	introduce(a, b, srv.URL)
	for i := range 6 {
		writeNote(t, a.pj(), fmt.Sprint("第", i))
	}
	syncFrom(b, a)
	if v := pj.getStore().Version(); v != 2 {
		t.Fatalf("停下时应该有 2 条：%d", v)
	}
	b.attach(pj)
	syncFrom(b, a)
	if v := pj.getStore().Version(); v != 6 {
		t.Errorf("恢复以后应该接着拿完：%d 条", v)
	}
}

// 截图在 A 的电脑上坏了：发送前发现，删掉本机的，等别人那里有好的就补回来。坏的不会一遍遍传。
func TestBrokenImageHeals(t *testing.T) {
	a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
	sa, ta := watch(t, a, nil)
	introduce(a, b, sa.URL)
	serve(t, b, a)
	st := a.pj().getStore()
	shot, _ := st.PutImage(testPNG, "png")
	annotate(t, a, "带截图", shot)
	serve(t, a, c)
	syncFrom(c, a) // C 早就有一份好的

	time.Sleep(10 * time.Millisecond) // 保证修改时间不一样
	bad := append(bytes.Clone(testPNG[:len(testPNG)-1]), 'x')
	regressionCheck(t, os.WriteFile(st.ImagePath(shot), bad, 0o644))
	for range 5 {
		syncFrom(b, a)
		syncFrom(a, b)
	}
	if fileExists(st.ImagePath(shot)) || len(st.MissingImages()) != 1 {
		t.Error("坏的那份应该删掉，当成缺的")
	}
	if n := ta.count("GET /peer/image/"); n > 2 {
		t.Errorf("A 没有好的，5 轮里要了 %d 次", n)
	}
	if fileExists(b.pj().getStore().ImagePath(shot)) {
		t.Error("坏的不应该传给 B")
	}
	serve(t, c, a)
	syncFrom(a, c)
	syncFrom(b, a)
	for name, x := range map[string]*App{"A": a, "B": b} {
		if data, err := os.ReadFile(x.pj().getStore().ImagePath(shot)); err != nil || !bytes.Equal(data, testPNG) {
			t.Errorf("%s 应该补上好的一份：%v", name, err)
		}
	}
}

// 只能由这边送过去时也一样：送之前先核对，坏的不送，删掉等别人补。
func TestBrokenImageNotPushed(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	srv, tr := watch(t, b, nil) // B 不知道 A，只能由 A 送
	introduce(b, a, srv.URL)
	st := a.pj().getStore()
	good, _ := st.PutImage([]byte("好图"), "png")
	bad, _ := st.PutImage(testPNG, "png")
	annotate(t, a, "好的", good)
	annotate(t, a, "坏的", bad)
	regressionCheck(t, os.WriteFile(st.ImagePath(bad), []byte("内容变了"), 0o644))
	for range 3 {
		syncFrom(a, b)
	}
	if n := tr.count("POST /peer/image/"); n != 1 || !fileExists(b.pj().getStore().ImagePath(good)) {
		t.Errorf("应该只送好的那张：%v", tr.asked())
	}
	if fileExists(st.ImagePath(bad)) {
		t.Error("自己这份坏了，应该删掉，当成缺的")
	}
}

// 对方给的图片内容不对：10 分钟内不再要。
func TestBadImageNotRefetched(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	srv, tr := watch(t, a, map[string]http.HandlerFunc{"GET /peer/image/": func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("不是这张图"))
	}})
	introduce(a, b, srv.URL)
	shot, _ := a.pj().getStore().PutImage(testPNG, "png")
	annotate(t, a, "带截图", shot)
	for range 5 {
		syncFrom(b, a)
	}
	if n := tr.count("GET /peer/image/"); n != 1 {
		t.Errorf("内容不对的图片 5 轮里要了 %d 次，应该只要 1 次", n)
	}
}

// 送过去的图片对方不收、或者对方存不下，10 分钟内不再送。
func TestRefusedImageNotResent(t *testing.T) {
	for code, name := range map[int]string{400: "不收", 500: "存不下"} {
		a, b := newTestApp(t, "A"), newTestApp(t, "B")
		srv, tr := watch(t, b, map[string]http.HandlerFunc{"POST /peer/image/": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "不行", code)
		}})
		introduce(b, a, srv.URL)
		for i := range 3 {
			shot, _ := a.pj().getStore().PutImage([]byte(fmt.Sprint("图", i)), "png")
			annotate(t, a, "带截图", shot)
		}
		for range 5 {
			syncFrom(a, b)
		}
		want := map[int]int{400: 3, 500: 1}[code] // 存不下的话，别的图片也不用试了
		if n := tr.count("POST /peer/image/"); n != want {
			t.Errorf("对方%s：5 轮里送了 %d 次，应该是 %d 次", name, n, want)
		}
	}
}

// 本机写不进去（磁盘满了、没有权限）时，完好的图片也不能一遍遍下载。
func TestCannotSaveImage(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("这个系统上没法把文件夹设成只读")
	}
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	srv, tr := watch(t, a, nil)
	introduce(a, b, srv.URL)
	for i := range 4 {
		shot, _ := a.pj().getStore().PutImage([]byte(fmt.Sprint("图", i)), "png")
		annotate(t, a, "带截图", shot)
	}
	dir := filepath.Dir(b.pj().getStore().ImagePath("x"))
	regressionCheck(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	for range 5 {
		syncFrom(b, a)
	}
	if n := tr.count("GET /peer/image/"); n != 1 {
		t.Errorf("存不下时 5 轮里下载了 %d 次，应该试一次就停", n)
	}
	if b.pj().getStore().Version() != 4 {
		t.Error("批注照样要同步")
	}
}

// 同事发来的列表里有空项、写法不对的、会插进网页的东西：不崩溃，坏的丢掉，好的照常列出。
func TestDirtyListFromPeer(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	fp := strings.Repeat("ab", 16)
	list := `[null,
		{"fp":"\"><i>标记</i>","name":"坏.mp4","group":"0011223344556677","version":1},
		{"fp":"` + fp + `","name":"坏.mp4","group":"\"><b>","version":1},
		{"fp":"` + fp + `","name":"好\u0007的\u202e.mp4","title":"标题\n换行","kind":"<script>","group":"0011223344556677","version":1,
			"suggest":"x","holders":["x"],"backup":true,"local":true}]`
	srv, _ := watch(t, a, map[string]http.HandlerFunc{"GET /peer/videos": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(list)) }})
	introduce(a, b, srv.URL)
	syncFrom(b, a)
	got := peerNamed(b.pj(), "A").Videos
	if len(got) != 1 {
		t.Fatalf("应该只留下一个好的：%+v", got)
	}
	if v := got[0]; v.Name != "好的.mp4" || v.Title != "标题换行" || v.Kind != media.KindVideo || v.Suggest != "" || v.Holders != nil || v.Backup || v.Local {
		t.Errorf("没清干净：%+v", v)
	}
	if w := localDo(b, "GET", "/api/state", ""); w.Code != 200 || strings.Contains(w.Body.String(), "标记") {
		t.Errorf("网页拿到的状态里不应该有坏的：%d", w.Code)
	}
}

// 同事的列表看不懂（对方出错了，或者太长被截断）：他的列表没变就不再取，不能每一轮都传一遍。
func TestUnreadableListNotRefetched(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	broken := true
	h := a.routes()
	srv, tr := watch(t, a, map[string]http.HandlerFunc{"GET /peer/videos": func(w http.ResponseWriter, r *http.Request) {
		if broken {
			w.Write([]byte(`[{"fp":`))
			return
		}
		h.ServeHTTP(w, r)
	}})
	introduce(a, b, srv.URL)
	for range 5 {
		syncFrom(b, a)
	}
	if n := tr.count("GET /peer/videos"); n != 1 {
		t.Errorf("看不懂的列表 5 轮里取了 %d 次", n)
	}
	broken = false
	addMedia(t, a.pj(), "新的.mp4", "新的")
	syncFrom(b, a)
	if n := len(peerNamed(b.pj(), "A").Videos); n != 1 {
		t.Errorf("列表变了应该重新取：%d 个", n)
	}
}

// 网很慢时一张图要传很久：只要还有进展，对方就一直算在线。
func TestOnlineDuringSlowImage(t *testing.T) {
	setVar(t, &pushWait, time.Hour)
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	shot, _ := a.pj().getStore().PutImage(testPNG, "png")
	annotate(t, a, "带截图", shot)
	srv, _ := watch(t, a, map[string]http.HandlerFunc{"GET /peer/image/": func(w http.ResponseWriter, r *http.Request) {
		w.Write(testPNG[:5])
		w.(http.Flusher).Flush()
		time.Sleep(20 * time.Millisecond)
		b.peers.update(a.me().ID, func(p *Device) { p.LastSeen = 0 }) // 当成过了很久
		w.Write(testPNG[5:])
	}})
	introduce(a, b, srv.URL)
	syncFrom(b, a)
	if len(b.pj().getStore().MissingImages()) != 0 {
		t.Fatal("图片应该传完了")
	}
	if !peerNamed(b.pj(), "A").Online {
		t.Error("图片一直在传，对方应该算在线")
	}
}

// 对方还在整理自己的文件时先不取列表，留着以前的，网页上看得出他在整理。
func TestScanningPeerKeepsOldList(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	srv, tr := watch(t, a, nil)
	introduce(a, b, srv.URL)
	scanning := func() { // 刚打开，还没查完
		a.pj().mu.Lock()
		a.pj().scanned = nil
		a.pj().mu.Unlock()
	}
	scanning()
	syncFrom(b, a)
	if p := peerNamed(b.pj(), "A"); !p.Scanning || p.Videos != nil || !p.Online {
		t.Fatalf("还没取到列表时 videos 应该是 null，并且写着在整理：%+v", p)
	}
	addMedia(t, a.pj(), "一.mp4", "一") // 扫描完了
	syncFrom(b, a)
	if p := peerNamed(b.pj(), "A"); p.Scanning || len(p.Videos) != 1 {
		t.Fatalf("整理完应该取到：%+v", p)
	}
	scanning()
	os.Remove(filepath.Join(a.pj().config().ShareDir, store.OutDirName, "一.mp4"))
	tr.reset()
	syncFrom(b, a)
	if p := peerNamed(b.pj(), "A"); len(p.Videos) != 1 || tr.count("GET /peer/videos") != 0 {
		t.Errorf("对方在整理时不应该取列表，以前的留着：%+v %v", p, tr.asked())
	}
}

// 网页要的状态：每个项目在线的同事、版本不能互通的电脑、列表取到没有。
func TestStateForWeb(t *testing.T) {
	a, b := newTestApp(t, "小王"), newTestApp(t, "B")
	serve(t, a, b)
	syncFrom(b, a)
	b.peers.met(&peerInfo{ID: fakeID(), Name: "小李", Version: "0.7.6"}, "192.168.1.30:28380")
	b.peers.met(&peerInfo{ID: fakeID(), Name: "小张", Version: "0.9.0", Proto: protocol + 1}, "192.168.1.31:28380")
	b.peers.seen(fakeID(), "刚听到，还没问过版本", "192.168.1.32:28380")
	var st struct {
		Mismatch []otherVersion
		Projects []struct{ Online []string }
		Project  struct{ Peers []map[string]json.RawMessage }
	}
	regressionCheck(t, json.Unmarshal(localDo(b, "GET", "/api/state", "").Body.Bytes(), &st))
	if len(st.Projects) != 1 || len(st.Projects[0].Online) != 1 || st.Projects[0].Online[0] != "小王" {
		t.Errorf("在线的同事不对：%+v", st.Projects)
	}
	if len(st.Mismatch) != 2 || st.Mismatch[0] != (otherVersion{"小张", "0.9.0", true}) || st.Mismatch[1] != (otherVersion{"小李", "0.7.6", false}) {
		t.Errorf("版本不能互通的电脑不对：%+v", st.Mismatch)
	}
	if string(st.Project.Peers[0]["videos"]) != "[]" {
		t.Errorf("取到了，只是没有文件，应该是空数组：%s", st.Project.Peers[0]["videos"])
	}
	regressionCheck(t, json.Unmarshal(localDo(b, "GET", "/api/state?p="+b.pj().id+"&fold="+a.me().ID, "").Body.Bytes(), &st))
	if string(st.Project.Peers[0]["videos"]) != "[]" {
		t.Errorf("收起来的成员也不能是 null：%s", st.Project.Peers[0]["videos"])
	}
}

// 版本不能互通：不握手、不同步，对方显示离线，但看得到他是什么版本。
func TestDifferentProtocol(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	old := func(w http.ResponseWriter, r *http.Request) { // 0.7.6 的基本信息里没有 proto
		writeJSON(w, map[string]any{"app": appName, "id": a.me().ID, "name": "A", "port": 1, "version": "0.7.6", "rev": a.rev()})
	}
	serve(t, a, b)
	syncFrom(b, a)
	srv, tr := watch(t, a, map[string]http.HandlerFunc{"GET /peer/info": old})
	b.peers.update(a.me().ID, func(p *Device) { p.Addr = strings.TrimPrefix(srv.URL, "http://") })
	syncFrom(b, a)
	if len(tr.asked()) != 1 {
		t.Errorf("不能互通时只看基本信息：%v", tr.asked())
	}
	if p := peerNamed(b.pj(), "A"); p.Online {
		t.Error("不能互通的应该显示离线")
	}
	if m := b.mismatch(); len(m) != 1 || m[0] != (otherVersion{"A", "0.7.6", false}) {
		t.Errorf("应该说得出他是哪个版本：%+v", m)
	}
	// 旧程序来握手（请求里没有 proto）：告诉它要更新
	body, _ := json.Marshal(map[string]string{"id": fakeID(), "nonce": store.RandomHex(16)})
	resp, err := http.Post(srv.URL+"/peer/hello", "application/json", bytes.NewReader(body))
	regressionCheck(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Errorf("版本不一样的握手应该回 426：%d", resp.StatusCode)
	}
	// 基本信息和安装包照样给，旧电脑靠它们更新
	resp, err = http.Get(srv.URL + "/peer/update")
	regressionCheck(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound { // 还没有缓存
		t.Errorf("安装包接口不看版本：%d", resp.StatusCode)
	}
}

// 局域网里的电脑回一句"请改去 localhost"，不能让程序去按自己本机的按钮。
func TestNoRedirects(t *testing.T) {
	victim, a := newTestApp(t, "受害者"), newTestApp(t, "改过程序的人")
	vs, vt := watch(t, victim, nil)
	jump := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, vs.URL+"/api/update/later", http.StatusTemporaryRedirect)
	}
	// 不知道验证码的陌生人：每个请求都让程序改去它自己那里
	stranger := httptest.NewServer(http.HandlerFunc(jump))
	defer stranger.Close()
	id, addr := fakeID(), strings.TrimPrefix(stranger.URL, "http://")
	victim.peers.seen(id, "陌生人", addr)
	victim.syncPeer(victim.peers.Snapshot()[0])
	victim.addManual(addr)
	victim.hello(context.Background(), id, addr, nil)

	// 知道验证码的成员：握手正常，要东西的时候才跳转
	addMedia(t, a.pj(), "x.mp4", "x")
	shot, _ := a.pj().getStore().PutImage(testPNG, "png")
	annotate(t, a, "带截图", shot)
	ms, _ := watch(t, a, map[string]http.HandlerFunc{
		"GET /peer/record/": jump, "GET /peer/image/": jump, "GET /peer/video/": jump, "POST /peer/record": jump, "POST /peer/poke": jump,
	})
	introduce(a, victim, ms.URL)
	writeNote(t, victim.pj(), "受害者写的")
	syncFrom(victim, a)
	victim.pj().tell()
	time.Sleep(50 * time.Millisecond)
	fp := a.pj().videos.List()[0].FP
	if w := localDo(victim, "GET", "/api/p/"+victim.pj().id+"/stream/"+fp, ""); w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
		t.Errorf("播放时对方叫跳转，应该当成没有：%d %v", w.Code, w.Header())
	}
	if n := vt.count(""); n != 0 {
		t.Errorf("请求被带回了本机：%v", vt.asked())
	}
}

// 播放同事的文件时，类型按文件名定，不听对方的：他说是网页，浏览器会照办。
func TestStreamTypeByName(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	page := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<h1>假网页</h1>"))
	}
	srv, _ := watch(t, a, map[string]http.HandlerFunc{"GET /peer/video/": page})
	introduce(a, b, srv.URL)
	for name, want := range map[string]string{"x.mp4": "video/mp4", "y.png": "image/png", "z.wav": "audio/wav"} {
		addMedia(t, a.pj(), name, name)
		syncFrom(b, a)
		var fp string
		for _, v := range a.pj().videos.List() {
			if v.Name == name {
				fp = v.FP
			}
		}
		w := localDo(b, "GET", "/api/p/"+b.pj().id+"/stream/"+fp, "")
		if ct := w.Header().Get("Content-Type"); w.Code != 200 || ct != want || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s：%d %q，应该是 %q", name, w.Code, ct, want)
		}
	}
}

// people.json 用上一份恢复；暂时读不出来时不能拿空的盖掉它。
func TestPeopleFileIsSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "people.json")
	id, id2 := fakeID(), fakeID()
	ms := loadMembers(path)
	ms.seen(Device{ID: id, Name: "老王", Addr: "192.168.1.20:28380"}, projectView{})
	ms.save()
	ms.seen(Device{ID: id2, Name: "小李"}, projectView{})
	ms.save()
	regressionCheck(t, os.WriteFile(path, make([]byte, 40), 0o644)) // 断电后常见的样子
	if ms = loadMembers(path); ms.known[id].Name != "老王" || len(ms.addrs()) != 1 {
		t.Fatalf("应该用上一份恢复：%+v", ms.known)
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	regressionCheck(t, os.Chmod(path, 0))
	ms = loadMembers(path)
	ms.seen(Device{ID: id2, Name: "小李"}, projectView{})
	ms.save()
	regressionCheck(t, os.Chmod(path, 0o644))
	ms.save() // 能读了：以前的人和这次见到的合在一起
	if ms = loadMembers(path); ms.known[id].Name != "老王" || ms.known[id2].Name != "小李" {
		t.Fatalf("读不出来时不能盖掉以前的：%+v", ms.known)
	}
}
