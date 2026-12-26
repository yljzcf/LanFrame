package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"lanreview/internal/store"
)

func TestMain(m *testing.M) {
	codeRounds = 10 // 测试里不用防人试码，算快一点
	catalogAge = 0  // 改了文件列表马上看得到
	pushWait = 0    // 对方没来取过东西就当他连不过来，马上送过去
	rescanDelay = 0
	os.Exit(m.Run())
}

// fakeID 是一个格式合法、但没有对应电脑的设备 ID。
func fakeID() string {
	b, _ := hex.DecodeString(store.RandomHex(32))
	return base64.RawURLEncoding.EncodeToString(b)
}

const testCode = "测试项目 001"

// newTestApp 是一个设置好昵称、在一个项目里的实例，不启动发现和同步的后台循环，测试里手动调用。
func newTestApp(t *testing.T, name string) *App {
	t.Helper()
	a, err := newApp(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setNickname(name); err != nil {
		t.Fatal(err)
	}
	addTestProject(t, a, testCode, "测试项目")
	settleAfter(t, a)
	return a
}

// settleAfter：测试结束、删临时文件夹之前，让正在传的停下，等后台的收尾做完。
func settleAfter(t *testing.T, a *App) {
	t.Cleanup(func() {
		d := a.dl
		d.mu.Lock()
		for _, j := range d.jobs {
			for _, f := range j.Files {
				if f.active {
					f.cancel()
				}
			}
		}
		d.mu.Unlock()
		d.bg.Wait()
	})
}

// addTestProject 让 a 加入一个项目，共享文件夹是新的临时文件夹。
func addTestProject(t *testing.T, a *App, code, name string) *Project {
	t.Helper()
	pj, _, err := a.addProject(context.Background(), newProject{Code: code, Name: name, Dir: t.TempDir(), Join: true})
	if err != nil {
		t.Fatal(err)
	}
	a.dl.bg.Wait() // 加好以后在后台扫描
	return pj
}

// restart 像重启过一样，用同一份配置再开一个。共享文件夹由后台打开、扫描，测试里当场做完。
func restart(t *testing.T, a *App) *App {
	t.Helper()
	b, err := newApp(a.dataDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	settleAfter(t, b)
	for _, pj := range b.active() {
		pj.work(0)
	}
	return b
}

// reopen 从硬盘上重新打开共享文件夹，再把文件查一遍。
func reopen(t *testing.T, pj *Project) {
	t.Helper()
	if _, err := pj.openShare(pj.config().ShareDir, false, nil); err != nil {
		t.Fatal(err)
	}
	pj.rescan()
}

// pj 是第一个项目，大多数测试只用一个。
func (a *App) pj() *Project { return a.active()[0] }

// serve 让 b 能连上 a，返回 a 的地址。
func serve(t *testing.T, a, b *App) string {
	t.Helper()
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return introduce(a, b, srv.URL)
}

func introduce(a, b *App, url string) string {
	addr := strings.TrimPrefix(url, "http://")
	b.peers.seen(a.me().ID, a.config().Nickname, addr)
	return addr
}

// syncFrom 让 b 和 a 同步一轮。
func syncFrom(b, a *App) {
	for _, d := range b.peers.Snapshot() {
		if d.ID == a.me().ID {
			b.syncPeer(d)
		}
	}
}

// A 在网页上写的批注，B 通过 A 的 /peer/ 接口同步一轮后就有了。
func TestSyncBetweenApps(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, a, b)

	body := `{"video":{"fp":"0123456789abcdef0123456789abcdef","name":"x.mp4","owner":"` + a.me().ID + `","ownerName":"A","fps":25},
		"content":{"frame":10,"seconds":0.4,"text":"测试批注"}}`
	w := localPost(t, a, "/annotations", body)
	if w.Code != http.StatusOK {
		t.Fatalf("写批注失败：%d %s", w.Code, w.Body.String())
	}
	var created struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &created)

	syncFrom(b, a)
	if !b.pj().getStore().Has(created.ID) {
		t.Fatal("B 没有同步到 A 的批注")
	}
}

// annotate 让 a 在网页上写一条批注，返回批注 ID。shot 是截图的文件名，没有就给空的。
func annotate(t *testing.T, a *App, text, shot string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"video":   store.VideoRef{FP: "0123456789abcdef0123456789abcdef", Name: "x.mp4", Owner: stranger, OwnerName: "主人", FPS: 25},
		"content": store.Content{Frame: 10, Seconds: 0.4, Text: text, Shot: shot},
	})
	w := localPost(t, a, "/annotations", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("写批注失败：%d %s", w.Code, w.Body.String())
	}
	var created struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &created)
	return created.ID
}

var testPNG = []byte("\x89PNG\r\n\x1a\n测试图片")

