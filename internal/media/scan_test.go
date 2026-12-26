package media

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// scanAll 一片一片查，直到查完，返回最后的进度。
func scanAll(t *testing.T, l *VideoLib, dir string) Progress {
	t.Helper()
	for {
		p, err := l.Scan(dir, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if p.Complete() {
			return p
		}
	}
}

// put 写一个文件，age 是多久以前改的（负的是将来）。
func put(t *testing.T, dir, rel, content string, age time.Duration) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	mt := time.Now().Add(-age)
	os.Chtimes(p, mt, mt)
	return p
}

func names(l *VideoLib) string {
	var out []string
	for _, v := range l.List() {
		out = append(out, v.Name)
	}
	return strings.Join(out, " ")
}

func needPermissions(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件权限模拟读不了")
	}
}

// 一片只花一点时间，至少查一个，新的先查；查好的马上列出来，没查完时说得出查到哪了。
func TestScanInSlices(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 3; i++ {
		put(t, dir, fmt.Sprintf("%d.mp4", i), fmt.Sprint("内容", i), time.Duration(i)*time.Hour)
	}
	l := NewVideoLib("")
	for i, want := range []string{"1.mp4", "1.mp4 2.mp4", "1.mp4 2.mp4 3.mp4"} {
		p, err := l.Scan(dir, 0)
		if err != nil || p.Done != i+1 || p.Total != 3 || p.Complete() != (i == 2) || p.Unsure || names(l) != want {
			t.Fatalf("第 %d 片：%+v %v，列出来 %s", i+1, p, err, names(l))
		}
	}
	if _, p := l.Look(); !p.Complete() {
		t.Errorf("查完了：%+v", p)
	}

	// 又放进来几个新的：原来的都还在，边查边多，不影响判断谁不在了
	put(t, dir, "4.mp4", "内容4", time.Hour)
	put(t, dir, "5.mp4", "内容5", time.Hour)
	if p, _ := l.Scan(dir, 0); p.Complete() || p.Unsure || p.Done != 4 || p.Total != 5 {
		t.Errorf("多了两个新的，先查一个：%+v", p)
	}
	scanAll(t, l, dir)

	// 整个文件夹改了名，要重新认一遍：没认完时，看不到的不能说是没了
	for i := 1; i <= 5; i++ {
		os.Rename(filepath.Join(dir, fmt.Sprintf("%d.mp4", i)), filepath.Join(dir, fmt.Sprintf("新%d.mp4", i)))
	}
	for i := range 5 {
		if p, _ := l.Scan(dir, 0); p.Unsure == (i == 4) || p.Complete() != (i == 4) {
			t.Fatalf("改名以后第 %d 片：%+v", i+1, p)
		}
	}
}

