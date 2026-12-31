package main

import (
	"testing"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/platform"
)

func (v *libraryView) note(kind string) *noteView {
	for i := range v.Notes {
		if v.Notes[i].Kind == kind {
			return &v.Notes[i]
		}
	}
	return nil
}

func named2(name string, pic library.File, ask bool) obj {
	return obj{"name": name, "gender": "女", "style": "写实", "ask": ask, "look": obj{"files": obj{"mood": []any{pic}}}}
}

// 整个过程：重名 → 请对方让 → 对方改名 → 自动去掉后缀 → 通知。
func TestGiveName(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	linkAll(t, all...)
	clara := ok(t, lin, "assets", named2("Clara", stagePic(t, lin, red, "a.png"), false))["id"]
	deny(t, lin, "「clara」已被使用", "assets", named2("clara", stagePic(t, lin, blue, "b.png"), true)) // 自己的，直接去改
	settleLibs(all...)

	pic := stagePic(t, zhe, blue, "b.png")
	deny(t, zhe, "「Clara」已被使用", "assets", named2("Clara", pic, false))
	mine := ok(t, zhe, "assets", named2("Clara", pic, true))["id"]
	if x := view(t, zhe).asset(mine); x.Name != "Clara-1" || len(x.Code) != 4 {
		t.Fatalf("先叫 Clara-1：%+v", x)
	}
	settleLibs(all...)
	deny(t, mo, "「Clara」已被使用", "assets", named2("Clara", stagePic(t, mo, red, "c.png"), true)) // 已经有 -1，不能再请
	for _, a := range []*App{mo, lin} {                                                        // 创建人和管理员都收到
		n := view(t, a).note("ask")
		if n == nil || n.Asset != clara || n.Other != mine || n.By != "阿哲" || !n.New {
			t.Fatalf("%+v", n)
		}
	}
	if v := view(t, zhe); len(v.Notes) != 0 {
		t.Errorf("%+v", v.Notes)
	}
	deny(t, zhe, "只有创建人和管理员", "ask/"+mine, nil)

	x := lin.state().Assets[clara]
	ok(t, lin, "assets/"+clara, obj{"name": "Nora", "gender": "女", "style": "写实", "updated": x.Updated})
	deny(t, lin, "「Clara」已被使用", "assets", named2("Clara", stagePic(t, lin, red, "c.png"), false)) // 留给等着的
	settleLibs(all...)
	for _, a := range all {
		if got := a.state().Assets[mine].Name; got != "Clara" {
			t.Fatalf("%s 看到的是 %s", a.config().Nickname, got)
		}
		if view(t, a).note("ask") != nil {
			t.Error("办好了，请求就该消失")
		}
	}
	n := view(t, zhe).note("given")
	if n == nil || !n.New || n.Name != "Clara" || n.By != "小林" {
		t.Fatalf("%+v", n)
	}
	ok(t, zhe, "notes", obj{"ids": []string{n.ID}})
	if n = view(t, zhe).note("given"); n == nil || n.New {
		t.Errorf("看过了：%+v", n)
	}
	if n := restart(t, zhe).libPush; !n.seen(view(t, zhe).note("given").ID) {
		t.Error("重启以后还记得看过")
	}
}

func TestRefuseName(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	ok(t, mo, "assets", named2("Clara", stagePic(t, mo, red, "a.png"), false))
	settleLibs(all...)
	mine := ok(t, lin, "assets", named2("Clara", stagePic(t, lin, blue, "b.png"), true))["id"]
	settleLibs(all...)
	ok(t, mo, "ask/"+mine, nil)
	deny(t, mo, "已经不需要", "ask/"+mine, nil)
	settleLibs(all...)
	if v := view(t, lin); v.asset(mine).Name != "Clara-1" || v.note("refused") == nil || v.note("refused").By != "莫" {
		t.Errorf("%+v", v.Notes)
	}
}

// 等的人不在线时，由管理员的电脑替他换过来。
func TestAdminTakesName(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	clara := ok(t, mo, "assets", named2("Clara", stagePic(t, mo, red, "a.png"), false))["id"]
	settleLibs(all...)
	mine := ok(t, lin, "assets", named2("Clara", stagePic(t, lin, blue, "b.png"), true))["id"]
	settleLibs(all...)
	ok(t, mo, "assets/"+clara, obj{"name": "Nora", "gender": "女", "style": "写实"})
	mo.libraryWork()
	if got := mo.state().Assets[mine].Name; got != "Clara-1" {
		t.Error("小林在线，由他自己换：", got)
	}
	mo.peers.update(lin.me().ID, func(p *Device) { p.LastSeen, p.okAt, p.cameAt = 0, time.Time{}, time.Time{} })
	mo.lib.wake()
	mo.libraryWork()
	if x := mo.state().Assets[mine]; x.Name != "Clara" || x.Owner != lin.me().ID {
		t.Errorf("%+v", x)
	}
}

