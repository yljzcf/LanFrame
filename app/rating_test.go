package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/rating"
	"lanreview/internal/store"
)

// rate 调评分的接口，返回状态码和内容。
func rate(a *App, op string, body any) (int, string) {
	b, _ := json.Marshal(body)
	w := localDo(a, http.MethodPost, "/api/rating/"+op, string(b))
	return w.Code, strings.TrimSpace(w.Body.String())
}

func next(t *testing.T, a *App, votes ...rateVote) rateReply {
	t.Helper()
	code, text := rate(a, "next", rateBody{Votes: votes})
	var out rateReply
	if code != http.StatusOK || json.Unmarshal([]byte(text), &out) != nil {
		t.Fatalf("%d %s", code, text)
	}
	return out
}

// fillLibrary 由 a 建 n 个女性写实角色，每个一张头部、一张氛围。
func fillLibrary(t *testing.T, a *App, n int) (ids []string) {
	t.Helper()
	for i := range n {
		head := stagePic(t, a, picture(color.RGBA{uint8(i), 1, 0, 255}), "a.png")
		mood := stagePic(t, a, picture(color.RGBA{uint8(i), 2, 0, 255}), "b.png")
		ids = append(ids, ok(t, a, "assets", obj{"name": fmt.Sprint("Name", i), "gender": "女", "style": "写实", "look": obj{"files": obj{"headFront": []any{head}, "mood": []any{mood}}}})["id"])
	}
	return ids
}

func TestRatingAcrossComputers(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲", "小周", "小吴")
	mo, lin, zhe := all[0], all[1], all[2]
	linkAll(t, all...)
	ids := fillLibrary(t, mo, 8)
	settleLibs(all...)

	if b := next(t, lin); len(b.Board.Duels) != 0 || b.Who != "小林" {
		t.Fatalf("人还不够，不出题：%+v", b)
	}
	for _, a := range all[2:] {
		next(t, a)
	}
	b := next(t, lin)
	if len(b.Board.Duels) != 2 || b.Board.Fresh != 16 || b.Board.MinView != 1000 || b.Board.Duels[0].A.Thumb == "" || b.Board.Duels[0].A.W != 40 {
		t.Fatalf("%+v", b)
	}
	first := b.Board.Duels[0]
	if strings.Contains(fmt.Sprintf("%+v", b), "Name") {
		t.Error("投票时不能露出名字")
	}
	b = next(t, lin, rateVote{first.ID, 1})
	if len(b.Results) != 1 || !b.Results[0].Valid || b.Board.Today != 1 || len(b.Board.Duels) != 2 {
		t.Fatalf("%+v", b)
	}
	b = next(t, lin, rateVote{first.ID, 2}, rateVote{"没有这道题", 1})
	if !b.Results[0].Valid || b.Results[0].Choice != 1 || b.Results[1].Valid || b.Results[1].Reason == "" || b.Board.Today != 1 {
		t.Errorf("%+v", b.Results)
	}
	if code, _ := rate(zhe, "fail", rateBody{ID: b.Board.Duels[0].ID, Pic: b.Board.Duels[0].A.ID}); code == http.StatusOK {
		t.Error("不能动别人的题")
	}
	if b := next(t, mo); len(b.Board.Duels) != 0 {
		t.Error("都是管理员自己建的，他评不了")
	}

	// 评到上榜
	for day := range 40 {
		later := time.Now().AddDate(0, 0, day)
		e, _, _ := mo.rateEngine()
		for _, a := range all[1:] {
			for range 20 {
				b, err := e.Next(a.me().ID, nil, later)
				if err != nil || len(b.Duels) == 0 {
					break
				}
				e.Vote(a.me().ID, b.Duels[0].ID, day%3, later)
			}
		}
	}
	mo.publishScores(time.Now())
	settleLibs(all...)
	for _, a := range all {
		v := view(t, a)
		for _, l := range v.Looks {
			f := l.Files["headFront"][0].Hash
			if !l.Rated || l.Head == nil || l.Mood == nil || l.Head.Of != 8 || l.Scores["headFront/"+f].Score != l.Head.Score {
				t.Fatalf("%s：%+v", a.config().Nickname, l)
			}
		}
	}
	var mine rating.Table
	if code, text := rate(lin, "mine", nil); code != http.StatusOK || json.Unmarshal([]byte(text), &mine) != nil || len(mine.Looks) != 8 {
		t.Errorf("%d %s", code, text)
	}

	// 管理员的电脑关了：分数还看得到，评不了；重启以后分数还在
	mo.peers.bye(lin.me().ID, "")
	lin.peers.update(mo.me().ID, func(p *Device) { p.LastSeen, p.okAt, p.cameAt = 0, time.Time{}, time.Time{} })
	if code, text := rate(lin, "next", nil); code != http.StatusServiceUnavailable || !strings.Contains(text, "没有开") {
		t.Errorf("%d %s", code, text)
	}
	b2 := restart(t, lin)
	if err := b2.openLibrary(lin.config().LibraryDir, false); err == nil {
		t.Log("配置里没有文件夹时跳过")
	}
	_, files := lin.lib.now()
	lin.loadScores(files)
	if view(t, lin).Looks[0].Head == nil {
		t.Error("重新打开以后分数还在")
	}

	// 票只在管理员的电脑上
	for _, a := range all {
		_, files := a.lib.now()
		if _, err := os.Stat(votesPath(files)); (err == nil) != (a == mo) {
			t.Errorf("%s：%v", a.config().Nickname, err)
		}
	}

	// 删除、改性别以后退出原来的池
	ok(t, mo, "purge/"+ids[0], obj{})
	x := mo.state().Assets[ids[1]]
	ok(t, mo, "assets/"+ids[1], obj{"name": x.Name, "gender": "非人", "style": "写实", "updated": x.Updated})
	v := view(t, mo)
	for _, l := range v.Looks {
		if out := l.Asset == ids[0] || l.Asset == ids[1]; out == l.Rated || out && l.Head != nil || !out && l.Head.Of != 6 {
			t.Errorf("%v %+v", out, l.Head)
		}
	}
}

