// signupdate 给发布的安装包生成签好名的更新清单 update.json，程序靠它确认新版本是真的。
//
// 生成一对新密钥（私钥写进文件，公钥打印出来，填进 internal/update/key.go）：
//
//	go run ./tools/signupdate -genkey 私钥文件
//
// 发布时签名（私钥从环境变量 UPDATE_SIGNING_KEY 读，安装包按扩展名对应系统：.exe 是 Windows，.zip 是 Mac）：
//
//	go run ./tools/signupdate -version 0.3.0 -notes packaging/release-notes.md -o dist/update.json dist/lan-video-review-0.3.0-windows.exe dist/lan-video-review-0.3.0-mac.zip
//
// 发布说明里最近几版的更新说明（"## 0.3.0 更新"下面，按"### 新功能"这样分类，条目以"- "开头）也写进清单，用户在程序里点“说明”看到的就是它。
// 签完会用程序内置的公钥验一遍，私钥和公钥对不上时报错，免得发布出去的版本谁都更新不了。
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"lanreview/internal/update"
)

func main() {
	genkey := flag.String("genkey", "", "生成新密钥，私钥写进这个文件")
	version := flag.String("version", "", "版本号，比如 0.3.0")
	notes := flag.String("notes", "", "发布说明，最近几版更新了什么会写进清单")
	out := flag.String("o", "update.json", "输出的更新清单")
	flag.Parse()
	log.SetFlags(0)

	if *genkey != "" {
		if err := genKey(*genkey); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := sign(*version, *notes, *out, flag.Args()); err != nil {
		log.Fatal(err)
	}
}

func genKey(path string) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err // 不覆盖已有的私钥
	}
	if _, err := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	return nil
}

func sign(version, notes, out string, files []string) error {
	if !update.Valid(version) {
		return fmt.Errorf("版本号 %q 不对，应该像 0.3.0 这样", version)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("UPDATE_SIGNING_KEY")))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("环境变量 UPDATE_SIGNING_KEY 里没有有效的私钥")
	}
	text, err := os.ReadFile(notes)
	if err != nil {
		return fmt.Errorf("读不出发布说明：%w", err)
	}
	versions, err := readNotes(string(text), version)
	if err != nil {
		return err
	}
	m := update.Manifest{Version: version, Notes: versions, Files: map[string]update.File{}}
	for _, path := range files {
		goos := map[string]string{".exe": "windows", ".zip": "darwin"}[filepath.Ext(path)]
		if goos == "" {
			return fmt.Errorf("不知道 %s 是哪个系统的安装包", path)
		}
		f, err := hashFile(path)
		if err != nil {
			return err
		}
		m.Files[goos] = f
	}
	if len(m.Files) == 0 {
		return errors.New("没有给安装包")
	}
	data, err := update.Sign(m, ed25519.NewKeyFromSeed(seed))
	if err != nil {
		return err
	}
	if _, err := update.Parse(data); err != nil {
		return fmt.Errorf("签好的清单用内置公钥验证不通过（私钥和 internal/update/key.go 里的公钥对不上？）：%v", err)
	}
	return os.WriteFile(out, data, 0o644)
}

// noteTitles 是更新说明的分类。
var noteTitles = []string{"新功能", "改进", "修复"}

// reVersionTitle 是一个版本的标题，“## 0.3.0 更新”。
var reVersionTitle = regexp.MustCompile(`^## (\S+) 更新$`)

// readNotes 从发布说明里取出更新说明。每个版本一节：“## 版本 更新”下面，“### 分类”和以“- ”开头的条目，到下一个“## ”为止。
// 新的在前，第一个必须是正在发布的 version，后面带着之前的几版，跳着更新的人也看得到。
// 程序里按纯文字显示，带着加粗、链接这些记号的会原样露出来，所以不接受。
func readNotes(text, version string) ([]update.Notes, error) {
	var out []update.Notes
	in := false
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			m := reVersionTitle.FindStringSubmatch(line)
			if in = m != nil; in {
				out = append(out, update.Notes{Version: m[1]})
			}
			continue
		}
		if !in {
			continue
		}
		n := &out[len(out)-1]
		if title, ok := strings.CutPrefix(line, "### "); ok {
			if !slices.Contains(noteTitles, title) {
				return nil, fmt.Errorf("更新说明的分类只能是%s：%s", strings.Join(noteTitles, "、"), title)
			}
			n.Groups = append(n.Groups, update.NoteGroup{Title: title})
			continue
		}
		item, ok := strings.CutPrefix(line, "- ")
		switch {
		case !ok:
			continue
		case len(n.Groups) == 0:
			return nil, fmt.Errorf("更新说明要写在分类下面：%s", item)
		case strings.Contains(item, "**") || strings.Contains(item, "`") || strings.Contains(item, "]("):
			return nil, fmt.Errorf("更新说明只能是纯文字，程序里不显示格式：%s", item)
		}
		g := &n.Groups[len(n.Groups)-1]
		g.Items = append(g.Items, strings.TrimSpace(item))
	}
	if len(out) == 0 || out[0].Version != version {
		return nil, fmt.Errorf("发布说明里的第一个版本应该是“## %s 更新”", version)
	}
	if len(out) > update.MaxNotes {
		return nil, fmt.Errorf("更新说明最多带 %d 个版本，请把最旧的删掉", update.MaxNotes)
	}
	for i, n := range out {
		if !update.Valid(n.Version) || i > 0 && !update.Newer(out[i-1].Version, n.Version) {
			return nil, fmt.Errorf("更新说明的版本要从新到旧排，%s 的位置不对", n.Version)
		}
		if len(n.Groups) == 0 {
			return nil, fmt.Errorf("%s 没有更新说明", n.Version)
		}
		for _, g := range n.Groups {
			if len(g.Items) == 0 {
				return nil, fmt.Errorf("%s 的“%s”下面没有内容", n.Version, g.Title)
			}
		}
	}
	return out, nil
}

func hashFile(path string) (update.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return update.File{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return update.File{}, err
	}
	return update.File{Name: filepath.Base(path), Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