// 两个人断网时起了同一个名字，后建的那位收到通知；换了就消失。系统通知只在没人看着时弹。
func TestClashNotes(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	addAsset(t, mo, "Emma", red)
	time.Sleep(2 * time.Millisecond)
	id := addAsset(t, lin, "emma", blue)
	old := postNote
	t.Cleanup(func() { postNote = old })
	var got []platform.Note
	postNote = func(n platform.Note) error { got = append(got, n); return nil }
	lin.editConfig(func(c *Config) { c.LibraryOpen = signOpen(mo.me(), 5) })
	linkAll(t, all...)
	settleLibs(all...)
	lin.pushLibraryNotes(time.Now(), platform.PermOK)
	if len(got) != 1 || got[0].Body == "" || noteLink(got[0].ID) != "#/?notes=1" {
		t.Fatalf("%+v", got)
	}
	if lin.pushLibraryNotes(time.Now(), platform.PermOK); len(got) != 1 {
		t.Error("一条只弹一次")
	}
	if view(t, mo).note("clash") != nil || view(t, lin).note("clash") == nil {
		t.Error("只告诉后建的那位")
	}
	ok(t, lin, "assets/"+id, obj{"name": "Ella", "gender": "女", "style": "写实"})
	if view(t, lin).note("clash") != nil {
		t.Error("换了就好了")
	}
}

// 清理以后名字让给别人了，恢复时要先换个名字；“-1”也不会多出一个。
func TestRestoreTakenName(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	a := all[1]
	id := ok(t, a, "assets", named2("Clara", stagePic(t, a, red, "a.png"), false))["id"]
	linkAll(t, all...)
	settleLibs(all...)
	ok(t, a, "clean/"+id, obj{"on": true})
	other := ok(t, a, "assets", named2("Clara", stagePic(t, a, blue, "b.png"), false))["id"]
	deny(t, a, "请先编辑这项资产", "clean/"+id, obj{"on": false})
	ok(t, a, "assets/"+id, obj{"name": "Nora", "gender": "女", "style": "写实"})
	ok(t, a, "clean/"+id, obj{"on": false})
	if len(a.state().Clashes()) != 0 || a.state().Assets[other].Name != "Clara" {
		t.Error("不该有重名")
	}
}

// 对方已经改了名、申请的人还没同步到：申请不能丢，名字自动换过来。
func TestAskAfterRename(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	clara := ok(t, mo, "assets", named2("Clara", stagePic(t, mo, red, "a.png"), false))["id"]
	settleLibs(all...)
	ok(t, mo, "assets/"+clara, obj{"name": "Nora", "gender": "女", "style": "写实"})
	mine := ok(t, lin, "assets", named2("Clara", stagePic(t, lin, blue, "b.png"), true))["id"]
	settleLibs(all...)
	if got := mo.state().Assets[mine].Name; got != "Clara" {
		t.Error(got)
	}
}

// 创建人的程序还没更新、又一直在线：过一会儿由管理员的电脑代劳。
func TestAdminTakesNameForOldVersion(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	clara := ok(t, mo, "assets", named2("Clara", stagePic(t, mo, red, "a.png"), false))["id"]
	settleLibs(all...)
	mine := ok(t, lin, "assets", named2("Clara", stagePic(t, lin, blue, "b.png"), true))["id"]
	settleLibs(all...)
	ok(t, mo, "assets/"+clara, obj{"name": "Nora", "gender": "女", "style": "写实"})
	mo.libraryWork()
	if mo.libraryWork(); mo.state().Assets[mine].Name != "Clara-1" {
		t.Fatal("先等小林自己的电脑")
	}
	mo.lib.freed[mine] = time.Now().Add(-nameGrace)
	if mo.libraryWork(); mo.state().Assets[mine].Name != "Clara" {
		t.Error("等了这么久还没换，管理员代劳", mo.lib.freed)
	}
	if len(mo.lib.freed) != 0 {
		t.Error("换好了就不用再看")
	}
}

// 对方说过不让，不能反复问。没开机时来的要弹，重启以后不把弹过的再弹一遍。
func TestRefusedOnceAndPushOnce(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	ok(t, mo, "assets", named2("Clara", stagePic(t, mo, red, "a.png"), false))
	settleLibs(all...)
	mine := ok(t, lin, "assets", named2("Clara", stagePic(t, lin, blue, "b.png"), true))["id"]
	settleLibs(all...)
	old := postNote
	t.Cleanup(func() { postNote = old })
	n := 0
	postNote = func(platform.Note) error { n++; return nil }
	mo.pushLibraryNotes(time.Now(), platform.PermOK)
	if n != 1 {
		t.Error("没开机时来的请求，打开以后要弹", n)
	}
	mo.libPush = newLibPusher(mo.dataDir)
	if mo.pushLibraryNotes(time.Now(), platform.PermOK); n != 1 {
		t.Error("重启以后不再弹一遍", n)
	}
	ok(t, mo, "ask/"+mine, nil)
	settleLibs(all...)
	deny(t, lin, "「Clara」已被使用", "assets/"+mine, obj{"name": "Clara", "ask": true, "gender": "女", "style": "写实"})
}