// 冒充不了别人，也造不出分数。
func TestRatingForgery(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	srv := httptest.NewServer(mo.routes())
	t.Cleanup(srv.Close)
	var last []byte
	post := func(op string, data []byte) *http.Response {
		resp, err := http.Post(srv.URL+"/peer/rating/"+op, "application/json", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	at := time.Now()
	send := func(from string, signer *App, signed, op, body string) int {
		c := rateCall{From: from, At: at.UnixMilli(), Nonce: store.RandomHex(16), Body: json.RawMessage(body)}
		c.Sig = signer.me().SignBytes(rateDomain, c.payload(signed))
		last, _ = json.Marshal(c)
		return post(op, last).StatusCode
	}
	if code := send(lin.me().ID, lin, "mine", "mine", "{}"); code != http.StatusOK {
		t.Error(code)
	}
	if code := send(lin.me().ID, zhe, "mine", "mine", "{}"); code != http.StatusForbidden {
		t.Error("阿哲不能看小林的榜：", code)
	}
	if code := send(lin.me().ID, lin, "mine", "next", "{}"); code != http.StatusForbidden {
		t.Error("签名只对那一件事有效：", code)
	}
	// 局域网里截到一份签好的请求，再发一遍没有用；放久了的也不行
	send(lin.me().ID, lin, "phone", "phone", `{"id":"`+strings.Repeat("a", 64)+`"}`)
	if r := post("phone", last); r.StatusCode != http.StatusForbidden {
		t.Error("用过的请求不能再用：", r.StatusCode)
	}
	at = time.Now().Add(-time.Hour)
	if code := send(lin.me().ID, lin, "mine", "mine", "{}"); code != http.StatusConflict {
		t.Error("一小时以前签的：", code)
	}
	doc := &scoreDoc{At: time.Now().UnixMilli(), Data: json.RawMessage(`{"pics":{},"looks":{}}`)}
	doc.Sig = zhe.me().SignBytes(scoreDomain, doc.payload())
	if lin.takeScores(doc) == nil || lin.scoresAt() != 0 {
		t.Error("只认管理员签的分数")
	}
	doc.Sig = mo.me().SignBytes(scoreDomain, doc.payload())
	if err := lin.takeScores(doc); err != nil || lin.scoresAt() != doc.At {
		t.Error(err)
	}
	old := &scoreDoc{At: doc.At - 1, Data: doc.Data}
	old.Sig = mo.me().SignBytes(scoreDomain, old.payload())
	if lin.takeScores(old); lin.scoresAt() != doc.At {
		t.Error("旧的不能盖掉新的")
	}
	for _, path := range []string{"stats", "votes"} {
		if w := localDo(lin, http.MethodGet, "/api/rating/"+path, ""); w.Code != http.StatusForbidden {
			t.Error(path, w.Code)
		}
	}
	if code, _ := rate(lin, "params", rating.Defaults()); code != http.StatusForbidden {
		t.Error("只有管理员能改参数")
	}
}

// 两台电脑的时间差很多时照样能评：管理员告诉它现在几点，它对准了再来一次。
func TestRatingClockGap(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	linkAll(t, all...)
	settleLibs(all...)
	all[1].rater.ahead.Store(-3 * 3600_000) // 就像小林的电脑慢了三小时
	if code, text := rate(all[1], "mine", nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, text)
	}
	if gap := all[1].rater.ahead.Load(); gap < -5000 || gap > 5000 {
		t.Error("要记住对准以后的差：", gap)
	}
}

// 二维码里的码只有本人的电脑知道，管理员那边和路上都只有哈希。
func TestInviteCodeStaysHome(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo := all[0]
	linkAll(t, all...)
	settleLibs(all...)
	mo.sitePort.Store(8787)
	if len(mo.lanAddrs()) == 0 {
		t.Skip("这台电脑没有联网")
	}
	for _, a := range all { // 管理员自己绑也一样
		var in phoneInvite
		code, text := rate(a, "phone", nil)
		if json.Unmarshal([]byte(text), &in); code != http.StatusOK || in.Until == 0 {
			t.Fatalf("%d %s", code, text)
		}
		k := in.URL[strings.LastIndex(in.URL, "=")+1:]
		if _, ok := mo.rater.phones.codes[k]; ok || len(mo.rater.phones.codes[hashOf(k)].device) == 0 {
			t.Error("管理员那边只该有哈希")
		}
		w := phoneDo(mo, "bind", `{"code":"`+k+`"}`, "")
		if w.Code != http.StatusOK || mo.rater.phones.who(w.Result().Cookies()[0].Value) != a.me().ID {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	}
}

// 刚换了头部、分数还没更新时，不能还写着旧图的分。
func TestNoStaleScore(t *testing.T) {
	x := &library.Asset{ID: "a", AssetData: library.AssetData{Gender: "女", Style: "写实"}}
	k := &library.Look{ID: "l", LookData: library.LookData{Files: map[string][]library.File{"headFront": {{Hash: "新图"}}, "mood": {{Hash: "m"}}, "bodyTurn": {{Hash: "b"}}}}}
	pic := func(kind, hash string) string { return rating.PicID(rating.PoolOf(kind, "写实", "女"), hash) }
	table := &rating.Table{
		Pics:  map[string]rating.Cell{pic(rating.Head, "旧图"): {Score: 4}, pic(rating.Mood, "m"): {Score: 6}, pic(rating.Body, "b"): {Score: 5}},
		Looks: map[string]rating.LookCells{"l": {Head: &rating.Cell{Score: 4}, Mood: &rating.Cell{Score: 6}, Body: &rating.Cell{Score: 5}}},
	}
	var v lookView
	if v.fillScores(table, x, k); v.Head != nil || v.Mood == nil || v.Body == nil || v.Body.Score != 5 || len(v.Scores) != 2 {
		t.Errorf("%+v", v)
	}
}

// 同一张图不能放进两项资产；同一项资产里沿用头部可以。
func TestSamePictureOnce(t *testing.T) {
	a := libTeam(t, "莫")[0]
	head, mood := stagePic(t, a, red, "a.png"), stagePic(t, a, blue, "b.png")
	id := ok(t, a, "assets", named3("Clara", obj{"headFront": []any{head}}))["id"]
	deny(t, a, "已经在「Clara」里了", "assets", named3("Nora", obj{"headFront": []any{head}}))
	ok(t, a, "looks", obj{"asset": id, "name": "红裙", "files": obj{"headFront": []any{head}, "mood": []any{mood}}})
	nora := ok(t, a, "assets", named3("Nora", obj{"mood": []any{head}}))["id"] // 当氛围图用算另一张
	deny(t, a, "已经在「Clara」里了", "looks", obj{"asset": nora, "name": "x", "files": obj{"mood": []any{mood}}})
	sheet := stagePic(t, a, picture(color.RGBA{9, 90, 9, 255}), "s.png")
	ok(t, a, "looks", obj{"asset": id, "name": "白裙", "files": obj{"headFront": []any{head}, "bodyTurn": []any{sheet}}})
	deny(t, a, "已经在「Clara」里了", "looks", obj{"asset": nora, "name": "y", "files": obj{"mood": []any{head}, "bodyTurn": []any{sheet}}})
	ok(t, a, "purge/"+id, obj{})
	ok(t, a, "looks", obj{"asset": nora, "name": "x", "files": obj{"mood": []any{mood}}})
}

func named3(name string, files obj) obj {
	return obj{"name": name, "gender": "女", "style": "写实", "look": obj{"files": files}}
}

func phoneDo(a *App, op, body, cookie string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://192.168.7.1/rate/api/"+op, strings.NewReader(body))
	r.RemoteAddr = phone + ":50000"
	r.Header.Set("X-LanFrame", "1")
	r.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 20_0)")
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: phoneCookie, Value: cookie})
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	a.siteRoutes().ServeHTTP(w, r)
	return w
}

