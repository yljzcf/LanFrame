package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"lanreview/internal/platform"
)

// 数是从真的图里记下来的。
func TestKindOfSight(t *testing.T) {
	b := func(x, y, w, h float64) platform.Box { return platform.Box{X: x, Y: y, W: w, H: h} }
	list := func(b ...platform.Box) []platform.Box { return b }
	for name, x := range map[string]struct {
		s    platform.Sight
		want string
	}{
		"头像":           {platform.Sight{Faces: list(b(.3, .25, .4, .42)), Upper: list(b(.05, .05, .9, .94))}, sightHead},
		"穿得多的头像":       {platform.Sight{Faces: list(b(.35, .2, .3, .28)), Upper: list(b(0, 0, 1, 1)), Full: list(b(0, 0, 1, 1))}, sightHead},
		"头像多认出一个上半身":   {platform.Sight{Faces: list(b(.3, .25, .4, .42)), Upper: list(b(.05, .05, .9, .94), b(.1, .5, .8, .5))}, sightHead},
		"单人全身":         {platform.Sight{Faces: list(b(.4, .1, .1, .09)), Upper: list(b(.3, .05, .4, .45)), Full: list(b(.3, .03, .4, .94))}, sightBody},
		"头部多视图":        {platform.Sight{Faces: list(b(.1, .3, .15, .42), b(.45, .3, .1, .4)), Upper: list(b(.02, .05, .3, .95), b(.35, .05, .3, .95), b(.68, .05, .3, .95))}, sightHeadTurn},
		"全身多视图":        {platform.Sight{Faces: list(b(.15, .1, .05, .09), b(.5, .1, .04, .09)), Upper: list(b(.1, .05, .2, .45), b(.45, .05, .15, .45), b(.8, .05, .2, .45)), Full: list(b(.1, .04, .2, .92), b(.45, .04, .15, .92), b(.8, .04, .2, .92))}, sightBodyTurn},
		"背对着的认不出脸":     {platform.Sight{Faces: list(b(.15, .1, .05, .09)), Upper: list(b(.1, .05, .2, .45), b(.45, .05, .15, .45), b(.8, .05, .2, .45))}, sightBodyTurn},
		"四格：上面头部，下面全身": {platform.Sight{Faces: list(b(.18, .1, .27, .15), b(.78, .12, .19, .1)), Upper: list(b(.16, .45, .21, .23)), Full: list(b(0, .04, .66, .94), b(.53, .05, .48, .93))}, sightCollage},
		"四格，框都连在一起":    {platform.Sight{Faces: list(b(.13, .16, .3, .22), b(.59, .14, .23, .17)), Upper: list(b(.6, .04, .4, .94), b(.01, .04, .5, .93))}, sightCollage},
		"什么都没认出来，不提醒":  {platform.Sight{}, ""},
		"远处的人，认不准":     {platform.Sight{Faces: list(b(.5, .5, .05, .08)), Full: list(b(.45, .45, .1, .4))}, ""},
	} {
		if got := kindOfSight(&x.s); got != x.want {
			t.Errorf("%s：%q，应该是 %q", name, got, x.want)
		}
	}
}

// 管理员检查全库：每张只认一次，认过的、说没放错的重新打开还记得；别人不能查。
func TestCheckLibrary(t *testing.T) {
	if !platform.CanLook {
		t.Skip("只有 Mac 能认")
	}
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	add := func(name string, pic []byte) {
		ok(t, mo, "assets", named3(name, obj{"headFront": []any{stagePic(t, mo, pic, "a.png")}}))
	}
	add("Clara", red)
	ok(t, mo, "assets", named3("Nora", obj{"mood": []any{stagePic(t, mo, blue, "a.png")}}))
	n, fail := 0, false
	setVar(t, &lookAt, func([]byte) (*platform.Sight, error) {
		if n++; fail {
			return nil, errors.New("打不开")
		}
		return &platform.Sight{Faces: []platform.Box{{X: .4, Y: .1, W: .1, H: .09}}, Full: []platform.Box{{X: .3, Y: 0, W: .4, H: .95}}}, nil
	})
	check := func(a *App) *checkView {
		t.Helper()
		var v checkView
		for range 100 {
			w := localDo(a, http.MethodGet, "/api/library/check", "")
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &v) != nil {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if v.Left == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		return &v
	}
	v := check(mo)
	if v.Total != 2 || v.Left != 0 || len(v.Kinds) != 2 || n != 2 {
		t.Fatalf("%+v %d", v, n)
	}
	id := ""
	for hash, kind := range v.Kinds {
		if id = "headFront/" + hash; kind != sightBody {
			t.Error(kind)
		}
	}
	done := localDo(mo, http.MethodPost, "/api/library/check/ok", `{"id":"`+id+`"}`)
	for range 100 { // 认完以后在后台存
		mo.sights.mu.Lock()
		busy := mo.sights.busy
		mo.sights.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mo.sights = sights{} // 就像重新打开
	if v = check(mo); done.Code != http.StatusOK || n != 2 || !slices.Contains(v.Fine, id) {
		t.Errorf("认过的不用再认：%d %+v", n, v)
	}
	fail = true
	add("Willa", picture2(7))
	if v = check(mo); n != 3 || v.Total != 3 || len(v.Kinds) != 3 {
		t.Errorf("打不开的也算看过，不能一直重试：%d %+v", n, v)
	}
	if w := localDo(lin, http.MethodGet, "/api/library/check", ""); w.Code == http.StatusOK {
		t.Error("只有管理员能查")
	}
	if w := localDo(lin, http.MethodPost, "/api/library/sight", "不是图片"); w.Code != http.StatusOK || w.Body.String() == "" {
		t.Errorf("选图时谁都能问，认不出来也不报错：%d", w.Code)
	}
}
