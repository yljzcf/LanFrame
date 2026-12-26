package media

import (
	"path/filepath"
	"testing"
)

// 备份记录存下来以后重新读出来还在；原主人改名后刷新，别人的同名指纹不受影响；自己的和备份分得开。
func TestBackupsSaveAndRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backups.json")
	load := func() *Backups {
		t.Helper()
		b, err := LoadBackups(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := load()
	b.Add("fp1", Backup{Origin: "A", OriginName: "小A", Entry: VideoEntry{VideoInfo: VideoInfo{FP: "fp1", Name: "a.mp4"}, Group: "g", Version: 2, Origin: "x", Holders: []string{"y"}}})
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}

	b = load()
	if !b.Has("fp1") || b.Has("fp2") {
		t.Fatal("重新读出来应该只有 fp1")
	}
	b.Refresh("B", "小B", []*VideoEntry{{VideoInfo: VideoInfo{FP: "fp1"}, Title: "不是原主人改的"}})
	b.Refresh("A", "小A（改名）", []*VideoEntry{{VideoInfo: VideoInfo{FP: "fp1", Name: "a.mp4"}, Title: "EP03", Group: "g", Version: 2}})
	own, backups := b.Split([]*VideoInfo{{FP: "fp1", Dir: "备份/小A"}, {FP: "fp3"}})
	if len(own) != 1 || own[0].FP != "fp3" || len(backups) != 1 {
		t.Fatalf("应该分成一个自己的、一个备份：%v %v", own, backups)
	}
	e := b.Entries(backups)[0]
	if e.Title != "EP03" || e.Origin != "A" || e.OriginName != "小A（改名）" || e.Version != 2 || len(e.Holders) != 0 || e.Dir != "" {
		t.Fatalf("备份的列表项应该照原主人最新的名称和版本：%+v", e)
	}

	// 先按“从谁那里备份的”记下的：在别人转手的列表里见到也补全，原主人的列表以后仍然优先
	b.Add("fp5", Backup{Origin: "A", OriginName: "小A", Entry: GuessEntry("fp5", "分享", "EP05_v03.mp4"), Guess: true, File: "备份/小A/EP05_v03.mp4"})
	if e := b.Entries([]*VideoInfo{{FP: "fp5"}})[0]; e.Version != 3 || e.Name != "EP05_v03.mp4" || e.Group == "" {
		t.Errorf("拼出来的列表项：%+v", e)
	}
	b.Refresh("C", "小C", []*VideoEntry{{VideoInfo: VideoInfo{FP: "fp5", Name: "EP05_v03.mp4"}, Title: "第五集", Group: "g5", Origin: "A", OriginName: "小A"}})
	b.Refresh("C", "小C", []*VideoEntry{{VideoInfo: VideoInfo{FP: "fp5", Name: "EP05_v03.mp4"}, Title: "旧的名字", Group: "g5", Origin: "A", OriginName: "小A"}})
	if e := b.Entries([]*VideoInfo{{FP: "fp5"}})[0]; e.Title != "第五集" || e.Origin != "A" || b.File("fp5") != "备份/小A/EP05_v03.mp4" {
		t.Errorf("补全一次就够了，以后只听原主人的：%+v", e)
	}
	// 从小B 那里拿的，其实是他从小A 那里备份来的
	b.Add("fp6", Backup{Origin: "B", OriginName: "小B", Entry: GuessEntry("fp6", "分享", "x.mp4"), Guess: true})
	b.Refresh("B", "小B", []*VideoEntry{{VideoInfo: VideoInfo{FP: "fp6", Name: "x.mp4"}, Origin: "A", OriginName: "小A"}})
	if e := b.Entries([]*VideoInfo{{FP: "fp6"}})[0]; e.Origin != "A" || e.OriginName != "小A" {
		t.Errorf("应该改记成真正的原主人：%+v", e)
	}
	// 存在哪：用户挪过的跟着更新；换过共享文件夹以后，在原来那个里备份过的不算
	b.Stored("fp5", "/旧", "备份/小A/EP05_v03.mp4")
	b.Refresh("A", "小A", []*VideoEntry{{VideoInfo: VideoInfo{FP: "fp5", Name: "EP05_v03.mp4"}, Title: "第五集", Group: "g5"}})
	if !b.StoredIn("fp5", "/旧") || b.StoredIn("fp5", "/新") || b.StoredIn("没有", "/旧") {
		t.Error("只在“旧”里备份过")
	}
	b.Seen("/新", []*VideoInfo{{FP: "fp5", Dir: "备份/小A/挪过", Name: "EP05.mp4"}, {FP: "别的"}})
	if b.File("fp5") != "备份/小A/挪过/EP05.mp4" || !b.StoredIn("fp5", "/新") || b.Has("别的") {
		t.Errorf("应该记着扫描到的位置：%q", b.File("fp5"))
	}
	if !IsMediaName("x.MOV") || !IsMediaName("x.JPG") || !IsMediaName("x.wav") || IsMediaName("x.mxf") || IsMediaName("x.psd") {
		t.Error("IsMediaName 不对")
	}
}