// 手机扫码绑定以后就是那个人：题目、进度和电脑上连着。
func TestPhoneRating(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲", "小周", "小吴")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	fillLibrary(t, mo, 8)
	settleLibs(all...)
	for _, a := range all[1:] {
		next(t, a)
	}
	if code, text := rate(lin, "phone", nil); code == http.StatusOK || !strings.Contains(text, "还没有打开手机网页") {
		t.Errorf("%d %s", code, text)
	}
	mo.sitePort.Store(8787)
	if len(mo.lanAddrs()) == 0 {
		t.Skip("这台电脑没有联网")
	}
	var in phoneInvite
	code, text := rate(lin, "phone", nil)
	if json.Unmarshal([]byte(text), &in); code != http.StatusOK || !strings.HasPrefix(in.QR, "data:image/png;base64,") || !strings.Contains(in.URL, ":8787/rate#k=") {
		t.Fatalf("%d %s", code, text)
	}
	k := in.URL[strings.LastIndex(in.URL, "=")+1:]
	if w := phoneDo(mo, "next", "{}", ""); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "扫二维码") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := phoneDo(mo, "bind", `{"code":"`+k+`"}`, "", "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusForbidden {
		t.Error("别的网站不能替他绑", w.Code)
	}
	w := phoneDo(mo, "bind", `{"code":"`+k+`"}`, "")
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Error("凭证网页脚本读不到，别的网站也用不了")
	}
	if w := phoneDo(mo, "bind", `{"code":"`+k+`"}`, ""); w.Code == http.StatusOK {
		t.Error("码只能用一次")
	}
	var got rateReply
	w = phoneDo(mo, "next", "{}", c.Value)
	json.Unmarshal(w.Body.Bytes(), &got)
	on := next(t, lin)
	if got.Who != "小林" || len(got.Board.Duels) != 2 || got.Board.Duels[0].ID != on.Board.Duels[0].ID {
		t.Fatalf("和电脑上是同一对：%+v %+v", got, on)
	}
	body, _ := json.Marshal(rateBody{Votes: []rateVote{{got.Board.Duels[0].ID, 1}}})
	phoneDo(mo, "next", string(body), c.Value)
	if on = next(t, lin); on.Board.Today != 1 {
		t.Error("手机上评的，电脑上也算", on.Board.Today)
	}
	for _, op := range []string{"phone", "phones", "unbind", "params"} {
		if w := phoneDo(mo, op, "{}", c.Value); w.Code != http.StatusNotFound {
			t.Errorf("手机上不能 %s：%d", op, w.Code)
		}
	}
	var list []phoneView
	_, text = rate(lin, "phones", nil)
	if json.Unmarshal([]byte(text), &list); len(list) != 1 || list[0].Name != "iPhone" {
		t.Fatal(text)
	}
	if _, text := rate(all[2], "phones", nil); text != "[]" {
		t.Error("只看得到自己的手机：", text)
	}
	rate(all[2], "unbind", rateBody{ID: list[0].ID})
	if w := phoneDo(mo, "next", "{}", c.Value); w.Code != http.StatusOK {
		t.Error("别人解除不了")
	}
	if again := newPhoneBook(mo.dataDir); again.who(c.Value) != lin.me().ID {
		t.Error("重启以后还认得")
	}
	if b, _ := os.ReadFile(mo.rater.phones.path); strings.Contains(string(b), c.Value) {
		t.Error("硬盘上不能存凭证原文")
	}
	rate(lin, "unbind", rateBody{ID: list[0].ID})
	if w := phoneDo(mo, "next", "{}", c.Value); w.Code != http.StatusUnauthorized {
		t.Error("解除以后就不能用了", w.Code)
	}
	if w := visit(mo, http.MethodGet, "/rate", phone); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<html") {
		t.Error(w.Code)
	}
}

