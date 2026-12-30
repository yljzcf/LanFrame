package library

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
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
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	want := "林_晚/声线试听/试音.wav\n林_晚/造型 1 (2)/头部正视图.png\n林_晚/造型 1/头部正视图.png\n林_晚/造型 1/氛围图.png\n林_晚/造型 1/氛围图_2.png"
	if got := tree(root); got != want {
		t.Fatalf("放成了：\n%s", got)
	}
	if left, _ := os.ReadDir(f.meta(stageDir)); len(left) != 0 || len(f.Missing(p.lib.State(), a)) != 0 {
		t.Errorf("暂存里还剩 %d 个，缺 %d 个", len(left), len(f.Missing(p.lib.State(), a)))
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
	if got != "林_晚/声线试听/试音.wav\n林_晚/造型 1 (2)/头部正视图.png\n林_晚/造型 1/头部正视图.png\n林_晚/造型 1/氛围图.png" {
		t.Errorf("放成了：\n%s", got)
	}
	if _, ok := f.Path(mood.Hash); ok {
		t.Error("换下来的图不该还在")
	}
	if left, _ := os.ReadDir(f.meta(stageDir)); len(left) != 0 {
		t.Errorf("暂存里还剩 %d 个", len(left))
	}

	// 用户改过的不当成原图，也不盖掉
	at := f.abs("林_晚/造型 1/氛围图.png")
	os.WriteFile(at, []byte("我改过"), 0o644)
	if _, ok := f.Path(x.Hash); ok || len(f.Missing(p.lib.State(), a)) != 1 {
		t.Error("改过的不能当成原图")
	}
	os.WriteFile(f.PartPath(x.Hash), green, 0o644)
	if err := f.PutPart(x.Hash); err != nil {
		t.Fatal(err)
	}
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(at); string(b) != "我改过" || len(f.Missing(p.lib.State(), a)) != 0 {
		t.Errorf("用户改过的被盖掉了，或者没有重新放好：%s\n%s", b, tree(root))
	}

	before := tree(root)
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil || tree(root) != before {
		t.Errorf("没有变化时不该再放一份：%v\n%s", err, tree(root))
	}

	// 清理本机：用户自己放的、改过的文件留着
	mine := f.abs("林_晚/我的笔记.txt")
	os.WriteFile(mine, []byte("x"), 0o644)
	if err := f.Drop(p.lib.State(), a, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if got := tree(root); got != "林_晚/我的笔记.txt\n林_晚/造型 1/氛围图.png" {
		t.Errorf("清理后剩下：\n%s", got)
	}
	if f.Folder(a) != "" || len(f.Missing(p.lib.State(), a)) != 3 {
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
	if got := place(); got != "林晚/造型 1/全身正视图.png\n林晚/造型 1/头部正视图.png" {
		t.Errorf("换图位：\n%s", got)
	}
	// 两张对换：都还在，内容跟着图位走
	swap := func(files map[string][]File) {
		d.Files = files
		p.do(t, Change{Kind: KindLook, Key: l, Data: d})
		place()
		for key, name := range map[string]string{"headFront": "头部正视图", "bodyFront": "全身正视图"} {
			if got, _ := hashFile(f.abs("林晚/造型 1/" + name + ".png")); got != files[key][0].Hash {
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
	at := f.abs("林晚/造型 1/头部正视图.png")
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
	if got, _ := hashFile(at); got != green.Hash || !slices.Equal(gone, []string{"头部正视图.png"}) {
		t.Errorf("新图来了要换上，旧的只移走那一张：%v", gone)
	}
	mine := f.abs("林晚/造型 1/我的.txt")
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
		if len(f.Missing(p.lib.State(), a)) != 0 || place() != before {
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
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil || len(f.Missing(p.lib.State(), a)) != 0 {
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
