package library

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func pngOf(c color.Color, w, h int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		m.Set(i%w, i/w, c)
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.Bytes()
}

func stage(t *testing.T, f *Files, b []byte, name, kind string) File {
	t.Helper()
	x, err := f.Stage(bytes.NewReader(b), name, kind, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func tree(root string) string {
	var out []string
	filepath.WalkDir(filepath.Join(root, SavedDir), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(filepath.Join(root, SavedDir), p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return strings.Join(out, "\n")
}

func TestOriginalsAreSavedByName(t *testing.T) {
	p := team(t, "莫")[0]
	root := t.TempDir()
	f, err := OpenFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	red, blue, green := pngOf(color.RGBA{200, 0, 0, 255}, 900, 1200), pngOf(color.RGBA{0, 0, 200, 255}, 60, 80), pngOf(color.RGBA{0, 200, 0, 255}, 60, 80)
	head, mood := stage(t, f, red, "a.png", "image/"), stage(t, f, blue, "b.png", "image/")
	if head.W != 900 || head.H != 1200 || !f.HasThumb(head.Thumb) {
		t.Fatalf("%+v", head)
	}
	tb, _ := os.ReadFile(f.ThumbPath(head.Thumb))
	if c, _, _ := image.DecodeConfig(bytes.NewReader(tb)); c.Width != 720 || c.Height != 960 {
		t.Errorf("小图 %d×%d", c.Width, c.Height)
	}
	wav := append([]byte("RIFF1234WAVEfmt "), make([]byte, 40)...)
	voice := stage(t, f, wav, "试音.wav", "audio/")
	a, one := p.create(t, "林:晚", map[string][]File{"headFront": {head}, "mood": {mood, head}})
	d := p.lib.State().Assets[a].AssetData
	d.Voices = []File{voice}
	two := NewLookID(p.ID)
	p.do(t, Change{Kind: KindAsset, Key: a, Data: d}, Change{Kind: KindLook, Key: two, Data: LookData{Asset: a, Name: "造型 1", Files: map[string][]File{"headFront": {head}}, Owner: p.ID}})
	clips := func(name, want string) { // 网页上写的和本机的一样
		t.Helper()
		x := *p.lib.State().Assets[a]
		x.Name = name
		x.Voices = append(slices.Clone(x.Voices), File{Hash: "还没存", Mime: "audio/mpeg"})
		if got := strings.Join(f.VoiceNames(&x), " "); got != want {
			t.Errorf("%s：%s", name, got)
		}
	}
	clips("林:晚", "林_晚_VOICE.wav 林_晚_VOICE2.mp3")
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	want := "角色/林_晚/声线试听/林_晚_VOICE.wav\n角色/林_晚/造型 1 (2)/林_晚_造型 1 (2)_HEAD.png\n角色/林_晚/造型 1/林_晚_造型 1_HEAD.png\n角色/林_晚/造型 1/林_晚_造型 1_PIC1.png\n角色/林_晚/造型 1/林_晚_造型 1_PIC2.png"
	if got := tree(root); got != want {
		t.Fatalf("放成了：\n%s", got)
	}
	clips("改过名", "林_晚_VOICE.wav 林_晚_VOICE2.mp3") // 存好的文件不跟着改名
	if left, _ := os.ReadDir(f.meta(stageDir)); len(left) != 0 || len(f.Missing(p.lib.State(), a, nil)) != 0 {
		t.Errorf("暂存里还剩 %d 个，缺 %d 个", len(left), len(f.Missing(p.lib.State(), a, nil)))
	}

	// 改名后文件夹不变；换下的图不留；重新打开还认得
	x := stage(t, f, green, "c.png", "image/")
	d.Name = "改了名"
	ld := p.lib.State().Looks[one].LookData
	ld.Files = map[string][]File{"headFront": {head}, "mood": {x}}
	p.do(t, Change{Kind: KindAsset, Key: a, Data: d}, Change{Kind: KindLook, Key: one, Data: ld})
	if f, err = OpenFiles(root); err != nil {
		t.Fatal(err)
	}
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	got := tree(root)
	if got != "角色/林_晚/声线试听/林_晚_VOICE.wav\n角色/林_晚/造型 1 (2)/林_晚_造型 1 (2)_HEAD.png\n角色/林_晚/造型 1/林_晚_造型 1_HEAD.png\n角色/林_晚/造型 1/林_晚_造型 1_PIC1.png" {
		t.Errorf("放成了：\n%s", got)
	}
	if _, ok := f.Path(mood.Hash); ok {
		t.Error("换下来的图不该还在")
	}
	if left, _ := os.ReadDir(f.meta(stageDir)); len(left) != 0 {
		t.Errorf("暂存里还剩 %d 个", len(left))
	}

	// 用户改过的不当成原图，也不盖掉
	at := f.abs("角色/林_晚/造型 1/林_晚_造型 1_PIC1.png")
	os.WriteFile(at, []byte("我改过"), 0o644)
	if _, ok := f.Path(x.Hash); ok || len(f.Missing(p.lib.State(), a, nil)) != 1 {
		t.Error("改过的不能当成原图")
	}
	os.WriteFile(f.PartPath(x.Hash), green, 0o644)
	if err := f.PutPart(x.Hash); err != nil {
		t.Fatal(err)
	}
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(at); string(b) != "我改过" || len(f.Missing(p.lib.State(), a, nil)) != 0 {
		t.Errorf("用户改过的被盖掉了，或者没有重新放好：%s\n%s", b, tree(root))
	}

	before := tree(root)
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil || tree(root) != before {
		t.Errorf("没有变化时不该再放一份：%v\n%s", err, tree(root))
	}

	// 清理本机：用户自己放的、改过的文件留着
	mine := f.abs("角色/林_晚/我的笔记.txt")
	os.WriteFile(mine, []byte("x"), 0o644)
	if err := f.Drop(p.lib.State(), a, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if got := tree(root); got != "角色/林_晚/我的笔记.txt\n角色/林_晚/造型 1/林_晚_造型 1_PIC1.png" {
		t.Errorf("清理后剩下：\n%s", got)
	}
	if f.Folder(a) != "" || len(f.Missing(p.lib.State(), a, nil)) != 3 {
		t.Error("清理后不该还算存着")
	}
}

// 造型改名、图换了图位：文件夹不变，不多出旧图。索引坏了：按内容认回来。
func TestFilesFollowEditsWithoutCopies(t *testing.T) {
	p := team(t, "莫")[0]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	red, blue := stage(t, f, pngOf(color.RGBA{200, 0, 0, 255}, 30, 40), "a.png", "image/"), stage(t, f, pngOf(color.RGBA{0, 0, 200, 255}, 30, 40), "b.png", "image/")
	a, l := p.create(t, "林晚", map[string][]File{"headFront": {red}, "mood": {blue}})
	place := func() string {
		t.Helper()
		if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
			t.Fatal(err)
		}
		return tree(root)
	}
	first := place()
	d := p.lib.State().Looks[l].LookData
	d.Name = "改了名"
	p.do(t, Change{Kind: KindLook, Key: l, Data: d})
	if got := place(); got != first {
		t.Errorf("改名：\n%s", got)
	}
	d.Files = map[string][]File{"headFront": {red}, "bodyFront": {blue}}
	p.do(t, Change{Kind: KindLook, Key: l, Data: d})
	if got := place(); got != "角色/林晚/造型 1/林晚_造型 1_BODY.png\n角色/林晚/造型 1/林晚_造型 1_HEAD.png" {
		t.Errorf("换图位：\n%s", got)
	}
	// 两张对换：都还在，内容跟着图位走
	swap := func(files map[string][]File) {
		d.Files = files
		p.do(t, Change{Kind: KindLook, Key: l, Data: d})
		place()
		for key, name := range map[string]string{"headFront": "林晚_造型 1_HEAD", "bodyFront": "林晚_造型 1_BODY"} {
			if got, _ := hashFile(f.abs("角色/林晚/造型 1/" + name + ".png")); got != files[key][0].Hash {
				t.Errorf("%s 的内容不对", name)
			}
		}
	}
	swap(map[string][]File{"headFront": {blue}, "bodyFront": {red}})
	swap(map[string][]File{"headFront": {red}, "bodyFront": {blue}})
	// 换了图、新图还没收到：旧的先留着，收到以后才换
	data := pngOf(color.RGBA{0, 99, 0, 255}, 30, 40)
	other, _ := OpenFiles(t.TempDir())
	green := stage(t, other, data, "c.png", "image/")
	d.Files = map[string][]File{"headFront": {green}, "bodyFront": {blue}}
	p.do(t, Change{Kind: KindLook, Key: l, Data: d})
	place()
	at := f.abs("角色/林晚/造型 1/林晚_造型 1_HEAD.png")
	if got, _ := hashFile(at); got != red.Hash {
		t.Error("新图还没来，旧的不能先删")
	}
	os.WriteFile(f.PartPath(green.Hash), data, 0o644)
	if err := f.PutPart(green.Hash); err != nil {
		t.Fatal(err)
	}
	var gone []string
	if err := f.Place(p.lib.State(), a, nil, func(path string) error { gone = append(gone, filepath.Base(path)); return os.Remove(path) }); err != nil {
		t.Fatal(err)
	}
	if got, _ := hashFile(at); got != green.Hash || !slices.Equal(gone, []string{"林晚_造型 1_HEAD.png"}) {
		t.Errorf("新图来了要换上，旧的只移走那一张：%v", gone)
	}
	mine := f.abs("角色/林晚/造型 1/我的.txt")
	os.WriteFile(mine, []byte("x"), 0o644)
	before := tree(root)
	for _, damage := range []func(){func() { os.Remove(f.meta(indexName)); os.Remove(f.meta(indexName + ".bak")) }, func() {
		os.WriteFile(f.meta(indexName), []byte("坏"), 0o644)
		os.WriteFile(f.meta(indexName+".bak"), []byte("坏"), 0o644)
	}} {
		damage()
		var err error
		if f, err = OpenFiles(root); err != nil {
			t.Fatal(err)
		}
		if err := f.Rebuild(p.lib.State()); err != nil {
			t.Fatal(err)
		}
		if len(f.Missing(p.lib.State(), a, nil)) != 0 || place() != before {
			t.Errorf("索引坏了以后没有认回来：\n%s", tree(root))
		}
	}
}

// 提交以后马上关机，隔几天才打开：还没放好的原图不能当成过期的删掉。
func TestCommittedFilesSurviveSweep(t *testing.T) {
	p := team(t, "莫")[0]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	used, dropped := stage(t, f, pngOf(color.White, 10, 10), "a.png", "image/"), stage(t, f, pngOf(color.Black, 10, 10), "b.png", "image/")
	a, _ := p.create(t, "林晚", map[string][]File{"mood": {used}})
	old := time.Now().Add(-72 * time.Hour)
	for _, x := range []File{used, dropped} {
		os.Chtimes(f.staged(x.Hash), old, old)
	}
	f, _ = OpenFiles(root)
	f.Sweep(map[string]bool{used.Hash: true})
	if _, ok := f.Path(dropped.Hash); ok {
		t.Error("没有提交的要清掉")
	}
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil || len(f.Missing(p.lib.State(), a, nil)) != 0 {
		t.Errorf("原图丢了：%v", err)
	}
}

func TestStageRefusesWrongFiles(t *testing.T) {
	f, err := OpenFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		data, kind, want string
	}{{"<svg onload=alert(1)>", "image/", "不是支持的图片"}, {"abc", "audio/", "不是支持的音频"}, {"", "image/", "空的"}, {strings.Repeat("x", 1<<20+1), "image/", "超过 1 MB"}} {
		if _, err := f.Stage(strings.NewReader(c.data), "x", c.kind, 1<<20); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s：%v", c.want, err)
		}
	}
	if left, _ := os.ReadDir(f.meta(stageDir)); len(left) != 0 {
		t.Errorf("没收下的要删掉，还剩 %d 个", len(left))
	}
	if f.PutThumb(strings.Repeat("a", 64), []byte("x")) == nil {
		t.Error("内容对不上的小图不能收")
	}
	os.WriteFile(f.PartPath(strings.Repeat("a", 64)), []byte("x"), 0o644)
	if f.PutPart(strings.Repeat("a", 64)) == nil {
		t.Error("内容对不上的原图不能收")
	}
}

func TestImagesAreReadUpright(t *testing.T) {
	// 左上角红、其余蓝的横图，EXIF 记着要顺时针转 90 度：转正后红色在右上角
	m := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for i := range 80 * 40 {
		c := color.RGBA{0, 0, 255, 255}
		if i%80 < 20 && i/80 < 20 {
			c = color.RGBA{255, 0, 0, 255}
		}
		m.Set(i%80, i/80, c)
	}
	var b bytes.Buffer
	jpeg.Encode(&b, m, &jpeg.Options{Quality: 100})
	exif := []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	raw := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
	raw = append(raw, b.Bytes()[2:]...)
	p := filepath.Join(t.TempDir(), "x")
	os.WriteFile(p, raw, 0o644)
	mime, w, h, thumb, err := readImage(p)
	if err != nil || mime != "image/jpeg" || w != 40 || h != 80 {
		t.Fatalf("%s %d×%d %v", mime, w, h, err)
	}
	got, _ := jpeg.Decode(bytes.NewReader(thumb))
	if r, _, bl, _ := got.At(35, 5).RGBA(); r < bl {
		t.Error("没有转正")
	}
	if r, _, bl, _ := got.At(5, 5).RGBA(); r > bl {
		t.Error("转错了方向")
	}
	webp, _ := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA=")
	os.WriteFile(p, webp, 0o644)
	if mime, w, h, _, err := readImage(p); err != nil || mime != "image/webp" || w != 1 || h != 1 {
		t.Errorf("WebP：%s %d×%d %v", mime, w, h, err)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"a/b:c*?.png": "a_b_c__.png", "CON": "_CON", "com1.txt": "_com1.txt", "名字. ": "名字", "": "未命名", ".隐藏": "未命名.隐藏", "..": "未命名"} {
		if got := SafeName(in); got != want {
			t.Errorf("%q → %q，应该是 %q", in, got, want)
		}
	}
}

func TestUnusedThumbsAreSwept(t *testing.T) {
	f, _ := OpenFiles(t.TempDir())
	used, old, fresh := stage(t, f, pngOf(color.White, 10, 10), "a", "image/"), stage(t, f, pngOf(color.Black, 10, 10), "b", "image/"), stage(t, f, pngOf(color.Black, 9, 9), "c", "image/")
	for _, x := range []File{used, old} {
		os.Chtimes(f.ThumbPath(x.Thumb), time.Now().Add(-72*time.Hour), time.Now().Add(-72*time.Hour))
	}
	f.SweepThumbs(map[string]bool{used.Thumb: true})
	if !f.HasThumb(used.Thumb) || f.HasThumb(old.Thumb) || !f.HasThumb(fresh.Thumb) {
		t.Error("只清没有用处的，刚上传的先留着")
	}
}

// 0.8.10 以前放好的文件换成新的叫法，内容和位置都不变，用户自己的文件不动；索引没了，新旧两种叫法都认得出来。
func TestOldNamesAreChanged(t *testing.T) {
	p := team(t, "莫")[0]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	f.Rebuild(p.lib.State())
	var pics []File
	for i := range 4 {
		pics = append(pics, stage(t, f, pngOf(color.RGBA{uint8(40 * i), 0, 90, 255}, 30, 40), "a.png", "image/"))
	}
	a, _ := p.create(t, "林晚", map[string][]File{"headFront": {pics[0]}, "headTurn": {pics[1]}, "mood": {pics[2], pics[3]}})
	s := p.lib.State()
	if err := f.Place(s, a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	want := "角色/林晚/造型 1/林晚_造型 1_HEAD.png\n角色/林晚/造型 1/林晚_造型 1_HEAD3.png\n角色/林晚/造型 1/林晚_造型 1_PIC1.png\n角色/林晚/造型 1/林晚_造型 1_PIC2.png"
	if got := tree(root); got != want || f.Misnamed(a) {
		t.Fatalf("%s", got)
	}
	// 退回以前的叫法
	old := map[string]string{"林晚_造型 1_HEAD.png": "头部正视图.png", "林晚_造型 1_HEAD3.png": "头部三视图.png", "林晚_造型 1_PIC1.png": "氛围图.png", "林晚_造型 1_PIC2.png": "氛围图_2.png"}
	for i := range f.idx.Spots {
		sp := &f.idx.Spots[i]
		at := "角色/林晚/造型 1/" + old[filepath.Base(sp.At)]
		if err := os.Rename(f.abs(sp.Rel), f.abs(at)); err != nil {
			t.Fatal(err)
		}
		sp.At, sp.Rel = at, at
	}
	f.save()
	mine := f.abs("角色/林晚/造型 1/我的.psd")
	os.WriteFile(mine, []byte("x"), 0o644)
	for _, lost := range []bool{false, true} {
		if lost { // 索引也没了
			os.Remove(f.meta(indexName))
			os.Remove(f.meta(indexName + ".bak"))
		}
		g, err := OpenFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		g.Rebuild(s)
		if g.Misnamed(a) != !lost || len(g.Missing(s, a, nil)) != 0 {
			t.Fatalf("索引没了 %v：没有认出来", lost)
		}
		if err := g.Place(s, a, nil, func(path string) error { t.Errorf("改名时不该清掉 %s", path); return nil }); err != nil {
			t.Fatal(err)
		}
		if got := tree(root); got != "角色/林晚/造型 1/我的.psd\n"+want || g.Misnamed(a) {
			t.Errorf("换成新的叫法：\n%s", got)
		}
		for i, name := range []string{"HEAD", "HEAD3", "PIC1", "PIC2"} {
			if got, _ := hashFile(g.abs("角色/林晚/造型 1/林晚_造型 1_" + name + ".png")); got != pics[i].Hash {
				t.Errorf("%s 的内容不对", name)
			}
		}
	}
}

// 一套造型单独清理：只动它的文件夹，别的造型、用户自己的文件和别的资产都不受影响；没清理的那几套照常放。
func TestLooksAreDroppedOneByOne(t *testing.T) {
	p := team(t, "莫")[0]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	f.Rebuild(p.lib.State())
	red, blue := stage(t, f, pngOf(color.RGBA{200, 0, 0, 255}, 30, 40), "a.png", "image/"), stage(t, f, pngOf(color.RGBA{0, 0, 200, 255}, 30, 40), "b.png", "image/")
	a, one := p.create(t, "林晚", map[string][]File{"headFront": {red}})
	two := NewLookID(p.ID)
	p.do(t, Change{Kind: KindLook, Key: two, Data: LookData{Asset: a, Name: "红裙", Files: map[string][]File{"headFront": {red}, "mood": {blue}}, Owner: p.ID}})
	s := p.lib.State()
	place := func(skip Skip) {
		t.Helper()
		if err := f.Place(p.lib.State(), a, skip, os.RemoveAll); err != nil {
			t.Fatal(err)
		}
	}
	place(nil)
	first, both := "角色/林晚/造型 1/林晚_造型 1_HEAD.png", "角色/林晚/红裙/林晚_红裙_HEAD.png\n角色/林晚/红裙/林晚_红裙_PIC1.png\n角色/林晚/造型 1/林晚_造型 1_HEAD.png"
	if got := tree(root); got != both || !f.HasLook(s.Looks[two]) {
		t.Fatalf("%s", got)
	}
	place(Skip{two: true})
	if got := tree(root); got != both {
		t.Errorf("放别的造型时，不归它管的先不动：\n%s", got)
	}
	if err := f.DropLook(s, s.Looks[two], os.RemoveAll); err != nil || tree(root) != first || f.HasLook(s.Looks[two]) || !f.HasLook(s.Looks[one]) {
		t.Errorf("%v\n%s", err, tree(root))
	}
	if _, err := os.Stat(f.abs("角色/林晚/红裙")); err == nil {
		t.Error("空文件夹要一起清掉")
	}
	if len(f.Missing(s, a, Skip{two: true})) != 0 || len(f.Missing(s, a, nil)) != 1 {
		t.Error("缺的图算错了")
	}
	// 重新下载；里面放了自己的文件，再清理时留着
	os.WriteFile(f.PartPath(blue.Hash), pngOf(color.RGBA{0, 0, 200, 255}, 30, 40), 0o644)
	if err := f.PutPart(blue.Hash); err != nil {
		t.Fatal(err)
	}
	place(nil)
	if got := tree(root); got != both {
		t.Errorf("重新下载：\n%s", got)
	}
	os.WriteFile(f.abs("角色/林晚/红裙/我的.txt"), []byte("x"), 0o644)
	p.do(t, Change{Kind: KindPurge, Key: two, Data: PurgeData{On: true}})
	s = p.lib.State()
	place(nil)
	if !f.HasLook(s.Looks[two]) || !strings.Contains(tree(root), "林晚_红裙_PIC1") {
		t.Error("资产库里删除了的，问过用户才能清")
	}
	three := NewLookID(p.ID)
	p.do(t, Change{Kind: KindLook, Key: three, Data: LookData{Asset: a, Name: "红裙", Files: map[string][]File{"headFront": {red}}, Owner: p.ID}})
	place(nil)
	if !strings.Contains(tree(root), "角色/林晚/红裙 (2)/林晚_红裙 (2)_HEAD.png") {
		t.Errorf("同名的新造型不能和还没清掉的混在一起：\n%s", tree(root))
	}
	if err := f.DropLook(s, s.Looks[two], os.RemoveAll); err != nil || strings.Contains(tree(root), "林晚_红裙_") || !strings.Contains(tree(root), "角色/林晚/红裙/我的.txt") {
		t.Errorf("用户自己的文件要留着：%v\n%s", err, tree(root))
	}
	s = p.lib.State()
	if err := f.ForgetLook(s, s.Looks[three]); err != nil || f.HasLook(s.Looks[three]) || !strings.Contains(tree(root), "红裙 (2)_HEAD") {
		t.Error("保留：文件不动，以后不再管它")
	}
}

// 0.9.4 和更早的版本不分角色和场景：整个文件夹挪进「角色」，用户自己的文件跟着走；挪完就断了电的，下次认得出来。
func TestOldFoldersMoveIntoRole(t *testing.T) {
	p := team(t, "莫")[0]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	f.Rebuild(p.lib.State())
	var ids []string
	for i, name := range []string{"林晚", "沈墨", "角色"} {
		x := stage(t, f, pngOf(color.RGBA{uint8(40 * i), 0, 90, 255}, 30, 40), "a.png", "image/")
		a, _ := p.create(t, name, map[string][]File{"headFront": {x}})
		if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a)
	}
	// 退回以前的样子：资产直接放在「资产保存」里
	os.Rename(f.abs("角色"), f.abs("tmp"))
	for i, name := range []string{"林晚", "沈墨", "角色"} {
		os.Rename(f.abs("tmp/"+name), f.abs(name))
		f.idx.Folders[ids[i]] = name
	}
	os.Remove(f.abs("tmp"))
	for i := range f.idx.Spots {
		sp := &f.idx.Spots[i]
		sp.At, sp.Rel = strings.TrimPrefix(sp.At, "角色/"), strings.TrimPrefix(sp.Rel, "角色/")
	}
	f.save()
	os.WriteFile(f.abs("林晚/造型 1/我的.psd"), []byte("x"), 0o644)
	os.WriteFile(f.abs("说明.txt"), []byte("x"), 0o644)
	old, _ := os.ReadFile(f.meta(indexName))
	s := p.lib.State()
	want := "角色/林晚/造型 1/我的.psd\n角色/林晚/造型 1/林晚_造型 1_HEAD.png\n角色/沈墨/造型 1/沈墨_造型 1_HEAD.png\n角色/造型 1/角色_造型 1_HEAD.png\n说明.txt"
	for _, killed := range []bool{false, true} {
		if killed { // 文件夹挪好了，索引还是以前的
			os.WriteFile(f.meta(indexName), old, 0o644)
			f, _ = OpenFiles(root)
		}
		if n, err := f.Rehome(s); err != nil || n != map[bool]int{false: 2, true: 0}[killed] {
			t.Fatalf("断过电 %v：挪了 %d 项 %v", killed, n, err)
		}
		if got := tree(root); got != want {
			t.Fatalf("断过电 %v：\n%s", killed, got)
		}
		g, _ := OpenFiles(root)
		for _, a := range ids {
			if len(g.Missing(s, a, nil)) != 0 || !g.InPlace(s, a, nil) {
				t.Errorf("断过电 %v：挪完认不出来 %s", killed, s.Assets[a].Name)
			}
		}
		if n, _ := g.Rehome(s); n != 0 {
			t.Error("挪过的不用再挪")
		}
	}
}

// 场景和角色一样按 场景名/变体名 放，和同名的角色不混，索引没了也认得出来。
// 0.9.5 试用版的图直接放在场景的文件夹里，同名的共用一个：各自挪进自己的，用户自己的文件不动。
func TestScenesHaveTheirOwnFolder(t *testing.T) {
	p := team(t, "莫")[0]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	f.Rebuild(p.lib.State())
	pic := func(n uint8) File { return stage(t, f, pngOf(color.RGBA{n, 0, 90, 255}, 30, 40), "a.png", "image/") }
	add := func(name string, variants map[string][]File) (id string) {
		id = NewAssetID(p.ID)
		p.do(t, Change{Kind: KindScene, Key: id, Data: AssetData{Name: name, Gender: "室外", Owner: p.ID}})
		for _, v := range slices.Sorted(maps.Keys(variants)) {
			p.do(t, Change{Kind: KindLook, Key: NewLookID(p.ID), Data: LookData{Asset: id, Name: v, Files: map[string][]File{"mood": variants[v]}, Owner: p.ID}})
		}
		return id
	}
	place := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if err := f.Place(p.lib.State(), id, nil, os.RemoveAll); err != nil || !f.InPlace(p.lib.State(), id, nil) || f.Misnamed(id) {
				t.Fatalf("没放好：%v", err)
			}
		}
	}
	dock := add("码头", map[string][]File{"白天": {pic(1), pic(2)}, "夜晚": {pic(3)}})
	role, _ := p.create(t, "码头", map[string][]File{"mood": {pic(9)}})
	place(dock, role)
	want := "场景/码头/夜晚/码头_夜晚_PIC1.png\n场景/码头/白天/码头_白天_PIC1.png\n场景/码头/白天/码头_白天_PIC2.png\n角色/码头/造型 1/码头_造型 1_PIC1.png"
	if got := tree(root); got != want {
		t.Fatalf("放法：\n%s", got)
	}
	os.Remove(f.meta(indexName))
	os.Remove(f.meta(indexName + ".bak"))
	f, _ = OpenFiles(root)
	f.Rebuild(p.lib.State())
	place(dock, role)
	if got := tree(root); got != want {
		t.Fatalf("索引没了：\n%s", got)
	}

	// 试用版的样子
	var hall []string
	for n := range 3 {
		x := pic(uint8(20 + n))
		id := add("大厅", map[string][]File{"场景": {x}})
		hall = append(hall, id)
		l, at := p.lib.State().LooksOf(id)[0], fmt.Sprintf("场景/大厅/大厅_PIC%d.png", n+1)
		if l.Name != FirstVariant {
			t.Errorf("试用版的变体叫 %q", l.Name)
		}
		from, _ := f.find(x.Hash)
		if err := cmp.Or(f.put(from, at, x), f.record(id, at, at, x.Hash)); err != nil {
			t.Fatal(err)
		}
		f.idx.Folders[id], f.idx.Folders[l.ID] = "场景/大厅", fmt.Sprintf("PIC%d", n+1)
	}
	os.WriteFile(f.abs("场景/大厅/我的.png"), []byte("我自己的"), 0o644)
	if !f.Misnamed(hall[2]) {
		t.Error("要重新放")
	}
	if n, err := f.Rehome(p.lib.State()); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	place(hall...)
	want = "场景/大厅 (2)/默认/大厅 (2)_默认_PIC1.png\n场景/大厅 (3)/默认/大厅 (3)_默认_PIC1.png\n场景/大厅/我的.png\n场景/大厅/默认/大厅_默认_PIC1.png\n" + want
	if got := tree(root); got != want {
		t.Errorf("试用版的挪好以后：\n%s", got)
	}
	if err := f.Drop(p.lib.State(), hall[0], os.RemoveAll); err != nil || strings.Count(tree(root), "默认_PIC1.png") != 2 || !strings.Contains(tree(root), "我的.png") {
		t.Errorf("清理一个，别的不动：%v\n%s", err, tree(root))
	}
}