// 只有 A 连得上 B、B 连不上 A 时，A 的批注、截图、删除也能到 B。
func TestSyncOneWay(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, b, a) // B 不知道 A
	sa, sb := a.pj().getStore(), b.pj().getStore()
	shot, err := sa.PutImage(testPNG, "png")
	if err != nil {
		t.Fatal(err)
	}
	mine, theirs := annotate(t, a, "A 写的", shot), annotate(t, b, "B 写的", "")

	syncFrom(a, b)
	if !sa.Has(theirs) || !sb.Has(mine) {
		t.Fatalf("同步一轮后两边都应该有对方的批注：A 有 B 的 %v，B 有 A 的 %v", sa.Has(theirs), sb.Has(mine))
	}
	if data, err := os.ReadFile(sb.ImagePath(shot)); err != nil || !bytes.Equal(data, testPNG) {
		t.Fatalf("B 应该收到 A 的截图：%v", err)
	}
	if n := len(b.peers.Snapshot()); n != 0 {
		t.Fatalf("B 应该一直没有发现别人，结果有 %d 个", n)
	}

	if w := localPost(t, a, "/annotations/"+mine+"/delete", "{}"); w.Code != http.StatusOK {
		t.Fatalf("删除批注失败：%d %s", w.Code, w.Body.String())
	}
	syncFrom(a, b)
	if !sb.IsDeleted(mine) || sb.Has(mine) {
		t.Fatal("A 删掉的批注，B 那里也应该删掉")
	}
}

// 回复别人的回复：挂在最上面那条批注下，记着回的是谁，对方收到"回复了你"；左侧的数字把回复也算上，删掉的不算。
func TestReplyToReply(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	serve(t, b, a)
	const fp = "0123456789abcdef0123456789abcdef"
	reply := func(x *App, to, text string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"replyTo": to, "content": store.Content{Text: text}})
		w := localPost(t, x, "/annotations", string(body))
		if w.Code != http.StatusOK {
			t.Fatalf("回复失败：%d %s", w.Code, w.Body.String())
		}
		var created struct{ ID string }
		json.Unmarshal(w.Body.Bytes(), &created)
		return created.ID
	}
	root := annotate(t, a, "原批注", "")
	syncFrom(a, b)
	first := reply(b, root, "B 的回复")
	syncFrom(a, b)
	second := reply(a, first, "回 B 的回复")
	syncFrom(a, b)

	r := b.pj().getStore().Get(second)
	if r == nil || r.ReplyTo != root || r.Quote == nil || r.Quote.Author != b.me().ID || r.Quote.Text != "B 的回复" {
		t.Fatalf("应该挂在原批注下，并记着回的是 B 的哪一条：%+v", r)
	}
	kinds := map[string]string{}
	for _, it := range b.pj().inboxItems() {
		kinds[it.ID] = it.Kind
	}
	if kinds[second] != "reply" {
		t.Fatalf("B 应该收到“回复了你”：%v", kinds)
	}
	for _, x := range []*App{a, b} {
		if n := x.pj().getStore().AnnCounts()[fp]; n != 3 {
			t.Fatalf("1 条批注加 2 条回复应该是 3，实际 %d", n)
		}
	}
	if w := localPost(t, a, "/annotations/"+second+"/delete", "{}"); w.Code != http.StatusOK {
		t.Fatalf("删除回复失败：%d %s", w.Code, w.Body.String())
	}
	syncFrom(a, b)
	if n := b.pj().getStore().AnnCounts()[fp]; n != 2 {
		t.Fatalf("删掉一条回复后应该是 2，实际 %d", n)
	}
}

