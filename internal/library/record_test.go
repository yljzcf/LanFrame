package library

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"lanreview/internal/store"
)

type person struct {
	*store.Identity
	name string
	lib  *Library
}

// team 是几台电脑，第一台是管理员。
func team(t *testing.T, names ...string) []*person {
	t.Helper()
	var out []*person
	for _, n := range names {
		id, _, err := store.LoadIdentity(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := &person{Identity: id, name: n}
		out = append(out, p)
	}
	for _, p := range out {
		l, err := Open(t.TempDir(), out[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		p.lib = l
	}
	return out
}

func (p *person) do(t *testing.T, changes ...Change) {
	t.Helper()
	if err := p.lib.Commit(p.Identity, p.name, func(*State) ([]Change, error) { return changes, nil }); err != nil {
		t.Fatal(err)
	}
}

// pull 像同步那样从 from 取，经过一次编码。
func (p *person) pull(t *testing.T, from *person) {
	t.Helper()
	_, _, recs := from.lib.Since("", 0, 1<<20)
	if _, err := p.lib.Merge(sent(t, recs...)); err != nil {
		t.Fatal(err)
	}
}

// sent 是经过网络传来的样子：每条都重新解码，互不共用。
func sent(t *testing.T, recs ...*Record) (got []*Record) {
	t.Helper()
	b, _ := json.Marshal(recs)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func meet(t *testing.T, all ...*person) {
	t.Helper()
	for range 2 {
		for _, a := range all {
			for _, b := range all {
				if a != b {
					a.pull(t, b)
				}
			}
		}
	}
}

func img(c string) File {
	return File{Hash: strings.Repeat(c, 64), Name: c + ".png", Size: 1, Mime: "image/png", Thumb: strings.Repeat(c, 63) + "0"}
}

func (p *person) create(t *testing.T, name string, files map[string][]File) (asset, look string) {
	t.Helper()
	asset, look = NewAssetID(p.ID), NewLookID(p.ID)
	p.do(t, Change{Kind: KindAsset, Key: asset, Data: AssetData{Name: name, Owner: p.ID, OwnerName: p.name}},
		Change{Kind: KindLook, Key: look, Data: LookData{Asset: asset, Name: "造型 1", Files: files, Owner: p.ID, OwnerName: p.name}},
		Change{Kind: KindHold, Key: HoldKey(asset, p.ID), Data: HoldData{On: true}})
	return asset, look
}

func same(t *testing.T, all ...*person) {
	t.Helper()
	for _, p := range all[1:] {
		if a, b := all[0].lib.State(), p.lib.State(); !reflect.DeepEqual(a, b) {
			t.Fatalf("%s 和 %s 的结果不一样", all[0].name, p.name)
		}
	}
}

func TestEveryoneEndsUpTheSame(t *testing.T) {
	ps := team(t, "莫", "小林", "阿哲")
	mo, lin, zhe := ps[0], ps[1], ps[2]
	a, _ := lin.create(t, "林晚", map[string][]File{"headFront": {img("a")}})
	meet(t, ps...)
	// 离线各改各的：创建人和管理员同时改名，阿哲加造型、打分、选用
	edit := func(p *person, name string) {
		d := p.lib.State().Assets[a].AssetData
		d.Name = name
		p.do(t, Change{Kind: KindAsset, Key: a, Data: d})
	}
	edit(lin, "林晚一")
	edit(mo, "林晚二")
	edit(mo, "林晚三")
	l2 := NewLookID(zhe.ID)
	zhe.do(t, Change{Kind: KindLook, Key: l2, Data: LookData{Asset: a, Name: "红裙", Files: map[string][]File{"mood": {img("b"), img("c")}}, Owner: zhe.ID, OwnerName: "阿哲"}},
		Change{Kind: KindRate, Key: l2 + "/x", Data: map[string]int{"score": 4}},
		Change{Kind: KindPick, Key: PickKey(strings.Repeat("0", 24), a, zhe.ID), Data: PickData{Project: "雾港", On: true}})
	meet(t, ps...)
	same(t, ps...)
	s := mo.lib.State()
	if s.Assets[a].Name != "林晚三" || len(s.LooksOf(a)) != 2 || len(s.FilesOf(a)) != 3 {
		t.Errorf("结果不对：%+v", s.Assets[a])
	}
	// 收到的先后不影响结果
	_, _, recs := mo.lib.Since("", 0, 1<<20)
	for range 20 {
		rand.Shuffle(len(recs), func(i, j int) { recs[i], recs[j] = recs[j], recs[i] })
		if got := replay(recs, mo.ID); !reflect.DeepEqual(got, s) {
			t.Fatal("换个先后，结果就不一样了")
		}
	}
	// 重新打开还在，旧的序号不能接着用
	again, err := Open(filepath.Dir(lin.lib.path), mo.ID)
	if err != nil || !reflect.DeepEqual(again.State(), s) {
		t.Fatalf("重新打开后不一样：%v", err)
	}
	boot, n, _ := lin.lib.Since("", 0, 1<<20)
	if _, _, more := again.Since(boot, n, 10); len(more) == 0 {
		t.Error("boot 变了要从头给")
	}
	if _, _, more := lin.lib.Since(boot, n, 10); len(more) != 0 {
		t.Error("没有新东西时不该再给")
	}
}

func TestOnlyOwnerAndAdminCanEdit(t *testing.T) {
	ps := team(t, "莫", "小林", "阿哲")
	mo, lin, zhe := ps[0], ps[1], ps[2]
	a, l := lin.create(t, "林晚", map[string][]File{"mood": {img("a")}})
	meet(t, ps...)
	grab := zhe.lib.State().Assets[a].AssetData
	grab.Name, grab.Owner, grab.OwnerName = "抢来的", zhe.ID, "阿哲"
	ld := zhe.lib.State().Looks[l].LookData
	ld.Name = "改掉"
	zhe.do(t, Change{Kind: KindAsset, Key: a, Data: grab}, Change{Kind: KindLook, Key: l, Data: ld}, Change{Kind: KindPurge, Key: l, Data: PurgeData{On: true}}, Change{Kind: KindPurge, Key: a, Data: PurgeData{On: true}},
		Change{Kind: KindHold, Key: HoldKey(a, lin.ID), Data: HoldData{}},
		Change{Kind: KindAsset, Key: NewAssetID(lin.ID), Data: AssetData{Name: "冒名", Owner: lin.ID}})
	give := lin.lib.State().Assets[a].AssetData
	give.Owner, give.OwnerName = zhe.ID, "阿哲" // 只有管理员能换创建人
	lin.do(t, Change{Kind: KindAsset, Key: a, Data: give})
	meet(t, ps...)
	same(t, ps...)
	s := mo.lib.State()
	x := s.Assets[a]
	if len(s.Assets) != 1 || x.Name != "林晚" || x.Owner != lin.ID || x.Purged || s.Looks[l].Purged || len(x.Holders) != 1 || s.Looks[l].Name != "造型 1" {
		t.Errorf("没有权限的改动生效了：%+v %+v", x, s.Looks[l])
	}
	give.Owner = zhe.ID
	mo.do(t, Change{Kind: KindAsset, Key: a, Data: give})
	meet(t, ps...)
	d := lin.lib.State().Assets[a].AssetData
	d.Name = "前创建人改的"
	lin.do(t, Change{Kind: KindAsset, Key: a, Data: d})
	d = zhe.lib.State().Assets[a].AssetData
	d.Name = "新创建人改的"
	zhe.do(t, Change{Kind: KindAsset, Key: a, Data: d})
	meet(t, ps...)
	same(t, ps...)
	if x := mo.lib.State().Assets[a]; x.Name != "新创建人改的" || x.Owner != zhe.ID {
		t.Errorf("换了创建人以后：%+v", x.AssetData)
	}
}

// 清理只管自己那份，谁都清理了资产也还在；创建人和管理员删除以后才从所有人那里消失。
func TestOnlyDeletingRemovesAsset(t *testing.T) {
	ps := team(t, "莫", "小林", "阿哲")
	mo, lin, zhe := ps[0], ps[1], ps[2]
	a, one := lin.create(t, "林晚", map[string][]File{"mood": {img("a")}})
	two := NewLookID(lin.ID)
	lin.do(t, Change{Kind: KindLook, Key: two, Data: LookData{Asset: a, Name: "红裙", Files: map[string][]File{"mood": {img("b")}}, Owner: lin.ID}})
	meet(t, ps...)
	hold := func(p *person, d HoldData) {
		p.do(t, Change{Kind: KindHold, Key: HoldKey(a, p.ID), Data: d})
	}
	hold(mo, HoldData{On: true})
	if mo.lib.State().Safe(a) {
		t.Error("没有写明存的是哪一版，不能算收全了")
	}
	hold(mo, HoldData{On: true, Have: mo.lib.State().Digest(a), Skip: []string{one}})
	if s := mo.lib.State(); !s.Safe(a) || len(s.Assets[a].Holders[mo.ID].Skip) != 0 {
		t.Error("管理员的电脑总要存全，不能只存一部分")
	}
	// 只存一部分：写明没存哪几套，和存全的分得开
	s := zhe.lib.State()
	part := Skip{one: true}
	hold(zhe, HoldData{On: true, Have: s.DigestFor(a, part), Skip: []string{one, "乱写的"}})
	s = zhe.lib.State()
	h := s.Assets[a].Holders[zhe.ID]
	if !maps.Equal(s.PartOf(a, h), part) || h.Have != s.DigestFor(a, part) || h.Have == s.Digest(a) || len(s.FilesFor(a, part)) != 1 || s.Assets[a].Saves != 1 {
		t.Errorf("只存了一部分：%+v", h)
	}
	for _, p := range []*person{lin, zhe, mo} {
		hold(p, HoldData{})
	}
	meet(t, ps...)
	same(t, ps...)
	if x := zhe.lib.State().Assets[a]; x.Purged || len(x.Holders) != 0 || x.Left[mo.ID] || !x.Left[lin.ID] {
		t.Fatalf("都清理了自己那份，资产也要在，管理员的电脑还要再存：%+v", x)
	}
	zhe.do(t, Change{Kind: KindPurge, Key: two, Data: PurgeData{On: true}}, Change{Kind: KindClean, Key: a, Data: PurgeData{On: true}})
	lin.do(t, Change{Kind: KindPurge, Key: two, Data: PurgeData{On: true}})
	meet(t, ps...)
	if s := mo.lib.State(); len(s.LooksOf(a)) != 1 || !s.Looks[two].Purged || s.Looks[two].Removed.By != lin.ID || len(s.AllLooks(a)) != 2 || len(s.Drops) != 1 || s.Drops[0].Name != "林晚 / 红裙" {
		t.Errorf("创建人能删造型，别人不能，旧的清理标记不起作用：%+v", s.Drops)
	}
	lin.do(t, Change{Kind: KindPurge, Key: a, Data: PurgeData{On: true}})
	hold(zhe, HoldData{On: true})
	meet(t, ps...)
	same(t, ps...)
	for _, p := range ps {
		if s := p.lib.State(); !s.Assets[a].Purged || s.Assets[a].Removed.ByName != "小林" || len(s.Shown()) != 0 || len(s.Thumbs()) != 0 {
			t.Errorf("创建人删除以后，%s 那里还看得到", p.name)
		}
	}
	b, _ := zhe.create(t, "顾沉", map[string][]File{"mood": {img("c")}})
	meet(t, ps...)
	mo.do(t, Change{Kind: KindPurge, Key: b, Data: PurgeData{On: true}})
	meet(t, ps...)
	if !zhe.lib.State().Assets[b].Purged {
		t.Error("管理员能删别人的")
	}
}

func TestLastLookNeedsWholeAsset(t *testing.T) {
	ps := team(t, "莫", "小林")
	mo, lin := ps[0], ps[1]
	a, one := lin.create(t, "林晚", map[string][]File{"mood": {img("a")}})
	two := NewLookID(lin.ID)
	lin.do(t, Change{Kind: KindLook, Key: two, Data: LookData{Asset: a, Name: "红裙", Files: map[string][]File{"mood": {img("b")}}, Owner: lin.ID}})
	meet(t, ps...)
	mo.do(t, Change{Kind: KindPurge, Key: one, Data: PurgeData{On: true}})
	mo.do(t, Change{Kind: KindPurge, Key: two, Data: PurgeData{On: true}})
	meet(t, ps...)
	if got := lin.lib.State().LooksOf(a); len(got) != 1 || got[0].ID != two {
		t.Errorf("最后一套造型不能单独删除：%v", got)
	}
}

func TestMergeRefusesBadRecords(t *testing.T) {
	ps := team(t, "莫", "小林")
	mo, lin := ps[0], ps[1]
	a, _ := lin.create(t, "林晚", map[string][]File{"mood": {img("a")}})
	_, _, recs := lin.lib.Since("", 0, 10)
	forged := *recs[0]
	forged.Data = json.RawMessage(strings.Replace(string(forged.Data), "林晚", "假的", 1))
	fast := &Record{Kind: KindHold, Key: HoldKey(a, lin.ID), Clock: 1 << 60, Time: 1, Author: lin.ID, Data: json.RawMessage(`{"on":true}`)}
	b, _ := fast.payload()
	fast.Sig = lin.SignBytes(domain, b)
	n, err := mo.lib.Merge(sent(t, &forged, fast, nil, recs[0], recs[0], recs[1]))
	if n != 2 || err == nil {
		t.Errorf("收了 %d 条，%v", n, err)
	}
	// 内容不对的收下但不生效：图位、哈希、没有主图
	for _, files := range []map[string][]File{{"别的": {img("a")}}, {"headFront": {img("a"), img("b")}}, {"mood": {{Hash: "../x", Size: 1, Mime: "image/png", Thumb: img("a").Thumb}}}, {"bodyFront": {img("a")}}} {
		lin.do(t, Change{Kind: KindLook, Key: NewLookID(lin.ID), Data: LookData{Asset: a, Name: "坏的", Files: files, Owner: lin.ID}})
	}
	if got := lin.lib.State().LooksOf(a); len(got) != 1 {
		t.Errorf("内容不对的造型生效了：%d 套", len(got))
	}
}

func TestDamagedLinesAreSkipped(t *testing.T) {
	ps := team(t, "莫", "小林")
	mo, lin := ps[0], ps[1]
	a, _ := lin.create(t, "林晚", map[string][]File{"mood": {img("a")}})
	data, _ := os.ReadFile(lin.lib.path)
	lines := strings.SplitAfter(string(data), "\n")
	os.WriteFile(lin.lib.path, []byte(lines[0]+"乱七八糟\n"+lines[1]+lines[2][:40]), 0o644) // 最后一条写到一半断电
	l, err := Open(filepath.Dir(lin.lib.path), mo.ID)
	if err != nil || len(l.recs) != 2 {
		t.Fatalf("%v，读出 %d 条", err, len(l.recs))
	}
	lin.lib = l
	b, _ := lin.create(t, "顾沉", map[string][]File{"mood": {img("b")}})
	again, err := Open(filepath.Dir(l.path), mo.ID)
	if err != nil || !slices.ContainsFunc(again.State().Shown(), func(x *Asset) bool { return x.ID == b }) || again.State().Assets[a] == nil {
		t.Errorf("坏掉的行后面接着写的读不出来：%v", err)
	}
}

// 图很多、文件名很长的造型也存得下；东西多时分几次给，不漏。
func TestBigRecordsArePaged(t *testing.T) {
	ps := team(t, "莫", "小林")
	mo, lin := ps[0], ps[1]
	var many []File
	for i := range 200 {
		f := img("a")
		f.Hash = fmt.Sprintf("%064x", i+1)
		f.Name = strings.Repeat("很长的名字", 40)[:len("很长的名字")*40/3*3]
		many = append(many, f)
	}
	var all []Change
	for i := range 60 {
		id := NewAssetID(lin.ID)
		all = append(all, Change{Kind: KindAsset, Key: id, Data: AssetData{Name: fmt.Sprint("资产", i), Owner: lin.ID}},
			Change{Kind: KindLook, Key: NewLookID(lin.ID), Data: LookData{Asset: id, Name: "造型 1", Files: map[string][]File{"mood": many}, Owner: lin.ID}})
	}
	lin.do(t, all...)
	boot, n, pages := "", 0, 0
	for {
		b, next, recs := lin.lib.Since(boot, n, 2000)
		if len(recs) == 0 {
			break
		}
		data, _ := json.Marshal(recs)
		if len(data) > maxPage+2*maxRecord*4/3 {
			t.Fatalf("一次给了 %d MB", len(data)>>20)
		}
		if _, err := mo.lib.Merge(sent(t, recs...)); err != nil {
			t.Fatal(err)
		}
		boot, n, pages = b, next, pages+1
	}
	same(t, ps...)
	if pages < 2 || len(mo.lib.State().Shown()) != 60 {
		t.Errorf("分了 %d 次，收到 %d 项", pages, len(mo.lib.State().Shown()))
	}
}