// 查到一半，还没轮到的文件夹改了名：要再走一遍，不能说里面的都没了，也不能一直走下去。
func TestScanRenameHalfway(t *testing.T) {
	dir := t.TempDir()
	for i := range 5 {
		put(t, dir, fmt.Sprintf("第一季/%d.mp4", i), fmt.Sprint("内容", i), time.Hour)
	}
	l := NewVideoLib("")
	scanAll(t, l, dir)
	before := names(l)

	// 没有记录，重新查。正在读第一个（时间最新）的时候，后面几个所在的文件夹改了名
	l.known = map[string]*checked{}
	big := put(t, dir, "混音.wav", "声音", 2*time.Minute)
	f, err := os.OpenFile(big, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(1 << 30)
	f.Close()
	mt := time.Now().Add(-2 * time.Minute)
	os.Chtimes(big, mt, mt)
	time.AfterFunc(30*time.Millisecond, func() { os.Rename(filepath.Join(dir, "第一季"), filepath.Join(dir, "第1季")) })
	p, err := l.Scan(dir, time.Minute)
	if err != nil || p.Complete() || !p.Unsure || !p.Moved {
		t.Fatalf("改了名的还没看到，不能算查完：%+v %v", p, err)
	}
	if p, err = l.Scan(dir, time.Minute); err != nil || !p.Complete() || p.Unsure || names(l) != before+" 混音.wav" {
		t.Errorf("再走一遍就都有了：%+v %v，列出来 %s", p, err, names(l))
	}

	// 真的删掉了的，再走一遍也就完了
	l.known = map[string]*checked{}
	time.AfterFunc(30*time.Millisecond, func() { os.RemoveAll(filepath.Join(dir, "第1季")) })
	if p, _ = l.Scan(dir, time.Minute); p.Complete() {
		t.Errorf("刚删掉的，要再走一遍才知道：%+v", p)
	}
	if p, _ = l.Scan(dir, time.Minute); !p.Complete() || p.Unsure || names(l) != "混音.wav" {
		t.Errorf("删掉了的：%+v，列出来 %s", p, names(l))
	}

	// 有的名字列得出来却怎么都找不到，上次已经为它多走过一遍的，不能没完没了
	put(t, dir, "第三季/1.mp4", "新的", time.Hour)
	l.known, l.gone = map[string]*checked{}, map[string]bool{"第三季/1.mp4": true}
	time.AfterFunc(30*time.Millisecond, func() { os.RemoveAll(filepath.Join(dir, "第三季")) })
	if p, _ = l.Scan(dir, time.Minute); !p.Complete() {
		t.Errorf("上次就找不到的，不用再走：%+v", p)
	}
}

// 查过的记在硬盘上：下次打开程序，没变的不用再读，变了的才读。
func TestScanRemembers(t *testing.T) {
	needPermissions(t)
	dir, cache := t.TempDir(), filepath.Join(t.TempDir(), "media.json")
	a := put(t, dir, "分享/EP01.mp4", "一", time.Hour)
	b := put(t, dir, "分享/EP02.mp4", "二", time.Hour)
	l := NewVideoLib(cache)
	scanAll(t, l, dir)
	old := l.List()
	for _, p := range []string{a, b} { // 不让读：要是还去读，就列不出来
		os.Chmod(p, 0)
		defer os.Chmod(p, 0o644)
	}
	l = NewVideoLib(cache)
	if scanAll(t, l, dir); !reflect.DeepEqual(l.List(), old) {
		t.Fatalf("应该和上次的一样：%s", names(l))
	}
	if v := l.List()[0]; v.Path() != a || v.Dir != "分享" {
		t.Errorf("位置也要对：%s %s", v.Path(), v.Dir)
	}

	// 整个文件夹挪了地方：位置跟着变，内容不用再读
	moved := filepath.Join(t.TempDir(), "挪过来的")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	a, b = filepath.Join(moved, "分享", "EP01.mp4"), filepath.Join(moved, "分享", "EP02.mp4")
	l = NewVideoLib(cache)
	if scanAll(t, l, moved); names(l) != "EP01.mp4 EP02.mp4" || l.List()[0].Path() != a {
		t.Errorf("挪了地方：%s", names(l))
	}

	// 换了内容的要重新读
	os.Chmod(a, 0o644)
	put(t, moved, "分享/EP01.mp4", "一改", time.Hour)
	l = NewVideoLib(cache)
	if scanAll(t, l, moved); names(l) != "EP01.mp4 EP02.mp4" || l.List()[0].FP == old[0].FP {
		t.Errorf("换了内容，指纹应该变：%s", names(l))
	}
	// 记录坏了、是别的版本写的，就当没有，重新查
	os.Chmod(b, 0o644)
	for _, bad := range []string{"", "\x00\x00\x00", `{"ver":0,"files":{"分享/EP02.mp4":{"fp":"00000000000000000000000000000000"}}}`, `{"ver":1,"files":{"x.mp4":null}}`} {
		os.WriteFile(cache, []byte(bad), 0o644)
		l = NewVideoLib(cache)
		if scanAll(t, l, moved); names(l) != "EP01.mp4 EP02.mp4" || l.List()[1].FP != old[1].FP {
			t.Errorf("记录是 %q 时应该重新查：%s", bad, names(l))
		}
	}
}

// 正在导出、拷贝的文件要等写完：大小和修改时间一段时间没变才算。修改时间在将来的也一样，不用等到那个时候。
func TestScanWaitsForFinishedFiles(t *testing.T) {
	old := settleTime
	settleTime = 60 * time.Millisecond
	defer func() { settleTime = old }()
	dir := t.TempDir()
	put(t, dir, "旧文件.mp4", "旧", 2*time.Hour)
	put(t, dir, "刚写完.mp4", "刚写完", 20*time.Second)
	put(t, dir, "时间偏快.mp4", "从别的时区来", -8*time.Hour)
	put(t, dir, "空文件.mp4", "", 2*time.Hour)
	l := NewVideoLib("")
	if scanAll(t, l, dir); names(l) != "旧文件.mp4" {
		t.Fatalf("第一次扫描：%s", names(l))
	}
	put(t, dir, "刚写完.mp4", "刚写完了吗，还在写", 20*time.Second)
	time.Sleep(settleTime + 10*time.Millisecond)
	if scanAll(t, l, dir); names(l) != "旧文件.mp4 时间偏快.mp4" {
		t.Fatalf("还在变的要接着等，没变的应该列出来：%s", names(l))
	}
	time.Sleep(settleTime + 10*time.Millisecond)
	// 这一片只轮得到一个，下一片还要认得出另一个也写完了
	put(t, dir, "备份好的.mp4", "备份好的", 0)
	l.Written(filepath.Join(dir, "备份好的.mp4"))
	if p, _ := l.Scan(dir, 0); p.Complete() || p.Total != 4 {
		t.Fatalf("应该还剩一个没查：%+v", p)
	}
	if scanAll(t, l, dir); names(l) != "刚写完.mp4 备份好的.mp4 旧文件.mp4 时间偏快.mp4" {
		t.Fatalf("都写完了：%s", names(l))
	}
}

// 没列出来的要说得出为什么：序列帧、放不了的格式、读不了的文件夹。“备份”里的是同事的，不算。
func TestScanSkipped(t *testing.T) {
	needPermissions(t)
	dir := t.TempDir()
	put(t, dir, "分享/片子.mp4", "片子", time.Hour)
	for i := 1; i <= 40; i++ {
		put(t, dir, fmt.Sprintf("分享/渲染/f_%04d.png", i), fmt.Sprint(i), time.Hour)
		put(t, dir, fmt.Sprintf("分享/封面/EP%02d.png", i), fmt.Sprint("封面", i), time.Hour) // 每集一张，照常列出
		put(t, dir, fmt.Sprintf("备份/小王/f_%04d.png", i), fmt.Sprint("王", i), time.Hour)
	}
	for _, n := range []string{"a.mkv", "b.AVI", "c.mxf", "d.webm"} {
		put(t, dir, "分享/"+n, n, time.Hour)
	}
	put(t, dir, "备份/小王/他的.mkv", "x", time.Hour)
	private := filepath.Dir(put(t, dir, "分享/拷来的/私有/看不到.mp4", "x", time.Hour))
	os.Chmod(private, 0)
	defer os.Chmod(private, 0o755)
	l := NewVideoLib("")
	p := scanAll(t, l, dir)
	want := Skipped{Seq: 40, Unsupported: &Names{4, []string{"a.mkv", "b.AVI", "c.mxf"}}, Folders: &Names{1, []string{"分享/拷来的/私有"}}}
	if !reflect.DeepEqual(p.Skipped, want) {
		t.Errorf("没列出来的：%+v %+v %+v", p.Skipped, p.Skipped.Unsupported, p.Skipped.Folders)
	}
	if n := len(l.List()); n != 41 {
		t.Errorf("片子和 40 张封面都应该列出来：%d", n)
	}
	os.Chmod(private, 0o755)
	if p := scanAll(t, l, dir); p.Skipped.Folders != nil || len(l.List()) != 42 {
		t.Errorf("放开权限以后应该列出来：%+v %d", p.Skipped, len(l.List()))
	}
}

// 共享文件夹不见了、读不了时说出来，不能当成里面的文件都被删了。
func TestScanWithoutFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "共享")
	put(t, dir, "片子.mp4", "片子", time.Hour)
	l := NewVideoLib("")
	scanAll(t, l, dir)
	os.Rename(dir, dir+"-改名了")
	if _, err := l.Scan(dir, time.Minute); !os.IsNotExist(err) || names(l) != "片子.mp4" {
		t.Errorf("不见了：%v %s", err, names(l))
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	os.Rename(dir+"-改名了", dir)
	os.Chmod(dir, 0)
	defer os.Chmod(dir, 0o755)
	if _, err := l.Scan(dir, time.Minute); !os.IsPermission(err) || names(l) != "片子.mp4" {
		t.Errorf("读不了：%v %s", err, names(l))
	}
}

