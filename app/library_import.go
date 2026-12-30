package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"lanreview/internal/library"
	"lanreview/internal/store"
)

// 只用一次：把合并以前单独运行的资产库（db.json、logs.jsonl、files/）搬过来。管理员的电脑第一次打开这一版时，
// 桌面的「资产库」里有旧数据就自动搬，新的也放在那个文件夹里，见 importOnce。也可以在程序退出以后手动搬：
//
//	程序 -import 旧文件夹 -library 新的「资产库」文件夹
//
// 旧的只读不改。搬完把每张图的内容和旧文件逐个比对，对不上就报错。管理员的电脑上发布过以后，这个文件可以删掉。

type oldRef struct {
	Token, Name, Mime string
	Size              int64
}

type oldAsset struct {
	ID, Name, Gender, ArtStyle, Voice, Status, CreatedBy, CreatedByID string
	ProjectIDs, Tags                                                  []string
	Age                                                               *int
	VoiceFiles                                                        []oldRef
	CreatedAt                                                         int64
}

type oldLook struct {
	ID, CharacterID, Name, Status, Uploader, UploaderID string
	Tags                                                []string
	Files                                               map[string][]oldRef
	CreatedAt                                           int64
}

type oldDB struct {
	Characters []oldAsset
	Looks      []oldLook
	Ratings    []struct {
		LookID, ByID string
		Score        int
	}
	Devices []struct {
		DeviceID, MemberID string
		Also               []string
		SeenAt             int64
	}
	Projects []struct{ ID, Name, Code string }
}

func runImport(dataDir string, port int, from, home string) {
	report, err := func() ([]string, error) {
		if c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			c.Close()
			return nil, errors.New("程序还在运行，请先退出")
		}
		a, err := newApp(dataDir, port)
		if err != nil {
			return nil, err
		}
		return a.importOld(from, home)
	}()
	for _, line := range report {
		fmt.Println(line)
	}
	if err != nil {
		fmt.Println("没有搬成：" + err.Error())
		os.Exit(1)
	}
}

// oldLibrary 是桌面上旧资产库的文件夹，没有时是空的。
func oldLibrary() string {
	dir := filepath.Join(store.DesktopDir(), homeName)
	if _, err := os.Stat(filepath.Join(dir, "db.json")); err != nil {
		return ""
	}
	return dir
}

// importOnce 在管理员的电脑上自动搬一次旧数据。搬过了（留下了旧的操作记录）、新的里已经有资产的不搬。
func (a *App) importOnce() {
	lib, files := a.lib.now()
	from := a.oldLib
	if !a.isLibraryAdmin() || lib == nil || from == "" || len(lib.State().Assets) > 0 {
		return
	}
	if _, err := os.Stat(filepath.Join(library.MetaDir(files.Root()), oldLogName)); err == nil {
		return
	}
	report, err := a.importRows(from)
	for _, line := range report {
		log.Printf("搬旧数据：%s", line)
	}
	if err != nil {
		log.Printf("旧数据没有搬完：%v", err)
		a.notice.add("以前的资产库没有搬完：" + explain(err).Error() + "。旧的数据没有动，还在原处。")
		return
	}
	a.notice.add("以前的资产库已经搬过来。" + strings.Join(report, "。") + "。旧的数据没有动。")
}

// importOld 是手动搬。
func (a *App) importOld(from, home string) (report []string, err error) {
	if !a.isLibraryAdmin() {
		return nil, errAdmin
	}
	a.oldLib = "" // 要搬哪个已经说了，不自动搬
	a.homeAt = home
	a.settleHome() // 建好「资产库」，已有的审片项目也在这时挪进去
	a.tryLibrary()
	return a.importRows(from)
}