// 过期的码不能用；绑太多时去掉最早的。
func TestPhoneBook(t *testing.T) {
	b := newPhoneBook(t.TempDir())
	invite := func() string {
		in := newInvite()
		if _, err := b.invite("甲", hashOf(in.code), "http://1.1.1.1"); err != nil {
			t.Fatal(err)
		}
		return in.code
	}
	bind := func() string {
		token, err := b.bind(invite(), "手机")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	first := bind()
	for range maxPhones {
		bind()
	}
	if b.who(first) != "" || len(b.of("甲")) != maxPhones {
		t.Error("最早的要去掉", len(b.of("甲")))
	}
	code := invite()
	b.codes[hashOf(code)] = phoneCode{"甲", time.Now().Add(-time.Second)}
	if _, err := b.bind(code, "手机"); err == nil {
		t.Error("过期了")
	}
	old := invite()
	invite()
	if _, err := b.bind(old, "手机"); err == nil {
		t.Error("重新打开二维码以后，原来的作废")
	}
}

// 导出：名字不能变成公式。
func TestExportVotes(t *testing.T) {
	all := libTeam(t, "=1+1", "小林", "阿哲", "小周", "小吴")
	mo := all[0]
	linkAll(t, all...)
	fillLibrary(t, all[1], 8)
	settleLibs(all...)
	for _, a := range all {
		next(t, a)
	}
	d := next(t, mo).Board.Duels[0]
	next(t, mo, rateVote{d.ID, 2})
	w := localDo(mo, http.MethodGet, "/api/rating/votes?all=1", "")
	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], "'=1+1") || !strings.Contains(lines[1], "下图") || !strings.Contains(lines[1], "写实/女") {
		t.Errorf("%q", lines)
	}
	var s rating.Stats
	if json.Unmarshal(localDo(mo, http.MethodGet, "/api/rating/stats", "").Body.Bytes(), &s); s.Valid != 1 || len(s.People) != 5 || len(s.Pools) != 2 {
		t.Errorf("%+v", s)
	}
	p := s.Params
	p.PairGap = 45
	if code, text := rate(mo, "params", p); code != http.StatusOK {
		t.Error(text)
	}
	p.FormN = 1
	if code, text := rate(mo, "params", p); code == http.StatusOK || !strings.Contains(text, "不能比暂定的低") {
		t.Error(code, text)
	}
	if code, text := rate(mo, "merge", obj{"id": all[2].me().ID, "to": all[1].me().ID}); code != http.StatusOK {
		t.Error(text)
	}
	if b := next(t, all[2]); len(b.Board.Duels) != 0 {
		t.Error("合成一个人以后，另一台电脑建的也不评")
	}
}
