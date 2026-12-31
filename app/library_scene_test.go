package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lanreview/internal/library"
)

// 场景和角色一样，下面是一个个变体（白天、夜晚……），每个变体能放几张图；同一个场景只建一个；不参加评分、不认图；换创建人、改资料以后还是场景。
func TestScenes(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	linkAll(t, all...)
	pic := func(a *App, n uint8) library.File { return stagePic(t, a, picture2(n), "走廊.png") }
	scene := func(name string, files ...any) obj {
		return obj{"scene": true, "name": name, "gender": "室内", "style": "写实", "tags": []string{"医院"},
			"look": obj{"name": "白天", "tags": []string{"阳光"}, "prompt": "An empty hallway.", "promptZh": "空走廊", "files": obj{"mood": files}}}
	}
	first, back := pic(lin, 11), pic(lin, 13)
	deny(t, lin, "请上传一张图", "assets", scene("医院走廊"))
	deny(t, lin, "请填写场景名", "assets", scene("", first))
	bad := scene("医院走廊", first)
	bad["gender"] = "女"
	deny(t, lin, "室内或室外", "assets", bad)
	r := ok(t, lin, "assets", scene("医院走廊", first, back))
	id, look := r["id"], r["look"]
	x, l := view(t, lin).asset(id), view(t, lin).look(look)
	if !x.Scene || x.Gender != "室内" || l.Name != "白天" || l.Prompt != "An empty hallway." || l.PromptZh != "空走廊" || !slices.Equal(l.Tags, []string{"阳光"}) || len(l.Files["mood"]) != 2 || l.Rated {
		t.Fatalf("%+v %+v", x, l)
	}
	deny(t, lin, "已经有「医院走廊」这个场景了", "assets", scene("医院走廊", pic(lin, 12)))
	plain := scene("码头", pic(lin, 14))
	delete(plain["look"].(obj), "name")
	other := ok(t, lin, "assets", plain)
	if l = view(t, lin).look(other["look"]); l.Name != "默认" {
		t.Errorf("没起名的变体：%q", l.Name)
	}
	deny(t, lin, "已经有「医院走廊」", "assets/"+other["id"], obj{"name": "医院走廊", "gender": "室外", "style": "写实"})
	deny(t, lin, "已经在「医院走廊」", "assets", scene("另一条走廊", first))
	ok(t, lin, "assets", obj{"name": "医院走廊", "gender": "女", "style": "写实", "look": obj{"files": obj{"mood": []any{pic(lin, 11)}}}}) // 角色能用同样的名字和图
	settleLibs(all...)

	night := ok(t, zhe, "looks", obj{"asset": id, "name": "夜晚", "files": obj{"mood": []any{pic(zhe, 15)}}})["id"] // 同事也能加变体
	deny(t, zhe, "修改", "looks/"+look, obj{"name": "x", "files": obj{"mood": []any{first}}})
	deny(t, lin, "请填写变体名", "looks/"+look, obj{"name": "", "files": obj{"mood": []any{back, first}}})
	ok(t, lin, "looks/"+look, obj{"name": "白天", "files": obj{"mood": []any{back, first}}}) // 换先后
	if l = view(t, lin).look(look); l.Files["mood"][0].Hash != back.Hash {
		t.Errorf("%+v", l.Files["mood"])
	}
	ok(t, lin, "assets/"+id, obj{"name": "旧医院走廊", "gender": "室外", "style": "非写实", "tags": []string{}})
	settleLibs(all...)
	settleLibs(all...)
	if v := view(t, mo); v.asset(id) == nil || v.asset(id).Gender != "室外" || !v.asset(id).Safe || v.look(night) == nil {
		t.Fatalf("管理员要收到：%+v", v.asset(id))
	}
	ok(t, mo, "owner", obj{"ids": []string{id}, "owner": mo.me().ID})
	if x = view(t, mo).asset(id); !x.Scene || x.Owner != mo.me().ID {
		t.Errorf("换创建人以后还是场景：%+v", x)
	}
	lib, files := mo.lib.now()
	if got := ownersOf(lib.State()); slices.Contains(got, id) || slices.Contains(got, other["id"]) {
		t.Error("场景不评分")
	}
	if want := toCheck(lib.State()); len(want) != 1 {
		t.Errorf("场景不认图：%v", want)
	}
	var names []string
	root := filepath.Join(files.Root(), "资产保存", "场景")
	filepath.WalkDir(root, func(p string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			names = append(names, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(names)
	if len(names) != 4 || !strings.Contains(strings.Join(names, "\n"), "/夜晚/") || !strings.Contains(strings.Join(names, "\n"), "码头/默认/码头_默认_PIC1.png") {
		t.Errorf("本机文件名：%v", names)
	}
	ok(t, mo, "purge/"+night, obj{})
	deny(t, mo, "只剩这一套", "purge/"+look, obj{})
}

// 同一个场景分开传了的，能并成一个：图加进一个变体，或者各自的变体搬过来；标签合在一起，项目改用并好的，原图不丢。
func TestMergeScenes(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	linkAll(t, all...)
	var pics []library.File
	// 试用版里同名的场景能有几个，这里先用别的名字建，再直接写记录改成一样的
	build := func(a *App, n uint8, variant string, tags ...string) (id, look string) {
		f := stagePic(t, a, picture2(n), "a.png")
		pics = append(pics, f)
		r := ok(t, a, "assets", obj{"scene": true, "name": fmt.Sprint("大厅", n), "gender": "室内", "style": "写实", "tags": tags, "look": obj{"name": variant, "files": obj{"mood": []any{f}}}})
		return r["id"], r["look"]
	}
	one, look := build(lin, 20, "白天", "宫殿", "大门")
	two, _ := build(lin, 21, "白天", "宫殿", "窗户")
	three, _ := build(lin, 22, "白天", "宫殿", "楼梯")
	role := ok(t, lin, "assets", named3("Clara", obj{"mood": []any{stagePic(t, lin, picture2(40), "b.png")}}))["id"]
	settleLibs(all...)
	mine, _ := build(mo, 50, "夜晚", "烛光")
	settleLibs(all...)
	merge := func(together bool, ids ...string) obj { return obj{"look": look, "ids": ids, "together": together} }
	deny(t, lin, "请选择", "merge/"+one, merge(true))
	deny(t, lin, "不能和自己", "merge/"+one, merge(true, one))
	deny(t, lin, "只有创建人和管理员", "merge/"+one, merge(true, mine))
	deny(t, lin, "已经不在", "merge/"+one, merge(true, role))
	deny(t, lin, "已经不在", "merge/"+one, obj{"ids": []string{two}, "together": true})
	ok(t, lin, "merge/"+one, merge(true, two))
	ok(t, lin, "merge/"+one, merge(false, three))
	settleLibs(all...)
	settleLibs(all...)
	ok(t, mo, "merge/"+one, merge(false, mine)) // 管理员能并别人的
	settleLibs(all...)
	settleLibs(all...)
	for _, a := range all {
		v, who := view(t, a), a.config().Nickname
		x := v.asset(one)
		if x == nil || v.asset(two) != nil || v.asset(three) != nil || v.asset(mine) != nil || !slices.Equal(x.Tags, []string{"宫殿", "大门", "窗户"}) || !x.Safe {
			t.Fatalf("%s：%+v", who, x)
		}
		var got []string
		for _, l := range a.state().LooksOf(one) {
			got = append(got, fmt.Sprintf("%s %d %v", l.Name, len(l.Files["mood"]), l.Tags))
		}
		if !slices.Equal(got, []string{"白天 2 []", "白天 2 1 [楼梯]", "夜晚 1 [烛光]"}) {
			t.Errorf("%s 的变体：%q", who, got)
		}
		_, files := a.lib.now()
		for _, f := range pics {
			if _, ok := files.Path(f.Hash); !ok {
				t.Errorf("%s 找不到 %s", who, f.Hash[:6])
			}
		}
	}
}

func ownersOf(s *library.State) (out []string) {
	pics, _ := ratedPics(s)
	for _, p := range pics {
		out = append(out, p.Asset)
	}
	return out
}

// 旧版本不认识场景的记录：不收，也不影响收别的；场景的那组图没有资产可归，不显示。
func TestSceneRecordsAreSeparate(t *testing.T) {
	all := libTeam(t, "莫")
	r := ok(t, all[0], "assets", obj{"scene": true, "name": "码头", "gender": "室外", "style": "写实", "look": obj{"files": obj{"mood": []any{stagePic(t, all[0], red, "a.png")}}}})
	data, err := os.ReadFile(filepath.Join(library.MetaDir(rootOf(all[0])), "records.jsonl"))
	if err != nil || strings.Count(string(data), `"kind":"scene"`) != 1 || strings.Contains(string(data), `"kind":"asset"`) {
		t.Fatalf("%v %s", err, data)
	}
	if view(t, all[0]).asset(r["id"]) == nil {
		t.Error("新版本看得到")
	}
}

func rootOf(a *App) string { _, f := a.lib.now(); return f.Root() }
