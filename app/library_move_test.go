package main

import (
	"slices"
	"testing"
	"time"

	"lanreview/internal/library"
)

// 把图从一套造型挪到另一套：两套一起改，有一套不行就都不改；权限、版本照样核对。
func TestMoveAcrossLooks(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	linkAll(t, all...)
	head, mood, other := stagePic(t, lin, red, "a.png"), stagePic(t, lin, blue, "b.png"), stagePic(t, lin, picture2(9), "c.png")
	r := ok(t, lin, "assets", person("Clara", obj{"headFront": []any{head}, "mood": []any{mood}}))
	id, one := r["id"], r["look"]
	two := ok(t, lin, "looks", obj{"asset": id, "name": "红裙", "files": obj{"headFront": []any{other}}})["id"]
	settleLibs(all...)
	theirs := ok(t, zhe, "looks", obj{"asset": id, "name": "阿哲的", "files": obj{"mood": []any{stagePic(t, zhe, picture2(10), "d.png")}}})["id"]
	settleLibs(all...)
	edit := func(id, name string, files obj) obj { return obj{"id": id, "name": name, "files": files} }
	has := func(a *App, id, slot string) (out []string) {
		for _, f := range view(t, a).look(id).Files[slot] {
			out = append(out, f.Hash)
		}
		return out
	}
	deny(t, lin, "至少保留一张", "looks-together", []obj{edit(two, "红裙", obj{"headFront": []any{other}, "mood": []any{mood, head}}), edit(one, "日常", obj{})})
	if len(has(lin, two, "mood")) != 0 {
		t.Fatal("一套不行，另一套也不能改")
	}
	deny(t, zhe, "只有创建人", "looks-together", []obj{edit(theirs, "阿哲的", obj{"mood": []any{mood}}), edit(one, "日常", obj{"headFront": []any{head}})})
	stale := edit(one, "日常", obj{"headFront": []any{head}})
	stale["updated"] = 1
	deny(t, lin, "刚刚有人改过", "looks-together", []obj{edit(two, "红裙", obj{"headFront": []any{other}, "mood": []any{mood}}), stale})
	deny(t, lin, "请求不对", "looks-together", []obj{stale})
	ok(t, lin, "looks-together", []obj{edit(two, "红裙", obj{"headFront": []any{other}, "mood": []any{mood}}), edit(one, "日常", obj{"headFront": []any{head}})})
	settleLibs(all...)
	settleLibs(all...)
	for _, a := range all {
		if !slices.Equal(has(a, two, "mood"), []string{mood.Hash}) || len(has(a, one, "mood")) != 0 {
			t.Errorf("%s 没跟着变", a.config().Nickname)
		}
	}
	_, files := mo.lib.now() // 管理员的电脑：图跟着挪了文件夹，没有丢
	at, found := files.Path(mood.Hash)
	if s := mo.state(); !found || !files.InPlace(s, id, library.Skip{}) {
		t.Errorf("原图在 %q %v", at, time.Now())
	}
}
