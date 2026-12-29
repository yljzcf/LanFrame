package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lanreview/internal/media"
	"lanreview/internal/platform"
)

// 备份过的随时可以自己取消：原主人还在用、还没回答是不是误删、已经确认不要、自己说过要留着，都一样。
func TestRemoveBackup(t *testing.T) {
	a, b, fp := gonePair(t)
	trashed := stubTrash(t)
	owner := a.me().ID
	remove := func(who, fp string) string {
		t.Helper()
		w := localPost(t, b, "/backup/remove", fmt.Sprintf(`{"owner":%q,"fp":%q}`, who, fp))
		b.dl.bg.Wait()
		if w.Code == http.StatusOK {
			return ""
		}
		return strings.TrimSpace(w.Body.String())
	}
	entry := func(name string) *media.VideoEntry { return findName(t, under(b.pj(), owner), name) }

	// 认错人的、不是备份的不动
	addMedia(t, b.pj(), "自己的.mp4", "自己的内容")
	own := findName(t, b.pj().listing(), "自己的.mp4").FP
	for _, c := range [][2]string{{b.me().ID, fp}, {b.me().ID, own}, {"", own}, {owner, own}, {owner, "没有的"}} {
		if msg := remove(c[0], c[1]); !strings.Contains(msg, "没有它的备份了") {
			t.Errorf("%v 不该能删：%q", c, msg)
		}
	}
	if len(*trashed) != 0 {
		t.Fatalf("什么都不该动：%v", *trashed)
	}

	// 原主人还没回答是不是误删，自己也可以删；没有别人存着，原主人就不会再被问
	if v := entry("片子.mp4"); !v.Backup || !v.Local {
		t.Fatalf("应该显示成备份版：%+v", v)
	}
	if msg := remove(owner, fp); msg != "" {
		t.Fatal(msg)
	}
	if len(*trashed) != 1 || tree(b.pj()) != "A/留着的.mp4" || !b.pj().auto.skipped(fp) || len(b.downloadsView()) != 1 {
		t.Errorf("移走这一个，不再自动备份，传输里的记录一起去掉：%v %s", *trashed, tree(b.pj()))
	}
	for _, v := range under(b.pj(), owner) {
		if v.FP == fp && v.Local {
			t.Errorf("对勾应该没了：%+v", v)
		}
	}
	syncBoth(a, b)
	if got := names(a.pj().lost()); got != "" {
		t.Errorf("没有人存着了，恢复不了，不该再问：%s", got)
	}

	// 原主人还有的，删了以后不会自动备份回来，自己点“备份”可以再存一份
	keep := entry("留着的.mp4")
	if msg := remove(owner, keep.FP); msg != "" || tree(b.pj()) != "" {
		t.Fatalf("%s %s", msg, tree(b.pj()))
	}
	if v := entry("留着的.mp4"); v.Local || v.Backup || v.Missing {
		t.Errorf("原主人那里还有，按钮变回没打勾的：%+v", v)
	}
	if todo := b.pj().autoTodo(b.pj().peers()); len(todo) != 0 {
		t.Errorf("不能又自动备份回来：%d", len(todo))
	}
	regressionCheck(t, b.pj().startVideoBackup(owner, keep.FP, false))
	waitDownloads(t, b)
	b.pj().rescan()
	if v := entry("留着的.mp4"); !v.Local {
		t.Errorf("应该又备份好了：%+v", v)
	}

	// 自己挪到“备份”外面用着的不动
	share := b.pj().config().ShareDir
	regressionCheck(t, os.Rename(filepath.Join(share, "备份", "A", "留着的.mp4"), filepath.Join(share, "分享", "留着的.mp4")))
	b.pj().rescan()
	if msg := remove(owner, keep.FP); !strings.Contains(msg, "你自己放到别处的") || !fileExists(filepath.Join(share, "分享", "留着的.mp4")) {
		t.Errorf("挪走的不能动：%q", msg)
	}
	if len(*trashed) != 2 {
		t.Errorf("一共只该移走两次：%v", *trashed)
	}
}

