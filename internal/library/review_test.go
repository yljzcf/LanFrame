package library

// 独立审查时复现出来的问题，每条都真的发生过。

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Place 把文件挪进「资产保存」以后、写索引以前被杀
func TestReviewPlaceKilled(t *testing.T) {
	p := team(t, "莫", "小林")[1]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	f.Rebuild(p.lib.State()) // 平时索引早就有了
	x := stage(t, f, pngOf(color.RGBA{200, 0, 0, 255}, 30, 40), "a.png", "image/")
	a, _ := p.create(t, "林晚", map[string][]File{"mood": {x}})
	before, _ := os.ReadFile(f.meta(indexName))
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f.meta(indexName), before, 0o644) // 索引还是挪之前的
	f, err := OpenFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	f.Rebuild(p.lib.State())
	if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	_, ok := f.Path(x.Hash)
	if got := tree(root); got != "角色/林晚/造型 1/林晚_造型 1_PIC1.png" {
		t.Errorf("不该再放一份：%q", got)
	}
	if !ok {
		t.Error("原图明明在，程序却当成没有，管理员永远取不到")
	}
}

// 上一次写到一半失败（磁盘满），留下半行；腾出空间以后再写
func TestReviewHalfLine(t *testing.T) {
	small := os.Getenv("SMALL_DISK") // 一块很小的磁盘，手动跑
	if small == "" {
		t.Skip()
	}
	p := team(t, "莫", "小林")[1]
	dir := filepath.Join(small, "meta")
	l, err := Open(dir, p.lib.admin)
	if err != nil {
		t.Fatal(err)
	}
	p.lib = l
	p.create(t, "第一项", map[string][]File{"mood": {img("a")}})
	filler, _ := os.Create(filepath.Join(small, "filler"))
	chunk := bytes.Repeat([]byte("x"), 4096)
	for {
		if _, err := filler.Write(chunk); err != nil {
			break
		}
	}
	filler.Close()
	st0, _ := os.Stat(l.path)
	var werr error
	tries := 0
	for ; tries < 3000; tries++ {
		werr = l.Commit(p.Identity, "小林", func(*State) ([]Change, error) {
			var out []Change
			for range 40 {
				out = append(out, Change{Kind: KindAsset, Key: NewAssetID(p.ID), Data: AssetData{Name: "失败的" + strings.Repeat("字", 60), Owner: p.ID}})
			}
			return out, nil
		})
		if werr != nil {
			break
		}
	}
	st1, _ := os.Stat(l.path)
	raw, _ := os.ReadFile(l.path)
	t.Logf("写了 %d 条以后失败：%v；文件 %d → %d，最后一个字节是换行=%v", tries, werr, st0.Size(), st1.Size(), raw[len(raw)-1] == '\n')
	os.Remove(filepath.Join(small, "filler"))
	id, _ := p.create(t, "腾出空间以后新建的", map[string][]File{"mood": {img("b")}})
	if l.State().Assets[id] == nil {
		t.Fatal("当时看得到才对")
	}
	again, err := Open(dir, p.lib.admin)
	if err != nil {
		t.Fatal(err)
	}
	if again.State().Assets[id] == nil {
		t.Error("重启以后，保存成功的那项资产没有了")
	}
}

// 只模拟半行
func TestReviewHalfLineSim(t *testing.T) {
	p := team(t, "莫", "小林")[1]
	f, _ := os.OpenFile(p.lib.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	f.WriteString(`{"kind":"asset","key":"a-12`)
	f.Close()
	p.lib, _ = Open(filepath.Dir(p.lib.path), p.lib.admin) // 断电以后重新打开
	id, _ := p.create(t, "新建的", map[string][]File{"mood": {img("b")}})
	again, _ := Open(filepath.Dir(p.lib.path), p.lib.admin)
	if again.State().Assets[id] != nil {
		return // 这一份是从头打开的，能认出后面接着写的
	}
	t.Error("半行后面接着写的，重启以后没有了")
}

func TestReviewLongLine(t *testing.T) {
	p := team(t, "莫", "小林")[1]
	p.create(t, "x", map[string][]File{"mood": {img("b")}})
	f, _ := os.OpenFile(p.lib.path, os.O_WRONLY|os.O_APPEND, 0o644)
	f.Write(make([]byte, 2<<20)) // 断电以后，文件末尾是一大段 0
	f.Close()
	_, err := Open(filepath.Dir(p.lib.path), p.lib.admin)
	t.Logf("打开：%v", err)
	if err != nil {
		t.Error("末尾一段坏掉，整个资产库再也打不开")
	}
}

func TestReviewEmojiName(t *testing.T) {
	p := team(t, "莫", "小林")[1]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	x := stage(t, f, pngOf(color.RGBA{200, 0, 0, 255}, 30, 40), "a.png", "image/")
	for _, n := range []string{strings.Repeat("字", 80), strings.Repeat("🎭", 60), strings.Repeat("🎭", 80), strings.Repeat("e\u0301\u0302", 26)} {
		a, _ := p.create(t, n, map[string][]File{"mood": {x}})
		if err := f.Place(p.lib.State(), a, nil, os.RemoveAll); err != nil {
			t.Errorf("%d 字节的名字：%v", len(n), err)
		}
	}
}

// 索引没了：用户自己复制到别的文件夹里的，被当成程序的
func TestReviewRebuildClaimsUserCopies(t *testing.T) {
	p := team(t, "莫", "小林")[1]
	root := t.TempDir()
	f, _ := OpenFiles(root)
	data := pngOf(color.RGBA{200, 0, 0, 255}, 30, 40)
	x := stage(t, f, data, "a.png", "image/")
	a, _ := p.create(t, "林晚", map[string][]File{"mood": {x}})
	f.Place(p.lib.State(), a, nil, os.RemoveAll)
	mine := f.abs("A我的工程/素材/参考.png")
	os.MkdirAll(filepath.Dir(mine), 0o755)
	os.WriteFile(mine, data, 0o644)
	os.Remove(f.meta(indexName))
	os.Remove(f.meta(indexName + ".bak"))
	f, _ = OpenFiles(root)
	f.Rebuild(p.lib.State())
	f.Drop(p.lib.State(), a, os.RemoveAll)
	if _, err := os.Stat(mine); err != nil {
		t.Error("用户自己的文件被清理了")
	}
}
