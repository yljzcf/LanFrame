package media

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lanreview/internal/store"
)

func newVersions(t *testing.T) *Versions {
	t.Helper()
	return openVersions(t, filepath.Join(t.TempDir(), "versions.json"))
}

func anns(fps ...string) map[string]bool {
	out := map[string]bool{}
	for _, fp := range fps {
		out[fp] = true
	}
	return out
}

// show 把列表写成一行，比如 "a:v01不在 b:v02"。
func show(list []*VideoEntry) string {
	var out []string
	for _, e := range list {
		s := fmt.Sprintf("%s:v%02d", e.FP, e.Version)
		if e.Missing {
			s += "不在"
		}
		if e.Suggest != "" {
			s += "像" + e.Suggest
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// 审片人还开着旧的那一版时，分享者用同名文件覆盖了导出，批注后来才到：旧版本要列出来，新文件顺延一个版本号。
// 没有批注的不列出来，也不占版本号。
func TestLateAnnotationKeepsOldVersion(t *testing.T) {
	vs := newVersions(t)
	at := func(fp string, mod int64) *VideoInfo {
		return &VideoInfo{FP: fp, Kind: KindVideo, Name: "EP03.mp4", Dir: "分享", ModTime: mod, Size: 100}
	}
	scan := func(ann map[string]bool, videos ...*VideoInfo) string {
		t.Helper()
		if err := vs.Update(videos, ann, true); err != nil {
			t.Fatal(err)
		}
		return show(vs.Listing(videos, ann, true))
	}
	scan(nil, at("一", 1))
	scan(nil, at("二", 2))
	if got := scan(nil, at("三", 3)); got != "三:v01" {
		t.Fatalf("都没有批注时只有现在的文件，还是 v01：%s", got)
	}
	group := vs.Listing([]*VideoInfo{at("三", 3)}, nil, true)[0].Group
	if err := vs.SetName(group, "第三集"); err != nil {
		t.Fatal(err)
	}

	// 批注刚到、还没再扫描一次，列表里就要有，编的号也要和"改名""改正"用的一样
	ann := anns("二")
	list := vs.Listing([]*VideoInfo{at("三", 3)}, ann, true)
	if got := show(list); got != "二:v01不在 三:v02" {
		t.Fatalf("旧版本应该列成“文件已不在”，新文件顺延：%s", got)
	}
	for _, e := range list {
		if e.Group != group || e.Title != "第三集" || e.Versions != 2 || e.Name != "EP03.mp4" || e.Dir != "分享" {
			t.Errorf("应该在同一个组里，共 2 个版本：%+v", e)
		}
	}
	if n, err := vs.VersionOf("三"); n != 2 || err != nil {
		t.Errorf("版本号应该和列表一样：%d %v", n, err)
	}
	if n, err := vs.VersionOf("一"); n != 0 || err != nil {
		t.Errorf("没有批注的旧导出没有版本号，但还是自己的文件：%d %v", n, err)
	}

	// 重启以后、再覆盖一次以后也一样
	scan(ann, at("三", 3))
	vs = openVersions(t, vs.path)
	if got := scan(ann, at("四", 4)); got != "二:v01不在 四:v02" {
		t.Fatalf("重启后再覆盖一次：%s", got)
	}
	// 批注都删了，旧版本不再列出来，新文件的号不变：大家已经叫它 v02 了
	if got := scan(nil, at("四", 4)); got != "四:v02" {
		t.Fatalf("批注删掉以后：%s", got)
	}
}

// 新文件是从别处拷来的、修改时间比旧的还早，也排在被它盖掉的后面。
func TestReplacedIsAlwaysOlder(t *testing.T) {
	vs := newVersions(t)
	a := &VideoInfo{FP: "a", Name: "x.mp4", ModTime: 300}
	b := &VideoInfo{FP: "b", Name: "x.mp4", ModTime: 200}
	c := &VideoInfo{FP: "c", Name: "x.mp4", ModTime: 100}
	for _, v := range []*VideoInfo{a, b, c} {
		vs.Update([]*VideoInfo{v}, nil, true)
	}
	if got := show(vs.Listing([]*VideoInfo{c}, anns("a", "b"), true)); got != "a:v01不在 b:v02不在 c:v03" {
		t.Fatalf("应该按谁盖掉谁排：%s", got)
	}
	// 先有批注、后来归成一组的也一样
	vs = newVersions(t)
	vs.Update([]*VideoInfo{a}, nil, true)
	vs.Update([]*VideoInfo{b}, anns("a"), true)
	if err := vs.Answer("b", true); err != nil {
		t.Fatal(err)
	}
	if got := show(vs.Listing([]*VideoInfo{b}, anns("a"), true)); got != "a:v01不在 b:v02" {
		t.Fatalf("确认成新版本以后：%s", got)
	}
}

// 被盖掉的旧文件又放了回来，就是现在的文件；换下来的那份再等批注。
func TestReplacedComesBack(t *testing.T) {
	vs := newVersions(t)
	a, b := &VideoInfo{FP: "a", Name: "x.mp4", ModTime: 1}, &VideoInfo{FP: "b", Name: "x.mp4", ModTime: 2}
	for _, v := range []*VideoInfo{a, b, a} {
		vs.Update([]*VideoInfo{v}, nil, true)
	}
	if got := show(vs.Listing([]*VideoInfo{a}, nil, true)); got != "a:v01" {
		t.Fatalf("又换回原来那份：%s", got)
	}
	if got := show(vs.Listing([]*VideoInfo{a}, anns("b"), true)); got != "b:v01不在 a:v02" {
		t.Fatalf("中间那份来了批注：%s", got)
	}
	c := &VideoInfo{FP: "c", Name: "x.mp4", ModTime: 3}
	vs.Update([]*VideoInfo{c}, nil, true)
	if got := show(vs.Listing([]*VideoInfo{c}, nil, true)); got != "c:v01" {
		t.Fatalf("前面两份都没有批注，不占版本号：%s", got)
	}
	// 两份都在（旧的另外放了一个地方）：各是一个版本
	a2 := &VideoInfo{FP: "a", Name: "x.mp4", Dir: "旧的", ModTime: 1}
	vs.Update([]*VideoInfo{a2, c}, nil, true)
	if got := show(vs.Listing([]*VideoInfo{a2, c}, nil, true)); got != "a:v01 c:v02" {
		t.Fatalf("旧的又找回来了：%s", got)
	}
}

// 被盖掉的旧导出跟着新文件走：归到别的视频、单独拆出来以后，晚到的批注还和它在一起。
func TestReplacedFollowsMove(t *testing.T) {
	vs := newVersions(t)
	old := &VideoInfo{FP: "旧片", Name: "EP03.mp4", ModTime: 1}
	a := &VideoInfo{FP: "a", Name: "EP03_v2.mp4", ModTime: 2}
	b := &VideoInfo{FP: "b", Name: "EP03_v2.mp4", ModTime: 3}
	c := &VideoInfo{FP: "c", Name: "EP03_v2.mp4", ModTime: 4}
	vs.Update([]*VideoInfo{old, a}, nil, true)
	vs.Update([]*VideoInfo{old, b}, nil, true)
	vs.Update([]*VideoInfo{old, c}, nil, true)
	ann := anns("b")
	if got := show(vs.Listing([]*VideoInfo{old, c}, ann, true)); got != "旧片:v01 b:v02不在 c:v03像EP03.mp4" {
		t.Fatalf("覆盖了两次，“是不是新版本”还没回答：%s", got)
	}
	if err := vs.Answer("c", true); err != nil {
		t.Fatal(err)
	}
	list := vs.Listing([]*VideoInfo{old, c}, anns("a", "b"), true)
	if got := show(list); got != "旧片:v01 a:v02不在 b:v03不在 c:v04" || list[0].Group != list[3].Group || len(vs.cur.Groups) != 1 {
		t.Fatalf("回答“是的”以后，几次导出都归过去：%s，%d 个组", got, len(vs.cur.Groups))
	}
	// 手动拆出来：只拆选中的这一个，已经列出来的旧版本留在原处
	vs.Update([]*VideoInfo{old, c}, ann, true)
	if err := vs.Move("c", ""); err != nil {
		t.Fatal(err)
	}
	list = vs.Listing([]*VideoInfo{old, c}, ann, true)
	if got := show(list); got != "旧片:v01 b:v02不在 c:v02" || list[1].Group == list[2].Group {
		t.Fatalf("拆出来以后：%s", got)
	}
}

// 一直没有批注的，30 天后清掉；在那之后才来批注的，按批注里记的名字列出来，每个各自一个组。
func TestReplacedIsSweptAndAdopted(t *testing.T) {
	vs := newVersions(t)
	a, b := &VideoInfo{FP: "a", Name: "x.mp4", ModTime: 1}, &VideoInfo{FP: "b", Name: "x.mp4", ModTime: 2}
	vs.Update([]*VideoInfo{a}, nil, true)
	vs.Update([]*VideoInfo{b}, nil, true)
	age := func(days int) {
		_, v := vs.cur.find("a")
		v.ReplacedAt = time.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	}
	age(29)
	vs.Update([]*VideoInfo{b}, nil, true)
	if g, _ := vs.cur.find("a"); g == nil {
		t.Fatal("还没到 30 天，不能清掉")
	}
	age(31)
	vs.Update([]*VideoInfo{b}, nil, false)
	if g, _ := vs.cur.find("a"); g == nil {
		t.Fatal("没扫描完时不清理")
	}
	vs.Update([]*VideoInfo{b}, nil, true)
	if g, _ := vs.cur.find("a"); g != nil {
		t.Fatal("过了 30 天、没有批注，应该清掉")
	}

	for _, name := range []string{"", "没有扩展名", "分享/x.mp4", "a\nb.mp4", strings.Repeat("长", 500) + ".mp4"} {
		if vs.Adopt(map[string]store.VideoRef{"z": {FP: "z", Name: name}}); len(vs.cur.Groups) != 1 {
			t.Errorf("名字不正常的不收：%.20q", name)
		}
	}
	refs := map[string]store.VideoRef{
		"a": {FP: "a", Name: "x.mp4", FPS: 25},
		"b": {FP: "b", Name: "现在的不用管.mp4"},
		"c": {FP: "c", Name: "很久以前_v03.mp4"},
	}
	if err := vs.Adopt(refs); err != nil {
		t.Fatal(err)
	}
	list := vs.Listing([]*VideoInfo{b}, anns("a", "c"), true)
	if got := show(list); got != "b:v01 a:v01不在 c:v03不在" {
		t.Fatalf("应该补出两个“文件已不在”的：%s", got)
	}
	if list[0].Group == list[1].Group || list[1].Group == list[2].Group || list[1].Group == "" {
		t.Error("补出来的要各自一个组，不能被网页并成同一个视频的几个版本")
	}
	if e := list[1]; e.Kind != KindVideo || e.Name != "x.mp4" || e.FPS != 25 || e.Versions != 1 {
		t.Errorf("名字、类型、帧率照批注里记的：%+v", e)
	}
	// 补出来的和别的一样能起名、能归到别的视频下面，重启以后还在
	if err := vs.SetName(list[2].Group, "番外"); err != nil {
		t.Fatal(err)
	}
	if err := vs.Move("a", list[0].Group); err != nil {
		t.Fatal(err)
	}
	vs = openVersions(t, vs.path)
	vs.Adopt(refs)
	list = vs.Listing([]*VideoInfo{b}, anns("a", "c"), true)
	if got := show(list); got != "a:v01不在 b:v02 c:v03不在" || list[2].Title != "番外" {
		t.Fatalf("重启以后：%s %+v", got, list[2])
	}
}

// 没扫描完时：查好的先列出来，没看到的不当成不在了，不判断谁顶替谁、谁像谁的新版本；扫描完以后和一次扫描完的结果一样。
func TestUpdateWhileScanning(t *testing.T) {
	kept := &VideoInfo{FP: "有批注", Name: "片头.mp4", ModTime: 1}
	moved := &VideoInfo{FP: "挪走的", Name: "EP01.mp4", ModTime: 2}
	gone := &VideoInfo{FP: "被盖掉的", Name: "EP02.mp4", ModTime: 3}
	ann := anns("有批注")
	files := []*VideoInfo{ // 新的在前：先查到新版本，后查到旧版本
		{FP: "花絮二", Name: "花絮_v2.mp4", ModTime: 20},
		{FP: "新EP01", Name: "EP01.mp4", ModTime: 11},
		{FP: "花絮一", Name: "花絮_v1.mp4", ModTime: 10},
		{FP: "新EP02", Name: "EP02.mp4", ModTime: 12},
		{FP: "挪走的", Name: "EP01.mp4", Dir: "旧的", ModTime: 2},
		{FP: "新片头", Name: "片头.mp4", ModTime: 13},
	}
	start := func() *Versions {
		vs := newVersions(t)
		vs.Update([]*VideoInfo{kept, moved, gone}, ann, true)
		return vs
	}
	vs := start()
	for i := 1; i <= len(files); i++ {
		vs.Update(files[:i], ann, false)
		for _, e := range vs.Listing(files[:i], ann, false) {
			if e.Missing || e.Suggest != "" {
				t.Errorf("没扫描完时不该说谁不在了、谁像谁：%s", show([]*VideoEntry{e}))
			}
		}
		if i == 3 {
			vs = openVersions(t, vs.path) // 扫描到一半退出程序
		}
	}
	// 新EP01 原来的位置上那个文件已经在别处找到了，可以先列；另外两个占着旧文件的位置，旧的去哪了还不知道
	if got := show(vs.Listing(files, ann, false)); got != "挪走的:v01 花絮二:v02 花絮一:v01 新EP01:v01" {
		t.Errorf("查好的应该先列出来，占着旧文件位置的等扫描完再说：%s", got)
	}
	sorted := func(vs *Versions) string {
		vs.Update(files, ann, true)
		out := strings.Fields(show(vs.Listing(files, ann, true)))
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	want := "挪走的:v01 新EP01:v01像EP01.mp4 新EP02:v01 新片头:v01像片头.mp4 有批注:v01不在 花絮一:v01 花絮二:v02像花絮_v1.mp4"
	if once := sorted(start()); once != want {
		t.Errorf("一次扫描完：\n%s\n应该是\n%s", once, want)
	}
	if got := sorted(vs); got != want {
		t.Errorf("分几次扫描完：\n%s\n应该是\n%s", got, want)
	}
	if got := sorted(vs); got != want {
		t.Errorf("再扫描一次不应该变：\n%s", got)
	}
}

// 归组不能两两比较：一次放进几千个文件时，网页要等着它。
func TestUpdateManyFiles(t *testing.T) {
	const n = 6000
	var videos []*VideoInfo
	for i := range n {
		videos = append(videos, &VideoInfo{FP: fmt.Sprintf("%032x", i), Name: fmt.Sprintf("音效 片段%d_v%d.wav", i/2, i%2+1), ModTime: int64(i)})
	}
	vs := newVersions(t)
	begin := time.Now()
	if err := vs.Update(videos, nil, true); err != nil {
		t.Fatal(err)
	}
	list := vs.Listing(videos, nil, true)
	if d := time.Since(begin); d > 10*time.Second { // 平时不到 0.1 秒，两两比较的话要半分钟以上
		t.Errorf("%d 个文件归组用了 %v", n, d)
	}
	hints := 0
	for _, e := range list {
		if e.Suggest != "" {
			hints++
		}
	}
	if len(list) != n || hints != n/2 {
		t.Errorf("列出 %d 个，提示新版本 %d 个", len(list), hints)
	}
}

// “共 N 个版本”只数列出来的：文件删了、又没有批注的不算。版本号不变。
func TestVersionCount(t *testing.T) {
	vs := newVersions(t)
	a, b, c := &VideoInfo{FP: "a", Name: "x_v1.mp4", ModTime: 1}, &VideoInfo{FP: "b", Name: "x_v2.mp4", ModTime: 2}, &VideoInfo{FP: "c", Name: "x_v3.mp4", ModTime: 3}
	vs.Update([]*VideoInfo{a, b, c}, nil, true)
	for _, fp := range []string{"b", "c"} { // 一次放进三个版本：第二个归过去以后，第三个还要接着问
		if err := vs.Answer(fp, true); err != nil {
			t.Fatalf("%s：%v", fp, err)
		}
	}
	if list := vs.Listing([]*VideoInfo{a, b, c}, nil, true); len(list) != 3 || list[0].Versions != 3 {
		t.Fatalf("三个版本都在：%s", show(list))
	}
	list := vs.Listing([]*VideoInfo{c}, anns("b"), true)
	if got := show(list); got != "b:v02不在 c:v03" || list[1].Versions != 2 {
		t.Fatalf("应该写共 2 个版本：%s，共 %d 个", got, list[1].Versions)
	}
}

// 全角空格、Mac 上按 Option+空格打出来的空格，和普通空格一样算。网页里也是这样认的。
func TestVersionNameBlanks(t *testing.T) {
	for _, blank := range []string{" ", "\u3000", "\u00a0", "\u2003", "\ufeff"} {
		name := "花絮" + blank + "v02.mp4"
		if n := FileVersion(name); n != 2 {
			t.Errorf("%q 的版本号是 %d", name, n)
		}
		if n := FileVersion("花絮 v" + blank + "3.mp4"); n != 3 {
			t.Errorf("v 和数字之间是 %q：%d", blank, n)
		}
		if baseKey(name) != baseKey("花絮.mp4") {
			t.Errorf("%q 应该和 花絮.mp4 是同一个片子", name)
		}
		if got := WithVersion("花絮"+blank+"v02", 5); got != "花絮"+blank+"v05" {
			t.Errorf("改正以后是 %q", got)
		}
	}
	if FileVersion("花絮V02.mp4") != 0 {
		t.Error("前面没有分隔符的不算版本号")
	}
}

// 存不进硬盘时：用户的改动要报错，并且当成没改过；扫描到的新文件照样列出来，能写了再存。
func TestVersionsSaveFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件夹权限模拟写不进去")
	}
	dir := t.TempDir()
	vs := openVersions(t, filepath.Join(dir, "versions.json"))
	a := &VideoInfo{FP: "a", Name: "x_v1.mp4", ModTime: 1}
	b := &VideoInfo{FP: "b", Name: "x_v2.mp4", ModTime: 2}
	c := &VideoInfo{FP: "c", Name: "y.mp4", ModTime: 3}
	files := []*VideoInfo{a, b, c}
	vs.Update(files[:2], nil, true)
	before := vs.Listing(files[:2], nil, true)

	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	for name, do := range map[string]func() error{
		"起名":      func() error { return vs.SetName(before[0].Group, "新名字") },
		"归版本":     func() error { return vs.Move("b", before[0].Group) },
		"回答新版本":   func() error { return vs.Answer("b", true) },
		"回答不是新版本": func() error { return vs.Answer("b", false) },
	} {
		if err := do(); !errors.Is(err, os.ErrPermission) {
			t.Errorf("%s没存成应该报错：%v", name, err)
		}
	}
	if after := vs.Listing(files[:2], nil, true); after[0].Title != "" || show(after) != show(before) {
		t.Errorf("没存成的应该当成没改过：%s", show(after))
	}
	for range 2 {
		if err := vs.Update(files, nil, true); err == nil {
			t.Error("扫描到的没存成，应该返回错误")
		}
	}
	if n := len(vs.Listing(files, nil, true)); n != 3 {
		t.Errorf("没存成也要照样列出来：%d", n)
	}
	os.Chmod(dir, 0o755)
	if err := vs.Update(files, nil, true); err != nil {
		t.Fatal(err)
	}
	if n := len(openVersions(t, vs.path).Listing(files, nil, true)); n != 3 {
		t.Errorf("能写了以后，下一次扫描应该把上次的存进去：%d", n)
	}
}

// versions.json 坏了：用上一份，或者从头开始，都要告诉用户；读不出来时不能当成空的，更不能盖掉。
func TestVersionsDamaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "versions.json")
	vs := openVersions(t, path)
	a := &VideoInfo{FP: "a", Name: "x.mp4", ModTime: 1}
	vs.Update([]*VideoInfo{a}, nil, true)
	group := vs.Listing([]*VideoInfo{a}, nil, true)[0].Group
	vs.SetName(group, "第一集")
	vs.SetName(group, "第一集 定剪")
	title := func(vs *Versions) string {
		vs.Update([]*VideoInfo{a}, nil, true)
		return vs.Listing([]*VideoInfo{a}, nil, true)[0].Title
	}
	vs = openVersions(t, path)
	if got := title(vs); got != "第一集 定剪" || vs.Notice() != "" {
		t.Fatalf("好好的不该有提示：%q %q", got, vs.Notice())
	}

	os.WriteFile(path, make([]byte, 300), 0o644) // 断电后常见的样子
	vs = openVersions(t, path)
	if got := title(vs); got != "第一集" || vs.Notice() == "" {
		t.Fatalf("应该用上一份，并且告诉用户：%q %q", got, vs.Notice())
	}
	if vs = openVersions(t, path); vs.Notice() != "" {
		t.Error("已经修好了，下次打开不该再提示")
	}

	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(path, 0)
		if vs, err := LoadVersions(path); err == nil || vs != nil {
			t.Error("读不出来应该返回错误")
		} else if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "permission") {
			t.Errorf("要给用户看，不能带英文和路径：%v", err)
		}
		os.Chmod(path, 0o644)
		if got := title(openVersions(t, path)); got != "第一集" {
			t.Errorf("能读了以后应该还是原来的：%q", got)
		}
	}

	os.WriteFile(path, []byte(`{"groups":[`), 0o644)
	os.Remove(path + ".bak")
	vs = openVersions(t, path)
	if got := title(vs); got != "" || !strings.Contains(vs.Notice(), "重新开始") {
		t.Fatalf("没有上一份时从头开始，并且告诉用户：%q %q", got, vs.Notice())
	}
}