// 移不走的说明原因，文件和对勾都还在；自己在访达里删掉了的，不算出错。
func TestRemoveBackupFails(t *testing.T) {
	a, b, fp := gonePair(t)
	stubTrash(t)
	work := trashPath
	setVar(t, &trashPath, func(string) error { return errors.New("in use") })
	err := b.pj().removeBackup(a.me().ID, fp)
	if err == nil || !strings.Contains(err.Error(), "没能移到") || strings.Contains(err.Error(), "in use") || b.pj().auto.skipped(fp) {
		t.Errorf("应该说清楚，也不能记成删过了：%v", err)
	}
	trashPath = func(string) error { return platform.ErrTrashCanceled }
	if err := b.pj().removeBackup(a.me().ID, fp); err == nil || !strings.Contains(err.Error(), "你点了取消") {
		t.Errorf("用户自己点的取消：%v", err)
	}
	trashPath = work
	regressionCheck(t, os.Remove(filepath.Join(b.pj().config().ShareDir, "备份", "A", "第一集", "片子.mp4")))
	if err := b.pj().removeBackup(a.me().ID, fp); err != nil || !b.pj().auto.skipped(fp) {
		t.Errorf("已经没有了，就当删好了：%v", err)
	}
	b.dl.bg.Wait()
}

// 原主人确认不要的，用户说过留着以后不再问，但取消备份时仍然要能说明他已经不要了。
func TestDisownedAfterKeep(t *testing.T) {
	a, b, fp := gonePair(t)
	if len(b.pj().disowned()) != 0 {
		t.Error("原主人还没回答，不能说他不要了")
	}
	answer(t, a, "drop", fp)
	syncBoth(a, b)
	answer(t, b, "keep", fp)
	if len(b.pj().unwanted()) != 0 || names(b.pj().disowned()) != "片子.mp4" {
		t.Errorf("不再问，但还记得原主人不要了：%s", names(b.pj().disowned()))
	}
}

// “清理”列出原主人那边已经没有的，写明为什么；只动选中的，原主人又放回来的不动。
func TestLeftovers(t *testing.T) {
	a, b, fp := gonePair(t)
	trashed := stubTrash(t)
	list := func() string {
		t.Helper()
		w := localDo(b, http.MethodGet, "/api/leftovers", "")
		var got []struct {
			Name, Project, OwnerName, Why string
			Others                        []string
			Kept                          bool
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%v %d %s", err, w.Code, w.Body)
		}
		out := []string{}
		for _, v := range got {
			if v.Project != b.pj().id || v.OwnerName != "A" || v.Others == nil {
				t.Errorf("信息不全：%+v", v)
			}
			s := v.Name + ":" + v.Why
			if v.Kept {
				s += ":留着"
			}
			out = append(out, strings.Join(append([]string{s}, v.Others...), "+"))
		}
		return strings.Join(out, " ")
	}
	clean := func(project string, fps ...string) string {
		t.Helper()
		items := []map[string]string{}
		for _, fp := range fps {
			items = append(items, map[string]string{"project": project, "fp": fp})
		}
		body, _ := json.Marshal(items)
		w := localDo(b, http.MethodPost, "/api/leftovers/clean", string(body))
		b.dl.bg.Wait()
		return strings.TrimSpace(w.Body.String())
	}

	if got := list(); got != "片子.mp4:lost" {
		t.Errorf("原主人还有的不列；没有了的，他还没回答：%s", got)
	}
	offline(b, a)
	if got := list(); got != "片子.mp4:unknown" {
		t.Errorf("原主人不在线，说不准：%s", got)
	}
	syncBoth(a, b)
	answer(t, a, "drop", fp)
	syncBoth(a, b)
	if got := list(); got != "片子.mp4:disowned" {
		t.Errorf("原主人确认不要了：%s", got)
	}
	answer(t, b, "keep", fp)
	if got := list(); got != "片子.mp4:disowned:留着" {
		t.Errorf("说过要留着的也列出来，自己决定：%s", got)
	}

	// 用同名文件又导出过的，旧的那份是旧导出
	keep := findName(t, under(b.pj(), a.me().ID), "留着的.mp4").FP
	addMedia(t, a.pj(), "留着的.mp4", "又导出了一次，内容不一样了")
	a.pj().rescan()
	syncBoth(a, b)
	if got := list(); !strings.Contains(got, "留着的.mp4:old") {
		t.Errorf("应该列出旧导出：%s", got)
	}

	// 只动选中的；没列出来的、别的项目的，直接调接口也不动
	fresh := findName(t, a.pj().listing(), "留着的.mp4").FP
	if got := clean(b.pj().id, fresh, "没有的"); got != `{"n":0}` {
		t.Errorf("没列出来的不能动：%s", got)
	}
	if got := clean("别的项目", fp); got != `{"n":0}` || len(*trashed) != 0 {
		t.Errorf("别的项目的不能动：%s %v", got, *trashed)
	}
	if got := clean(b.pj().id); !strings.Contains(got, "没有选中文件") {
		t.Errorf("什么都没选：%s", got)
	}
	if got := clean(b.pj().id, keep); got != `{"n":1}` || len(*trashed) != 1 || tree(b.pj()) != "A/第一集/片子.mp4" || !b.pj().auto.skipped(keep) {
		t.Errorf("只移走选中的：%s %v %s", got, *trashed, tree(b.pj()))
	}

	// 打开窗口以后，原主人又放回来了
	addMedia(t, a.pj(), "又放回来.mp4", "片子的内容")
	syncBoth(a, b)
	if got := clean(b.pj().id, fp); got != `{"n":0}` || tree(b.pj()) != "A/第一集/片子.mp4" {
		t.Errorf("原主人又放回来的不动：%s %s", got, tree(b.pj()))
	}
	if got := list(); got != "" {
		t.Errorf("都没有了：%s", got)
	}
}