// 送来的东西和自己去拉的一样要检查：没有通行证、签名不对、别的项目的、没人用的图片、内容对不上的图片都不收。
func TestPushRejectsBad(t *testing.T) {
	a, b := newTestApp(t, "A"), newTestApp(t, "B")
	addr := serve(t, b, a)
	syncFrom(a, b)
	st := b.pj().getStore()
	d := Device{ID: b.me().ID, Addr: addr}
	post := func(path string, data []byte) int {
		t.Helper()
		code, err := a.pj().peerPost(context.Background(), d, path, data)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}

	shot, _ := a.pj().getStore().PutImage(testPNG, "png")
	id := annotate(t, a, "原来的内容", shot)
	good := *a.pj().getStore().Get(id)
	forged := good
	content := *good.Content
	content.Text = "被改过的内容"
	forged.Content = &content
	other := good
	other.Project = strings.Repeat("0", 16)
	for name, r := range map[string]store.Record{"内容被改过": forged, "别的项目": other} {
		data, _ := json.Marshal(r)
		if code := post("/peer/record", data); code != http.StatusBadRequest || st.Has(id) {
			t.Fatalf("%s的记录不应该收下：%d", name, code)
		}
	}
	if code := post("/peer/image/"+shot, testPNG); code != http.StatusNotFound {
		t.Fatalf("没有批注用到的图片不应该收下：%d", code)
	}

	data, _ := json.Marshal(good)
	resp, err := http.Post("http://"+addr+"/peer/record", "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || st.Has(id) {
		t.Fatalf("没有通行证不应该能送：%d", resp.StatusCode)
	}
	if code := post("/peer/record", data); code != http.StatusOK || !st.Has(id) {
		t.Fatalf("正常的记录应该收下：%d", code)
	}
	if code := post("/peer/image/"+shot, []byte("别的内容")); code != http.StatusBadRequest {
		t.Fatalf("内容对不上的图片不应该收下：%d", code)
	}
	if _, err := os.Stat(st.ImagePath(shot)); err == nil {
		t.Fatal("内容对不上的图片不应该存下来")
	}
	if code := post("/peer/image/"+shot, testPNG); code != http.StatusOK {
		t.Fatalf("缺的图片应该收下：%d", code)
	}
}

// 对方不收的记录，下一轮不再送。
func TestRefusedRecordNotResent(t *testing.T) {
	a, bad := newTestApp(t, "A"), newTestApp(t, "不收")
	var posts atomic.Int32
	mux := http.NewServeMux()
	mux.Handle("/", bad.routes())
	mux.HandleFunc("POST /peer/record", func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		http.Error(w, "不收", http.StatusBadRequest)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	introduce(bad, a, srv.URL)
	annotate(t, a, "A 写的", "")
	for range 3 {
		syncFrom(a, bad)
	}
	if n := posts.Load(); n != 1 {
		t.Fatalf("对方不收的记录送了 %d 次，应该只送 1 次", n)
	}
}

// 对方的记录校验不通过时，下一轮同步不再重新下载。
func TestRejectedRecordNotRefetched(t *testing.T) {
	bad, b := newTestApp(t, "坏记录"), newTestApp(t, "B")
	recID := strings.Repeat("ab", 16)
	var fetches atomic.Int32
	mux := http.NewServeMux()
	mux.Handle("/", bad.routes())
	mux.HandleFunc("GET /peer/records", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, recordList{Boot: "b", Ver: 1, List: []store.RecordStub{{ID: recID, Ann: recID, Type: "create"}}})
	})
	mux.HandleFunc("GET /peer/record/{id}", func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		writeJSON(w, store.Record{ID: recID, Project: bad.pj().id, Ann: recID, Type: "create"}) // 没有内容也没有签名
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	introduce(bad, b, srv.URL)
	for range 3 {
		syncFrom(b, bad)
	}
	if n := fetches.Load(); n != 1 {
		t.Fatalf("被拒绝的记录下载了 %d 次，应该只下载 1 次", n)
	}
	if b.pj().getStore().Has(recID) {
		t.Fatal("不应该收下校验不通过的记录")
	}
}

// 成员目录只记在同一个项目里的同事，离线、重启以后也还在。
func TestPeopleDirectory(t *testing.T) {
	a, b, c := newTestApp(t, "A"), newTestApp(t, "B"), newTestApp(t, "C")
	if err := c.removeProject(c.pj().id); err != nil {
		t.Fatal(err)
	}
	addTestProject(t, c, "别的项目 002", "别的项目")
	serve(t, b, a)
	serve(t, c, a)
	syncFrom(a, b)
	syncFrom(a, c)
	pj := a.pj()
	names := func() map[string]bool {
		_, peers := pj.videoView()
		out := map[string]bool{}
		for _, p := range pj.people(peers) {
			out[p.Name] = true
		}
		return out
	}

	pj.members.save()
	var saved map[string]knownPeer
	data, _ := os.ReadFile(pj.members.path)
	json.Unmarshal(data, &saved)
	if saved[b.me().ID].Name != "B" || len(saved) != 1 {
		t.Fatalf("people.json 应该只记同一个项目的 B：%s", data)
	}
	if n := names(); n["C"] || !n["B"] {
		t.Fatalf("成员应该只有 B：%v", n)
	}
	if out := pj.outsiders(pj.peers()); len(out) != 1 || out[0].Name != "C" {
		t.Fatalf("C 开着程序、不在这个项目里，应该列在附近的电脑里：%+v", out)
	}

	a.peers.update(b.me().ID, func(p *Device) { p.LastSeen = 0 }) // B 下线了
	pj.members.save()
	pj.members = loadMembers(pj.members.path) // 重启
	if !names()["B"] {
		t.Fatal("离线、重启以后，见过的 B 仍然应该在成员列表里")
	}
}
