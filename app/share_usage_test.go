package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 每个项目占了多少：整个共享文件夹都算，分开说分享和备份。算的时候不让网页等，打不开的不能说成 0。
func TestUsage(t *testing.T) {
	a := newTestApp(t, "A")
	pj := a.pj()
	write := func(pj *Project, rel string, n int) {
		t.Helper()
		at := filepath.Join(pj.config().ShareDir, filepath.FromSlash(rel))
		regressionCheck(t, os.MkdirAll(filepath.Dir(at), 0o755))
		regressionCheck(t, os.WriteFile(at, make([]byte, n), 0o644))
	}
	measure := func(pj *Project) *usageView {
		pj.usage.next = time.Time{}
		pj.usageNow()
		a.dl.bg.Wait()
		return pj.usageNow()
	}
	if pj.usageNow() != nil {
		t.Error("还没算出来，不能说是 0")
	}
	a.dl.bg.Wait()
	before := pj.usageNow() // 批注文件夹里本来就有几个小文件
	if before == nil || before.Shares+before.Backups != 0 {
		t.Fatalf("还没有放东西：%+v", before)
	}
	write(pj, "备份/小乙/片子.mp4", 1000)
	write(pj, "备份/小乙/工程/素材.zip", 200)
	write(pj, "备份/小丙/"+partName("abc"), 30)
	write(pj, "分享/自己的.mp4", 5000)
	write(pj, "自己放的/笔记.txt", 7)
	regressionCheck(t, os.Symlink(filepath.Join(pj.config().ShareDir, "分享"), filepath.Join(pj.config().ShareDir, "备份", "快捷方式")))
	if u := pj.usageNow(); u.Total != before.Total {
		t.Errorf("刚算过，先不重新算：%+v", u)
	}
	if u := measure(pj); u.Shares != 5000 || u.Backups != 1230 || u.Total-before.Total != 6237 {
		t.Errorf("占的空间不对：%+v，原来 %+v", u, before)
	}

	// 所有项目一起列；平时的轮询不算
	other := addTestProject(t, a, "另一个项目 002", "另一个")
	write(other, "备份/小丁/片子.mp4", 70)
	measure(other)
	view := func(args string) (out []struct {
		Name, Code, Lead, LeadName string
		Auto                       autoView
		Usage                      *usageView
	}) {
		t.Helper()
		var got struct{ Projects json.RawMessage }
		w := localDo(a, http.MethodGet, "/api/state?p="+pj.id+args, "")
		regressionCheck(t, json.Unmarshal(w.Body.Bytes(), &got))
		regressionCheck(t, json.Unmarshal(got.Projects, &out))
		return out
	}
	full := view("")
	if len(full) != 2 || full[0].Usage == nil || full[0].Usage.Backups != 1230 || full[1].Usage == nil || full[1].Usage.Backups != 70 ||
		full[1].Code != "另一个项目 002" || full[1].LeadName != "A" || full[1].Lead != a.me().ID || !full[1].Auto.On || full[1].Auto.LimitMB != autoLimitMB {
		t.Errorf("设置里要的不全：%+v", full)
	}
	if short := view("&brief=1"); short[0].Usage != nil || short[0].Code == "" || short[0].Auto.LimitMB != autoLimitMB {
		t.Errorf("平时不用算占了多少，但开关和上限要有，打开设置马上就能画：%+v", short)
	}

	dir := pj.config().ShareDir
	regressionCheck(t, os.Rename(dir, dir+"-挪走"))
	if u := pj.usageNow(); u != nil {
		t.Errorf("文件夹不在了，算不出来：%+v", u)
	}
	regressionCheck(t, os.Rename(dir+"-挪走", dir))
	a.dl.bg.Wait()
}