func (a *App) importRows(from string) (report []string, err error) {
	var old oldDB
	data, err := os.ReadFile(filepath.Join(from, "db.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return nil, err
	}
	lib, files := a.lib.now()
	if lib == nil {
		return nil, errors.New(cmp.Or(a.lib.err, "「资产库」文件夹没有建好"))
	}
	if n := len(lib.State().Assets); n > 0 {
		return nil, fmt.Errorf("新的资产库里已经有 %d 项资产，不能再搬一遍", n)
	}
	me, nick := a.me().ID, a.config().Nickname
	if nick == "" {
		return nil, errors.New("请先在审片里填好用户名")
	}
	say := func(format string, args ...any) { report = append(report, fmt.Sprintf(format, args...)) }

	// 旧成员 -> 审片的设备 ID。只在浏览器里用过的没有，资产先记在管理员名下
	owner := map[string]string{}
	seen := map[string]int64{}
	for _, d := range old.Devices {
		for _, m := range append(slices.Clone(d.Also), d.MemberID) {
			if store.ValidDeviceID(d.DeviceID) && d.SeenAt >= seen[m] {
				owner[m], seen[m] = d.DeviceID, d.SeenAt
			}
		}
	}
	unknown := map[string]int{}
	who := func(id, name string) (string, string) {
		if dev := owner[id]; dev != "" {
			return dev, cmp.Or(name, nick)
		}
		unknown[cmp.Or(name, "未署名")]++
		return me, nick
	}
	refs := map[string]pickTarget{}
	for _, p := range old.Projects {
		if p.Code == "" {
			ref, err := a.editOld("", p.Name, false)
			if err != nil {
				return report, err
			}
			refs[p.ID] = pickTarget{ref: ref, name: p.Name}
			say("项目「%s」没有项目码，搬成了旧项目", p.Name)
			continue
		}
		key, err := projectKey(p.Code)
		if err != nil {
			say("项目「%s」的项目码用不了，关联搬不过来：%v", p.Name, err)
			continue
		}
		refs[p.ID] = pickTarget{ref: refOf(key), name: p.Name}
	}

	want := map[string]string{} // 新的哈希 -> 旧文件，最后逐个比对
	stage := func(r oldRef, kind string) (library.File, error) {
		path := filepath.Join(from, "files", filepath.Base(r.Token))
		in, err := os.Open(path)
		if err != nil {
			return library.File{}, fmt.Errorf("旧文件「%s」打不开：%w", r.Name, err)
		}
		defer in.Close()
		f, err := files.Stage(in, cmp.Or(r.Name, "未命名"), kind, maxImageFile)
		if err == nil {
			want[f.Hash] = path
		}
		return f, err
	}
	assets, looks, hidden := 0, 0, 0
	newLook := map[string]string{}
	slices.SortFunc(old.Characters, func(x, y oldAsset) int { return cmp.Compare(x.CreatedAt, y.CreatedAt) })
	for _, c := range old.Characters {
		if c.Status != "active" {
			hidden++
			continue
		}
		id := library.NewAssetID(me)
		by, name := who(c.CreatedByID, c.CreatedBy)
		d := library.AssetData{Name: c.Name, Gender: c.Gender, Style: c.ArtStyle, Voice: c.Voice, Tags: c.Tags, Owner: by, OwnerName: name}
		if c.Age != nil {
			d.Age = *c.Age
		}
		for _, r := range c.VoiceFiles {
			f, err := stage(r, "audio/")
			if err != nil {
				return report, err
			}
			d.Voices = append(d.Voices, f)
		}
		changes := []library.Change{{Kind: library.KindAsset, Key: id, Data: d, At: c.CreatedAt}}
		for _, l := range old.Looks {
			if l.CharacterID != c.ID || l.Status != "active" {
				continue
			}
			by, name := who(l.UploaderID, l.Uploader)
			k := library.LookData{Asset: id, Name: cmp.Or(l.Name, firstLook), Tags: l.Tags, Files: map[string][]library.File{}, Owner: by, OwnerName: name}
			for slot, list := range l.Files {
				for _, r := range list {
					f, err := stage(r, "image/")
					if err != nil {
						return report, err
					}
					k.Files[slot] = append(k.Files[slot], f)
				}
			}
			if len(k.Files["headFront"])+len(k.Files["mood"]) == 0 {
				say("「%s / %s」没有头部正视图和氛围图，这一套没有搬", c.Name, k.Name)
				continue
			}
			lid := library.NewLookID(me)
			newLook[l.ID] = lid
			changes = append(changes, library.Change{Kind: library.KindLook, Key: lid, Data: k, At: l.CreatedAt})
			looks++
		}
		if len(changes) == 1 {
			say("「%s」没有能用的造型，没有搬", c.Name)
			continue
		}
		for _, p := range c.ProjectIDs {
			if to, ok := refs[p]; ok {
				changes = append(changes, a.pick(to, id, true))
			}
		}
		if err := lib.Commit(a.me(), nick, func(*library.State) ([]library.Change, error) { return changes, nil }); err != nil {
			return report, err
		}
		assets++
		a.lib.wake()
		a.libraryWork()
	}
	others := 0
	for _, r := range old.Ratings {
		if owner[r.ByID] != me || newLook[r.LookID] == "" {
			others++
			continue
		}
		if err := a.rate(newLook[r.LookID], r.Score); err != nil {
			return report, err
		}
	}

	// 核对：数量、每张图的内容
	s := lib.State()
	gotLooks := 0
	for id := range s.Assets {
		gotLooks += len(s.LooksOf(id))
		if list, complete := files.Saved(s, id); !complete || len(list) == 0 {
			return report, fmt.Errorf("「%s」的原图没有存全", s.Assets[id].Name)
		}
	}
	if len(s.Shown()) != assets || gotLooks != looks {
		return report, fmt.Errorf("数量对不上：应该是 %d 项资产、%d 套造型，实际 %d 项、%d 套", assets, looks, len(s.Shown()), gotLooks)
	}
	for hash, was := range want {
		now, ok := files.Path(hash)
		if !ok {
			return report, fmt.Errorf("少了 %s", filepath.Base(was))
		}
		if err := sameContent(was, now); err != nil {
			return report, err
		}
	}
	n, err := importLogs(filepath.Join(from, "logs.jsonl"), filepath.Join(library.MetaDir(files.Root()), oldLogName))
	if err != nil {
		return report, err
	}
	say("搬好了 %d 项资产、%d 套造型、%d 个文件，内容逐个核对过；%d 条操作记录", assets, looks, len(want), n)
	if hidden > 0 {
		say("有 %d 项以前隐藏的资产没有搬", hidden)
	}
	for name, n := range unknown {
		say("「%s」没有用过审片，他的 %d 样先记在你名下，等他装好程序再分配", name, n)
	}
	if others > 0 {
		say("别人打的 %d 个评分搬不过来：评分要本人签名", others)
	}
	return report, nil
}

func sameContent(a, b string) error {
	var sums [2]string
	for i, p := range []string{a, b} {
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, in)
		in.Close()
		if err != nil {
			return err
		}
		sums[i] = hex.EncodeToString(h.Sum(nil))
	}
	if sums[0] != sums[1] {
		return fmt.Errorf("%s 的内容和旧文件不一样", b)
	}
	return nil
}

// importLogs 把以前的操作记录换成现在的样子，从新到旧。
func importLogs(from, to string) (int, error) {
	data, err := os.ReadFile(from)
	if err != nil {
		if !os.IsNotExist(err) {
			return 0, err
		}
	}
	out := []logView{}
	for _, line := range strings.Split(string(data), "\n") {
		var e struct {
			At                                                  int64
			By, ByID, Action, Target, TargetName, Before, After string
		}
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		what := e.Action + map[string]string{"角色": "资产"}[e.Target]
		if e.Target != "角色" {
			what = e.Action + e.Target
		}
		if note := strings.TrimSpace(strings.ReplaceAll(e.After, "\n", "；")); note != "" {
			what += "：" + note
		}
		out = append(out, logView{Entry: library.Entry{Time: e.At, Name: e.By, Kind: "old", Target: e.TargetName, What: what}})
	}
	slices.Reverse(out)
	return len(out), store.SaveJSON(to, out)
}
