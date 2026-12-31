package library

import (
	"regexp"
	"testing"
)

func named(p *person, id, name string) Change {
	return Change{Kind: KindAsset, Key: id, Data: AssetData{Name: name, Owner: p.ID}}
}

// 编码四位、不重复；抢到同一个时先建的保留；彻底清理了的不再给别人用。
func TestCodes(t *testing.T) {
	p := team(t, "莫")[0]
	re := regexp.MustCompile(`^[0-9A-Z]{4}$`)
	seen := map[string]bool{}
	for range 300 {
		id := p.lib.State().NewAssetID(p.ID)
		p.do(t, named(p, id, "x"+id))
		c := p.lib.State().Assets[id].Code
		if !re.MatchString(c) || seen[c] {
			t.Fatalf("%q 不对或重复", c)
		}
		seen[c] = true
	}
	// 硬造一个撞上的：把后来那项的第一候选占住
	s := replay(nil, p.ID)
	id := NewAssetID(p.ID)
	s.codes[codeOf(id, 0)] = "a-别人的"
	if got := s.takeCode(id); got != codeOf(id, 1) || s.codes[codeOf(id, 0)] != "a-别人的" {
		t.Errorf("撞上了要换下一个：%s", got)
	}
	for c := range seen {
		gone := p.lib.State().codes[c]
		p.do(t, Change{Kind: KindPurge, Key: gone, Data: MarkData{On: true}})
		if p.lib.State().codes[c] != gone {
			t.Error("彻底清理了的编码也要占着")
		}
		break
	}
}

// 请人让名：只有写得合规矩、有权限的才算。
func TestAskRules(t *testing.T) {
	all := team(t, "莫", "小林", "阿哲", "小周")
	admin, lin, zhe, zhou := all[0], all[1], all[2], all[3]
	clara, mine := NewAssetID(lin.ID), NewAssetID(zhe.ID)
	lin.do(t, named(lin, clara, "Clara"))
	zhe.pull(t, lin)
	ask := Change{Kind: KindAsk, Key: mine, Data: AskData{Want: "clara", Target: clara}}
	zhe.do(t, named(zhe, mine, "Clara"), ask)
	if len(zhe.lib.State().Asks) != 0 {
		t.Error("自己不叫 Clara-1 的不算")
	}
	zhe.do(t, named(zhe, mine, "Clara-1"), ask)
	state := func(p *person) string {
		s := p.lib.State()
		if s.Asks[mine] == nil {
			return "没有"
		}
		return s.AskState(s.Asks[mine])
	}
	if state(zhe) != AskWait {
		t.Fatal(state(zhe))
	}
	zhou.pull(t, zhe)
	no := Change{Kind: KindAsk, Key: mine, Data: AskData{Want: "Clara", Target: clara, No: true}}
	zhou.do(t, no)
	if state(zhou) != AskWait {
		t.Error("不相干的人不能替他拒绝")
	}
	zhou.do(t, Change{Kind: KindAsk, Key: mine, Data: AskData{Want: "Clara", Target: mine}})
	if q := zhou.lib.State().Asks[mine]; q.By != zhe.ID || q.Target != clara {
		t.Error("别人不能替他请")
	}
	s := zhou.lib.State()
	if s.CanAsk("CLARA", "") || !s.CanAsk("Emma", "") || s.CanAsk("Emma-1", "") {
		t.Error("已经有「-1」的不能再请")
	}
	if h := s.NameHolder(" cLaRa ", ""); h == nil || h.ID != clara {
		t.Error("不分大小写")
	}

	// 改名、清理都算腾出来；腾出来的只留给等着的那项
	free := func(c Change) {
		t.Helper()
		lin.pull(t, zhe)
		lin.do(t, c)
		s := lin.lib.State()
		if state(lin) != AskFree || !s.NameKept("CLARA", "") || s.NameKept("clara", mine) {
			t.Error(state(lin), "应该腾出来了，并且只留给等着的那项")
		}
	}
	free(Change{Kind: KindClean, Key: clara, Data: MarkData{On: true}})
	lin.do(t, Change{Kind: KindClean, Key: clara, Data: MarkData{On: false}})
	if state(lin) != AskWait {
		t.Error("取消清理，又占着了")
	}
	free(named(lin, clara, "Nora"))
	zhe.pull(t, lin)
	zhe.do(t, named(zhe, mine, "Clara"))
	if state(zhe) != AskGiven || zhe.lib.State().NameKept("Clara", "") {
		t.Error(state(zhe))
	}
	zhe.do(t, named(zhe, mine, "Dora"))
	if state(zhe) != AskOver {
		t.Error("自己又改了名，不算数了")
	}
	// 管理员可以替他拒绝
	zhe.do(t, named(zhe, mine, "Nora-1"), Change{Kind: KindAsk, Key: mine, Data: AskData{Want: "Nora", Target: clara}})
	admin.pull(t, zhe)
	admin.do(t, Change{Kind: KindAsk, Key: mine, Data: AskData{Want: "Nora", Target: clara, No: true}})
	if state(admin) != AskRefused {
		t.Error(state(admin))
	}
}

// 断网时起了同一个名字：后建的那项要换。各台电脑看到的一样。
func TestClashes(t *testing.T) {
	all := team(t, "莫", "小林", "阿哲")
	lin, zhe := all[1], all[2]
	a, b := NewAssetID(lin.ID), NewAssetID(zhe.ID)
	lin.do(t, Change{Kind: KindAsset, Key: a, Data: AssetData{Name: "Emma", Owner: lin.ID}, At: 1000})
	zhe.do(t, Change{Kind: KindAsset, Key: b, Data: AssetData{Name: "emma", Owner: zhe.ID}, At: 2000})
	lin.pull(t, zhe)
	zhe.pull(t, lin)
	for _, p := range all[1:] {
		if c := p.lib.State().Clashes(); len(c) != 1 || c[0].ID != b {
			t.Errorf("%s：%v", p.name, c)
		}
	}
}

// 以前没有编码，旧版本改过资料以后编码也不变。
func TestCodeSurvivesEdits(t *testing.T) {
	p := team(t, "莫")[0]
	id := NewAssetID(p.ID)
	p.do(t, named(p, id, "Ada"))
	code := p.lib.State().Assets[id].Code
	p.do(t, Change{Kind: KindAsset, Key: id, Data: map[string]any{"name": "Bea", "owner": p.ID}})
	if x := p.lib.State().Assets[id]; x.Name != "Bea" || x.Code != code {
		t.Errorf("%+v", x)
	}
}
