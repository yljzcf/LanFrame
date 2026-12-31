package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// 自己认不了的，签上名请管理员的电脑认；他也不行、不在线时说清楚，由人手填。
func TestDescribeByAdmin(t *testing.T) {
	all := libTeam(t, "莫", "小林")
	mo, lin := all[0], all[1]
	mo.describer, lin.describer = newDescriber(), newDescriber()
	can, asked := map[string]bool{}, ""
	setVar(t, &runDescribe, func(_ context.Context, arg string, pic []byte) ([]byte, error) {
		if arg == "-check" {
			if can["now"] {
				return nil, nil
			}
			return nil, errors.New("不行")
		}
		asked = arg + "/" + string(pic)
		if string(pic) == "坏的" {
			return nil, errors.New("May contain unsafe content")
		}
		return []byte(`{"name":["医院走廊"],"things":["病床"," 病床","","\u0007门"]}`), nil
	})
	see := func(a *App, body string) (int, string) {
		w := localDo(a, http.MethodPost, "/api/library/describe/scene", body)
		return w.Code, w.Body.String()
	}
	if code, text := see(lin, "图"); code == http.StatusOK || !strings.Contains(text, "请手动填写") {
		t.Errorf("都不行：%d %s", code, text)
	}
	if code, text := see(mo, "图"); code == http.StatusOK || !strings.Contains(text, "Apple 智能") {
		t.Errorf("管理员自己不行：%d %s", code, text)
	}
	linkAll(t, all...)
	can["now"] = true
	mo.describer.checked = time.Time{}
	mo.canDescribe()
	can["now"] = false // 只有管理员的行
	code, text := see(lin, "图")
	var got map[string][]string
	json.Unmarshal([]byte(text), &got)
	if code != http.StatusOK || asked != "scene/图" || len(got["things"]) != 2 || got["things"][1] != "门" || got["name"][0] != "医院走廊" {
		t.Errorf("请管理员认：%d %s（%s）", code, text, asked)
	}
	if !view(t, lin).Describe || !view(t, mo).Describe {
		t.Error("网页要知道能认")
	}
	if code, text := see(lin, "坏的"); code == http.StatusOK || !strings.Contains(text, "没认出来") {
		t.Errorf("认不出来：%d %s", code, text)
	}
	mo.describer.day, mo.describer.asked = time.Now().Format(time.DateOnly), map[string]int{lin.me().ID: describeDay}
	if code, text := see(lin, "图"); code != http.StatusTooManyRequests || !strings.Contains(text, "太多") {
		t.Errorf("一天有上限：%d %s", code, text)
	}
	if w := localDo(lin, http.MethodPost, "/api/library/describe/别的", "图"); w.Code != http.StatusNotFound {
		t.Error("别的种类没有")
	}
	offline(lin, mo)
	if view(t, lin).Describe {
		t.Error("管理员不在线，自己又不行")
	}
}

// 系统版本只告诉管理员，别的同事看不到。
func TestDevicesOnlyForAdmin(t *testing.T) {
	all := libTeam(t, "莫", "小林", "阿哲")
	mo, lin, zhe := all[0], all[1], all[2]
	setVar(t, &runDescribe, func(context.Context, string, []byte) ([]byte, error) { return nil, errors.New("不行") })
	linkAll(t, all...)
	lin.tellAbout(time.Now())
	list := func(a *App) (out []deviceView, code int) {
		w := localDo(a, http.MethodGet, "/api/library/devices", "")
		json.Unmarshal(w.Body.Bytes(), &out)
		return out, w.Code
	}
	got, _ := list(mo)
	os := map[string]string{}
	for _, x := range got {
		os[x.Name] = x.OS
	}
	if len(got) != 3 || os["莫"] == "" || os["小林"] == "" || os["阿哲"] != "" {
		t.Errorf("还没告诉的只有名字：%+v", got)
	}
	if _, code := list(zhe); code != http.StatusForbidden {
		t.Error("别的同事看不到")
	}
	if w := localDo(zhe, http.MethodGet, "/peer/info", ""); strings.Contains(w.Body.String(), "macOS") {
		t.Error("公开的信息里不带系统版本")
	}
	mo.about = aboutBook{} // 就像重新打开
	if got, _ = list(mo); len(got) != 3 || !strings.Contains(got[0].OS+got[1].OS+got[2].OS, os["小林"]) {
		t.Errorf("记在硬盘上：%+v", got)
	}
	if next := lin.about.next; next.Before(time.Now().Add(5 * time.Hour)) {
		t.Error("送到了就隔几个小时再送")
	}
}
