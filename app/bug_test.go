package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type bugSaid struct {
	Sent bool
	Why  string
}

func tellBug(t *testing.T, a *App, text, page string) (out bugSaid) {
	t.Helper()
	body, _ := json.Marshal(obj{"text": text, "page": page})
	w := localDo(a, http.MethodPost, "/api/bug", string(body))
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return out
}

// 同事提的 bug 由管理员的电脑发到群里；他不在线、断网时先存着，好了以后按先后各发一次。
func TestBugReachesGroup(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	old, fail := postGroup, false
	var sent []string
	postGroup = func(hook, title string, lines []string) error {
		if fail {
			return errors.New("连不上 Lark，请检查网络后再试")
		}
		sent = append(sent, title+"\n"+strings.Join(lines, "\n"))
		return nil
	}
	t.Cleanup(func() { postGroup = old })
	again := func() { lin.bugs.tried = time.Time{}; lin.retryBugs(time.Now()) }

	if r := tellBug(t, lin, "  第一条\n<at id=all></at>  ", "assets"); r.Sent || !strings.Contains(r.Why, "不在线") {
		t.Errorf("%+v", r)
	}
	linkAll(t, all...)
	if again(); len(sent) != 0 || len(lin.waitingBugs()) != 1 {
		t.Error("还没设好群通知，要留着")
	}
	ok(t, mo, "notify", obj{"url": "https://open.larksuite.com/open-apis/bot/v2/hook/test"})
	lin = openAgain(t, lin) // 退出再打开还在
	linkAll(t, mo, lin)
	fail = true
	if again(); len(lin.waitingBugs()) != 1 {
		t.Error("断网时要留着")
	}
	fail = false
	if r := tellBug(t, lin, "第二条", "review"); !r.Sent || len(sent) != 2 || len(lin.waitingBugs()) != 0 {
		t.Fatalf("%+v %q", r, sent)
	}
	if !strings.HasPrefix(sent[0], "小林 提了个 bug\n第一条\n<at id=all></at>\n") || !strings.Contains(sent[0], "小林（") || !strings.Contains(sent[0], time.Now().Format("2006-01-02")) || !strings.Contains(sent[0], "资产库 · "+version) {
		t.Errorf("%s", sent[0])
	}
	if !strings.Contains(sent[1], "第二条") || !strings.Contains(sent[1], "审片 · ") {
		t.Errorf("%s", sent[1])
	}
	if again(); len(sent) != 2 {
		t.Error("发过的不再发")
	}
	if r := tellBug(t, mo, "管理员自己的", "assets"); !r.Sent || len(sent) != 3 || !strings.HasPrefix(sent[2], "莫 ") {
		t.Errorf("%+v %q", r, sent)
	}
	for _, text := range []string{"  \n ", strings.Repeat("字", maxBug+1)} {
		body, _ := json.Marshal(obj{"text": text})
		if w := localDo(lin, http.MethodPost, "/api/bug", string(body)); w.Code == http.StatusOK {
			t.Error("空的、太长的不收")
		}
	}
	// 同一条送两次只发一次，一个人一小时里不能发太多
	x := bugReport{ID: "同一条", At: time.Now().Add(time.Hour).UnixMilli(), Name: "冒充", Text: "x", Version: "1", OS: "windows"}
	n := len(sent)
	for range 2 {
		if err := mo.postBug(lin.me().ID, x); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != n+1 || !strings.HasPrefix(sent[n], "小林 ") || !strings.HasSuffix(sent[n], " · Windows") {
		t.Errorf("名字以核对过的设备为准：%q", sent[n:])
	}
	var err error
	for i := 0; i < maxBugs+2 && err == nil; i++ {
		x.ID = fmt.Sprint(i)
		err = mo.postBug(lin.me().ID, x)
	}
	if err == nil || len(sent) != n+maxBugs-2 {
		t.Errorf("%v %d", err, len(sent)-n)
	}
}

// 只认签了名、发给管理员的；截到的不能再用一次。别的电脑也不能让这台电脑替它提。
func TestBugIsSigned(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	mo.editConfig(func(c *Config) { c.Webhook = "https://open.larksuite.com/open-apis/bot/v2/hook/test" })
	old, n := postGroup, 0
	postGroup = func(string, string, []string) error { n++; return nil }
	t.Cleanup(func() { postGroup = old })
	send := func(a *App, c rateCall) int {
		body, _ := json.Marshal(c)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://192.168.1.2:28380/peer/bug", strings.NewReader(string(body))))
		return w.Code
	}
	body, _ := json.Marshal(bugReport{ID: "1", At: time.Now().UnixMilli(), Text: "x"})
	c := rateCall{From: lin.me().ID, At: time.Now().UnixMilli(), Nonce: strings.Repeat("a", 32), Body: body}
	c.Sig = lin.me().SignBytes(rateDomain, c.payload("bug"))
	bad := c
	bad.Body = []byte(`{"id":"2","text":"改过"}`)
	if send(mo, bad) == http.StatusOK || send(lin, c) == http.StatusOK || n != 0 {
		t.Error("改过的、不是管理员的都不收")
	}
	if send(mo, c) != http.StatusOK || n != 1 {
		t.Error("应该收下")
	}
	if send(mo, c) == http.StatusOK || n != 1 {
		t.Error("用过的不能再用")
	}
	r := httptest.NewRequest(http.MethodPost, "http://192.168.1.2:28380/api/bug", strings.NewReader(`{"text":"x"}`))
	r.RemoteAddr = "192.168.1.9:5000"
	w := httptest.NewRecorder()
	if mo.routes().ServeHTTP(w, r); w.Code == http.StatusOK || n != 1 {
		t.Error("别的电脑不能用本机的接口")
	}
}