// 文件里有空项不能让程序崩溃。
func TestVersionsNullItems(t *testing.T) {
	path := filepath.Join(t.TempDir(), "versions.json")
	os.WriteFile(path, []byte(`{"groups":[null,{"id":"g","versions":[null,{"fp":"a","name":"x.mp4","modTime":1}]}],"suggest":null}`), 0o644)
	vs := openVersions(t, path)
	a := &VideoInfo{FP: "a", Name: "x.mp4", ModTime: 1}
	vs.Update([]*VideoInfo{a}, nil, true)
	if got := show(vs.Listing([]*VideoInfo{a}, nil, true)); got != "a:v01" {
		t.Fatal(got)
	}
	data, _ := json.Marshal(vs.cur)
	if strings.Contains(string(data), "unasked") {
		t.Errorf("平时不该存还没问过的：%s", data)
	}
}

// 网页读列表、用户改名、后台扫描同时进行：不互相踩，改过的不丢。
func TestVersionsConcurrent(t *testing.T) {
	vs := newVersions(t)
	var videos []*VideoInfo
	for i := range 40 {
		videos = append(videos, &VideoInfo{FP: fmt.Sprint("旧", i), Name: fmt.Sprintf("镜头%d.mp4", i), ModTime: int64(i + 1)})
	}
	vs.Update(videos, nil, true)
	groups := vs.Listing(videos, nil, true)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { // 后台扫描：文件一个个被覆盖
		for i, v := range videos {
			now := slices.Clone(videos)
			now[i] = &VideoInfo{FP: fmt.Sprint("新", i), Name: v.Name, ModTime: 1000}
			videos = now
			if err := vs.Update(now, anns("旧1"), true); err != nil {
				t.Error(err)
			}
		}
		close(stop)
	})
	wg.Go(func() {
		for i, g := range groups {
			if err := vs.SetName(g.Group, fmt.Sprint("名称", i)); err != nil {
				t.Error(err)
			}
		}
	})
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					vs.Listing(nil, anns("旧1"), true)
					vs.Members(groups[0].Group)
					vs.VersionOf("旧3")
				}
			}
		})
	}
	wg.Wait()
	list := openVersions(t, vs.path).Listing(videos, anns("旧1"), true)
	if len(list) != 41 {
		t.Fatalf("40 个新的，加上有批注的一个旧的：%d", len(list))
	}
	for _, e := range list { // 旧1 有批注，盖掉它的新1 自己一个组，等着问是不是新版本
		if asked := e.Suggest != ""; asked != (e.FP == "新1") || strings.HasPrefix(e.Title, "名称") == asked {
			t.Errorf("%s 的名称丢了：%q，提示 %q", e.FP, e.Title, e.Suggest)
		}
	}
}
