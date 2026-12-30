package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestImportFromOldLibrary(t *testing.T) {
	a := libTeam(t, "莫", "小林")
	mo, lin := a[0], a[1]
	mo.lib = newAssetLib() // 还没有「资产库」
	addTestProject(t, mo, testCode, "星河")
	settleAfter(t, mo)
	from := t.TempDir()
	os.MkdirAll(filepath.Join(from, "files"), 0o755)
	put := func(token string, b []byte) obj {
		os.WriteFile(filepath.Join(from, "files", token), b, 0o644)
		return obj{"token": token, "name": "原名.png", "size": len(b), "mime": "image/png"}
	}
	head, mood := put("aaa.png", red), put("bbb.png", blue)
	slots := func(h, m []any) obj {
		return obj{"headFront": h, "headTurn": []any{}, "bodyFront": []any{}, "bodyTurn": []any{}, "mood": m}
	}
	db := obj{
		"devices": []obj{{"deviceId": mo.me().ID, "memberId": "m1", "also": []string{}, "seenAt": 5}, {"deviceId": "浏览器", "memberId": "m1", "seenAt": 9}, {"deviceId": lin.me().ID, "memberId": "m2", "also": []string{"m9"}, "seenAt": 5}, {"deviceId": "手机", "memberId": "m3", "seenAt": 5}},
		"characters": []obj{
			{"id": "c2", "name": "顾沉", "gender": "男", "artStyle": "写实", "status": "active", "createdBy": "小林", "createdById": "m9", "createdAt": 2000, "projectIds": []string{"p1", "p2"}, "tags": []string{"古装"}, "age": nil},
			{"id": "c1", "name": "林晚", "gender": "女", "artStyle": "非写实", "status": "active", "createdBy": "阿哲", "createdById": "m3", "createdAt": 1000, "projectIds": []string{}, "tags": []string{}, "age": 24, "voice": "清亮"},
			{"id": "c3", "name": "隐藏的", "gender": "女", "artStyle": "写实", "status": "hidden", "createdById": "m1", "createdAt": 3000},
		},
		"looks": []obj{
			{"id": "l1", "characterId": "c1", "name": "造型 1", "status": "active", "uploader": "阿哲", "uploaderId": "m3", "tags": []string{}, "files": slots([]any{head}, []any{mood}), "createdAt": 1000},
			{"id": "l2", "characterId": "c1", "name": "红裙", "status": "active", "uploader": "小林", "uploaderId": "m2", "tags": []string{"礼服"}, "files": slots([]any{head}, []any{}), "createdAt": 1500},
			{"id": "l3", "characterId": "c2", "name": "", "status": "active", "uploader": "小林", "uploaderId": "m2", "files": slots([]any{}, []any{mood}), "createdAt": 2000},
		},
		"ratings":  []obj{{"lookId": "l1", "byId": "m1", "score": 5}, {"lookId": "l1", "byId": "m2", "score": 3}},
		"projects": []obj{{"id": "p1", "name": "星河", "code": testCode}, {"id": "p2", "name": "没有码的", "code": ""}},
	}
	data, _ := json.Marshal(db)
	os.WriteFile(filepath.Join(from, "db.json"), data, 0o600)
	os.WriteFile(filepath.Join(from, "logs.jsonl"), []byte(`{"at":1000,"by":"阿哲","action":"新建","target":"角色","targetName":"林晚","before":"","after":""}`+"\n"+`{"at":2000,"by":"莫","action":"修改","target":"成员","targetName":"mo","before":"","after":"归到\n管理员"}`+"\n"), 0o600)
	before := fmt.Sprint(listFiles(from))

	home := filepath.Join(t.TempDir(), "资产库")
	report, err := mo.importOld(from, home)
	text := strings.Join(report, "\n")
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	for _, want := range []string{"2 项资产、3 套造型、2 个文件", "2 条操作记录", "搬成了旧项目", "1 项以前隐藏", "「阿哲」没有用过审片", "1 个评分搬不过来"} {
		if !strings.Contains(text, want) {
			t.Errorf("没有说「%s」：\n%s", want, text)
		}
	}
	v := view(t, mo)
	byName := map[string]*assetView{}
	for i := range v.Assets {
		byName[v.Assets[i].Name] = &v.Assets[i]
	}
	x, y := byName["林晚"], byName["顾沉"]
	if x == nil || y == nil || x.Owner != mo.me().ID || y.Owner != lin.me().ID || x.Age != 24 || x.Voice != "清亮" || x.Style != "非写实" || x.Created != 1000 || !x.Safe || len(y.Projects) != 2 || !slices.Contains(y.Projects, mo.pj().linkRef()) {
		t.Fatalf("%+v\n%+v", x, y)
	}
	if v.Assets[0].Name != "顾沉" {
		t.Error("新旧的先后要和以前一样")
	}
	if b, err := os.ReadFile(filepath.Join(home, "资产保存", "林晚", "红裙", "头部正视图.png")); err != nil || !bytes.Equal(b, red) {
		t.Errorf("%v", err)
	}
	for _, l := range v.Looks {
		if l.Name == "造型 1" && (l.MyScore != 5 || l.Ratings != 1) {
			t.Errorf("自己的评分要搬过来：%+v", l)
		}
	}
	if c := mo.config().Projects[0]; !strings.Contains(c.ShareDir, "内部审片") {
		t.Errorf("审片项目也要挪好：%s", c.ShareDir)
	}
	log := mo.libraryLog()
	if last := log[len(log)-1]; last.Target != "林晚" || last.What != "新建资产" || log[len(log)-2].What != "修改成员：归到；管理员" {
		t.Errorf("%+v", log[len(log)-2:])
	}
	if fmt.Sprint(listFiles(from)) != before {
		t.Error("旧的不能动")
	}
	if _, err := mo.importOld(from, home); err == nil || !strings.Contains(err.Error(), "不能再搬一遍") {
		t.Errorf("%v", err)
	}
	if _, err := lin.importOld(from, home); err == nil {
		t.Error("只有管理员能搬")
	}
}