// 还有谁存着要说出来；自己挪到“备份”外面用着的不列。
func TestLeftoversOthers(t *testing.T) {
	a, b, fp := gonePair(t)
	c := newTestApp(t, "C")
	serve(t, b, c)
	serve(t, c, b)
	syncBoth(b, c)
	regressionCheck(t, c.pj().startVideoBackup(a.me().ID, fp, false))
	waitDownloads(t, c)
	c.pj().rescan()
	syncBoth(b, c)
	got := b.pj().leftovers()
	if len(got) != 1 || strings.Join(got[0].Others, " ") != "C" {
		t.Fatalf("C 也存着：%+v", got)
	}
	share := b.pj().config().ShareDir
	regressionCheck(t, os.Rename(filepath.Join(share, "备份", "A", "第一集", "片子.mp4"), filepath.Join(share, "分享", "片子.mp4")))
	b.pj().rescan()
	if got := b.pj().leftovers(); len(got) != 0 {
		t.Errorf("挪到别处用着的不列：%+v", got[0].VideoEntry)
	}
}

func TestCleanupPreservesChangedCopyAfterClearingHistory(t *testing.T) {
	a, b, fp := gonePair(t)
	trashed := stubTrash(t)
	pj := b.pj()
	path := pj.videos.Get(fp).Path()
	info, err := os.Stat(path)
	regressionCheck(t, err)
	clearAll(t, b)
	if pj.getBackups().Digest(fp) == "" {
		t.Fatal("移除记录后仍应能核对原始内容")
	}
	changed := strings.Repeat("a", int(info.Size()))
	regressionCheck(t, os.WriteFile(path, []byte(changed), 0o644))
	setTime(t, path, info.ModTime())
	var result cleanResult
	pj.cleanLeftovers([]string{fp}, &result)
	if result.Changed != 1 || result.Moved != 0 {
		t.Fatalf("清理应保留内容变化的文件：%+v", result)
	}
	err = pj.removeBackup(a.me().ID, fp)
	if err == nil || !strings.Contains(err.Error(), "改过") || len(*trashed) != 0 || readFile(t, path) != changed {
		t.Fatalf("移除备份应保留改过的文件：%v，移走 %v", err, *trashed)
	}
}

func TestBackupPathRejectsRedirectedFolder(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	if err := os.Symlink(other, filepath.Join(root, "folder")); err != nil {
		t.Skip(err)
	}
	if checkBackupPath(root, filepath.Join(root, "folder", "test.png")) == nil {
		t.Fatal("不能沿链接移走其他目录里的文件")
	}
}