// 读不了的文件不耽误别的，也不会每次扫描都写一行日志；能读了就列出来。
func TestScanUnreadableFile(t *testing.T) {
	needPermissions(t)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	put(t, dir, "好的.mp4", "好的", time.Hour)
	bad := put(t, dir, "坏的.mp4", "坏的", time.Hour)
	os.Chmod(bad, 0)
	l := NewVideoLib("")
	for range 5 {
		if p := scanAll(t, l, dir); !p.Complete() || names(l) != "好的.mp4" {
			t.Fatalf("应该算查完了：%+v %s", p, names(l))
		}
	}
	again := func() { // 过了一分钟
		for k, g := range l.failed {
			g.since = g.since.Add(-readRetry)
			l.failed[k] = g
		}
	}
	again()
	scanAll(t, l, dir)
	if n := strings.Count(logs.String(), "读不了"); n != 1 {
		t.Errorf("应该只写一行日志，写了 %d 行：%s", n, logs.String())
	}
	os.Chmod(bad, 0o644)
	again()
	if scanAll(t, l, dir); names(l) != "坏的.mp4 好的.mp4" {
		t.Errorf("能读了：%s", names(l))
	}
}

// 音频、图片整个读：长度不变、只换了中间一小段的 WAV，要认得出是新的。视频只看三段，几十 GB 的也很快。
func TestFingerprintKinds(t *testing.T) {
	dir := t.TempDir()
	const size = 20 << 20
	write := func(name string, at byte) string {
		data := make([]byte, size)
		data[6<<20] = at // 不在开头、中间、结尾那三段里
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fp := func(p, kind string) string {
		s, err := Fingerprint(p, kind, size)
		if err != nil || !ValidFP(s) {
			t.Fatal(s, err)
		}
		return s
	}
	a, b := write("a", 0), write("b", 1)
	for _, kind := range []string{KindAudio, KindImage} {
		if fp(a, kind) == fp(b, kind) {
			t.Errorf("%s：中间改了，指纹应该不一样", kind)
		}
	}
	if fp(a, KindVideo) != fp(b, KindVideo) {
		t.Error("视频只取三段，前提不成立")
	}
}
