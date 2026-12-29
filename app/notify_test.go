package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"lanreview/internal/store"
)

func (pj *Project) inboxItems() []store.InboxItem {
	pj.inbox.mu.Lock()
	defer pj.inbox.mu.Unlock()
	return slices.Clone(pj.inbox.itemsLocked(pj.getStore(), pj.app.me().ID))
}

// 已读：点过的、打开过的视频、全部已读；重启以后还记得。
func TestInboxRead(t *testing.T) {
	app := newTestApp(t, "A")
	a := app.pj()
	other := mustIdentity(t)
	st := a.getStore()
	comment := func(fp string) string {
		now := time.Now().UnixMilli() + st.NextClock() // 每条都比上一条晚
		ann := store.AuthorTag(other.ID) + store.RandomHex(8)
		r := &store.Record{ID: ann, Project: a.id, Type: "create", Ann: ann, Clock: st.NextClock(), Time: now,
			Author: other.ID, AuthorName: "B", Video: &store.VideoRef{FP: fp, Owner: app.me().ID},
			Content: &store.Content{Text: "批注"}}
		if err := other.Sign(r); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Add(r); err != nil {
			t.Fatal(err)
		}
		return ann
	}
	read := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		a.apiInboxRead(w, httptest.NewRequest("POST", "/inbox/read", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("记已读失败：%d %s", w.Code, w.Body.String())
		}
	}
	unread := func() int { n, _ := a.inboxSummary(); return n }

	first := comment("f1")
	comment("f1")
	comment("f2")
	if n := unread(); n != 3 {
		t.Fatalf("应该有 3 条未读，实际 %d", n)
	}
	read(`{"ids":["` + first + `"]}`)
	if n := unread(); n != 2 {
		t.Fatalf("点过一条以后应该剩 2 条，实际 %d", n)
	}
	read(`{"fp":"f1"}`)
	if n := unread(); n != 1 {
		t.Fatalf("打开过 f1 以后应该剩 1 条，实际 %d", n)
	}
	read(`{"all":true}`)
	if n := unread(); n != 0 {
		t.Fatalf("全部已读以后应该是 0，实际 %d", n)
	}
	// 重启后已读状态还在，新来的批注照样是未读
	a.inbox = loadInbox(a.inbox.path)
	comment("f2")
	if n := unread(); n != 1 {
		t.Fatalf("重启后应该只有新来的 1 条未读，实际 %d", n)
	}
}