// 管理员点了更新：第一次打开时自动认出桌面的「资产库」，旧数据搬好、项目挪好，再打开不会重来。
func TestOldLibraryIsImportedOnFirstRun(t *testing.T) {
	desk := t.TempDir()
	from := filepath.Join(desk, "资产库")
	os.MkdirAll(filepath.Join(from, "files"), 0o755)
	os.WriteFile(filepath.Join(from, "files", "a.png"), red, 0o644)
	setVar(t, &freeSpace, func(string) (uint64, error) { return 100 << 30, nil })
	a := upgraded(t, filepath.Join(desk, "share"), "星河", "红裙子")
	setVar(t, &libraryAdmin, a.me().ID)
	a.oldLib = from
	data, _ := json.Marshal(obj{
		"devices":    []obj{{"deviceId": a.me().ID, "memberId": "m1", "seenAt": 1}},
		"characters": []obj{{"id": "c1", "name": "林晚", "gender": "女", "artStyle": "写实", "status": "active", "createdBy": "莫", "createdById": "m1", "createdAt": 1000}},
		"looks":      []obj{{"id": "l1", "characterId": "c1", "name": "日常", "status": "active", "uploaderId": "m1", "files": obj{"mood": []obj{{"token": "a.png", "name": "a.png", "size": len(red), "mime": "image/png"}}}}},
	})
	os.WriteFile(filepath.Join(from, "db.json"), data, 0o600)
	a.settleHome()
	if a.config().LibraryDir != from {
		t.Fatalf("要接着用桌面的「资产库」：%s", a.config().LibraryDir)
	}
	for _, c := range a.config().Projects {
		if c.ShareDir != filepath.Join(from, "内部审片", c.Name) {
			t.Errorf("%s 在 %s", c.Name, c.ShareDir)
		}
	}
	if v := view(t, a); len(v.Assets) != 1 || v.Assets[0].Name != "林晚" || !strings.Contains(a.notice.text(), "搬好了 1 项资产") {
		t.Errorf("%+v %s", v.Assets, a.notice.text())
	}
	b := openAgain(t, a)
	b.oldLib = from
	b.settleHome()
	if v := view(t, b); len(v.Assets) != 1 || b.notice.text() != "" {
		t.Errorf("再打开不该重来：%d 项，%s", len(v.Assets), b.notice.text())
	}
	if d, _ := os.ReadFile(filepath.Join(from, "db.json")); !bytes.Equal(d, data) {
		t.Error("旧的不能动")
	}
	// 别人的电脑上桌面正好有个「资产库」，不管它
	c := upgraded(t, filepath.Join(t.TempDir(), "share"), "星河")
	c.oldLib = from
	c.settleHome()
	if c.config().LibraryDir == from {
		t.Error("只有管理员的电脑才认旧的资产库")
	}
}

func listFiles(root string) (out []string) {
	filepath.WalkDir(root, func(p string, d os.DirEntry, _ error) error {
		if st, err := d.Info(); err == nil && !d.IsDir() {
			out = append(out, fmt.Sprint(p, st.Size(), st.ModTime()))
		}
		return nil
	})
	return out
}
