package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"lanreview/internal/rating"
	"lanreview/internal/store"
)

// 评分给本机网页的接口。
//
//	POST /api/rating/{op}      next、fail、mine、phone、phones、unbind，见 rateOp
//	GET  /api/rating/stats     管理员看的统计
//	GET  /api/rating/votes     最近的投票，?all=1 导出全部
//	POST /api/rating/params    改参数
//	POST /api/rating/merge     {id, to} 把 id 这台电脑算到 to 名下，to 是空的时分开

const votesShown = 2000

func (a *App) ratingAPI(api *http.ServeMux) {
	api.HandleFunc("POST /api/rating/{op}", a.apiRate)
	admin := func(pattern string, h func(e *rating.Engine, w http.ResponseWriter, r *http.Request) (any, error)) {
		api.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !a.isLibraryAdmin() {
				httpErr(w, errAdmin, http.StatusForbidden)
				return
			}
			e, _, err := a.rateEngine()
			if err != nil {
				httpErr(w, err, http.StatusServiceUnavailable)
				return
			}
			switch out, err := h(e, w, r); {
			case err != nil:
				reply(w, err)
			case out != nil:
				writeJSON(w, out)
			}
		})
	}
	admin("GET /api/rating/stats", func(e *rating.Engine, _ http.ResponseWriter, _ *http.Request) (any, error) {
		return e.Stats(time.Now()), nil
	})
	admin("GET /api/rating/votes", func(e *rating.Engine, w http.ResponseWriter, r *http.Request) (any, error) {
		if r.URL.Query().Has("all") {
			a.exportVotes(e, w)
			return nil, nil
		}
		return e.Votes(votesShown), nil
	})
	admin("POST /api/rating/params", func(e *rating.Engine, _ http.ResponseWriter, r *http.Request) (any, error) {
		p := rating.Defaults()
		if json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&p) != nil {
			return nil, errors.New("参数要填数字")
		}
		return map[string]bool{"ok": true}, e.SetParams(p, a.me().ID, time.Now())
	})
	admin("POST /api/rating/merge", func(e *rating.Engine, _ http.ResponseWriter, r *http.Request) (any, error) {
		var b struct{ ID, To string }
		if err := readJSON(r, &b); err != nil || !store.ValidDeviceID(b.ID) || b.To != "" && !store.ValidDeviceID(b.To) {
			return nil, errors.New("请选择两台电脑")
		}
		return map[string]bool{"ok": true}, e.Merge(b.ID, b.To, time.Now())
	})
}

// exportVotes 把全部投票导出成表格。
func (a *App) exportVotes(e *rating.Engine, w http.ResponseWriter) {
	lib, _ := a.lib.now()
	s := lib.State()
	pic := func(id string) (name, kind string) {
		at := strings.LastIndex(id, "/")
		for _, asset := range s.Users(id[at+1:]) {
			name = s.Assets[asset].Name
		}
		return name, strings.NewReplacer("head/", "人像/", "mood/", "氛围/", "body/", "全身/").Replace(id[:at])
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="votes.csv"; filename*=UTF-8''%E6%8A%95%E7%A5%A8%E8%AE%B0%E5%BD%95.csv`)
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, "\ufeff") // Excel 靠它认出是 UTF-8
	c := csv.NewWriter(w)
	c.Write([]string{"序号", "收到时间", "发题时间", "规则版本", "用户", "设备码", "池", "上图", "下图", "选择", "有效", "原因", "上图编号", "下图编号", "题号"})
	when := func(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15:04:05") }
	for _, v := range e.Votes(0) {
		up, pool := pic(v.A)
		down, _ := pic(v.B)
		choice := []string{"都不喜欢", "上图", "下图"}[v.Choice]
		if v.Void {
			choice = ""
		}
		valid := "否"
		if v.Valid {
			valid = "是"
		}
		c.Write([]string{fmt.Sprint(v.Seq), when(v.At), when(v.Issued), fmt.Sprint(v.Rules + 1), safeCell(a.personName(s, v.Person)), store.DeviceCode(v.Device), pool, safeCell(up), safeCell(down), choice, valid, v.Reason, v.A, v.B, v.ID})
	}
	c.Flush()
}

// safeCell：用户填的名字以 = 之类开头时，表格软件会当成公式去算，前面加一个引号。
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