// inboxFixture 是一个等着收提醒的项目。comment 让同事写一条批注，at 是他那台电脑的时间。
func inboxFixture(t *testing.T) (pj *Project, comment func(at time.Time) string, readAll func(), unread func() int) {
	app := newTestApp(t, "A")
	pj = app.pj()
	other := mustIdentity(t)
	comment = func(at time.Time) string {
		t.Helper()
		st := pj.getStore()
		ann := store.AuthorTag(other.ID) + store.RandomHex(8)
		r := &store.Record{ID: ann, Project: pj.id, Type: "create", Ann: ann, Clock: st.NextClock(), Time: at.UnixMilli(),
			Author: other.ID, AuthorName: "B", Video: &store.VideoRef{FP: "f", Name: "x.mp4", Owner: app.me().ID}, Content: &store.Content{Text: "批注"}}
		if err := other.Sign(r); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Add(r); err != nil {
			t.Fatal(err)
		}
		return ann
	}
	readAll = func() {
		t.Helper()
		if w := localPost(t, app, "/inbox/read", `{"all":true}`); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	unread = func() int { n, _ := pj.inboxSummary(); return n }
	return
}

// “全部标为已读”只算当时列表里的：离线时写的后来才同步到、对方的时间偏慢、有人的时间偏快，之后来的都还算没看过。
func TestReadAllIgnoresClocks(t *testing.T) {
	for name, times := range map[string][2]time.Duration{ // 点之前那条、点之后到的那条，写的时间离现在多久
		"昨晚离线写的刚同步到":    {-time.Minute, -12 * time.Hour},
		"对方时间慢 5 分钟":    {-time.Minute, -5 * time.Minute},
		"先来一条时间快 3 小时的": {3 * time.Hour, time.Hour},
	} {
		pj, comment, readAll, unread := inboxFixture(t)
		comment(time.Now().Add(times[0]))
		readAll()
		if n := unread(); n != 0 {
			t.Fatalf("%s：点完应该是 0，实际 %d", name, n)
		}
		late := comment(time.Now().Add(times[1]))
		if n := unread(); n != 1 {
			t.Errorf("%s：应该有 1 条没看过，实际 %d", name, n)
		}
		pj.inbox = loadInbox(pj.inbox.path) // 重启
		if n := unread(); n != 1 {
			t.Errorf("%s：重启后应该还是 1 条，实际 %d", name, n)
		}
		for _, it := range pj.inboxItems() {
			if it.Read == (it.ID == late) {
				t.Errorf("%s：%s 看过=%v", name, it.ID, it.Read)
			}
		}
	}
}

// 0.7.6 的文件里记的是时间，读到时换成一条条记，只换一次。
func TestConvertReadBefore(t *testing.T) {
	pj, comment, _, unread := inboxFixture(t)
	base := time.Now()
	old, single, fresh := comment(base.Add(-3*time.Hour)), comment(base.Add(-time.Hour)), comment(base.Add(-time.Minute))
	path := pj.inbox.path
	body := fmt.Sprintf(`{"readBefore":%d,"read":{%q:true}}`, base.Add(-2*time.Hour).UnixMilli(), single)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	pj.inbox = loadInbox(path)
	st := pj.getStore()
	pj.mu.Lock()
	pj.store = nil // 共享文件夹还没打开：不能在没有批注的时候就换掉
	pj.mu.Unlock()
	unread()
	pj.mu.Lock()
	pj.store = st
	pj.mu.Unlock()
	if n := unread(); n != 1 {
		t.Fatalf("应该只剩最新的一条没看过，实际 %d", n)
	}
	comment(base.Add(-4 * time.Hour))
	if n := unread(); n != 2 {
		t.Fatalf("换过以后，晚到的旧批注算没看过：%d", n)
	}
	data := readFile(t, path)
	if strings.Contains(data, "readBefore") || !strings.Contains(data, old) || !strings.Contains(data, single) || strings.Contains(data, fresh) {
		t.Fatalf("文件里应该换成一条条记：%s", data)
	}
}

// 共享文件夹打不开、换了文件夹还没同步完时，提醒只是暂时不在，看过的不能忘；批注删了的攒多了才清掉。
func TestReadMarksSurviveAbsence(t *testing.T) {
	pj, comment, readAll, unread := inboxFixture(t)
	for range 3 {
		comment(time.Now())
	}
	readAll()
	full := pj.getStore()
	empty, err := store.Open(t.TempDir(), pj.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []*store.Store{nil, empty} {
		pj.mu.Lock()
		pj.store = st
		pj.mu.Unlock()
		if st != nil {
			comment(time.Now())
		}
		readAll()
	}
	pj.mu.Lock()
	pj.store = full
	pj.mu.Unlock()
	if n := unread(); n != 0 {
		t.Fatalf("回来以后应该还是看过的，实际 %d 条没看过", n)
	}

	in := pj.inbox
	in.mu.Lock()
	for range readSpare + 1 {
		in.st.Read[store.RandomHex(16)] = true
	}
	in.mu.Unlock()
	comment(time.Now())
	readAll()
	if n := len(in.st.Read); n != 4 || unread() != 0 {
		t.Errorf("早就不在了的应该清掉，在列表里的留着：还有 %d 条", n)
	}
}

func TestInboxPagesAndLateRead(t *testing.T) {
	pj, comment, readAll, unread := inboxFixture(t)
	now := time.Now()
	first := comment(now)
	for i := 1; i < inboxLimit; i++ {
		comment(now.Add(time.Duration(i) * time.Second))
	}
	readAll()
	late := comment(now.Add(-time.Hour))
	page := func(q string) []inboxRow {
		t.Helper()
		w := localDo(pj.app, "GET", "/api/p/"+pj.id+"/inbox"+q, "")
		var data struct{ Items []inboxRow }
		regressionCheck(t, json.Unmarshal(w.Body.Bytes(), &data))
		return data.Items
	}
	if got := page(""); len(got) != inboxLimit || got[0].ID != late || got[0].Read || got[0].Label != whatHappened(got[0].InboxItem) {
		t.Fatalf("离线晚到的提醒应在最前面，返回 %d 项", len(got))
	}
	for _, query := range []string{fmt.Sprintf("?offset=%d", inboxLimit), "?id=" + first} {
		if got := page(query); len(got) != 1 || got[0].ID != first || !got[0].Read {
			t.Fatalf("无法找到第二页的提醒 %s：%+v", query, got)
		}
	}
	comment(now.Add(-2 * time.Hour))
	body := fmt.Sprintf(`{"ids":[%q]}`, late)
	in := pj.inbox
	path := in.path
	in.path = path + "/blocked" // 已读文件本身不能作为父目录
	if w := localPost(t, pj.app, "/inbox/read", body); w.Code == 200 || unread() != 2 || page("")[0].Read {
		t.Fatal("保存失败后应保留未读状态")
	}
	in.path = path
	if w := localPost(t, pj.app, "/inbox/read", body); w.Code != 200 || unread() != 1 || page("")[0].Read {
		t.Fatal("重试应只标记已经呈现的 ID")
	}
}

func TestCachedInboxSummary(t *testing.T) {
	pj := newTestApp(t, "A").pj()
	in := pj.inbox
	in.mu.Lock()
	in.itemsLocked(pj.getStore(), pj.app.me().ID)
	in.cache = make([]store.InboxItem, 10000)
	in.cache[0].ID = "newest"
	in.unread = len(in.cache)
	in.mu.Unlock()
	n := testing.AllocsPerRun(100, func() {
		count, id := pj.inboxSummary()
		if count != 10000 || id != "newest" {
			t.Fatal("缓存的概况不正确")
		}
	})
	if n != 0 {
		t.Fatalf("读取提醒概况每次分配 %g 次，预期为 0", n)
	}
}
