package main

import (
	"context"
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
	os.Exit(m.Run())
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
	return a
}

// addTestProject 让 a 加入一个项目，共享文件夹是新的临时文件夹。
func addTestProject(t *testing.T, a *App, code, name string) *Project {
	t.Helper()
	pj, _, err := a.addProject(context.Background(), newProject{Code: code, Name: name, Dir: t.TempDir(), Join: true})
	if err != nil {
		t.Fatal(err)
	}
	return pj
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

// 对方的记录校验不通过时，下一轮同步不再重新下载。
func TestRejectedRecordNotRefetched(t *testing.T) {
	bad, b := newTestApp(t, "坏记录"), newTestApp(t, "B")
	recID := strings.Repeat("ab", 16)
	var fetches atomic.Int32
	mux := http.NewServeMux()
	mux.Handle("/", bad.routes())
	mux.HandleFunc("GET /peer/records", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []store.RecordStub{{ID: recID, Ann: recID, Type: "create"}})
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

// 成员目录只记在同一个项目里的同事；离线的人能移除，再上线时自动回来。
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

	if err := pj.removePerson(b.me().ID); err == nil {
		t.Fatal("B 在线，不应该能移除")
	}
	a.peers.update(b.me().ID, func(p *Device) { p.LastSeen = 0 }) // B 下线了
	if err := pj.removePerson(b.me().ID); err != nil {
		t.Fatal(err)
	}
	if names()["B"] {
		t.Fatal("移除后 B 不应该在成员列表里")
	}
	// 重启后仍然是移除的
	pj.members = loadMembers(pj.members.path)
	if names()["B"] {
		t.Fatal("重启后 B 仍然应该是移除的")
	}
	// B 再上线：自动回到列表里
	syncFrom(a, b)
	if !names()["B"] {
		t.Fatal("B 再上线后应该回到成员列表里")
	}
}
