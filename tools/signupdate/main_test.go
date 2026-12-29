package main

import (
	"os"
	"reflect"
	"regexp"
	"testing"

	"lanreview/internal/update"
)

func TestReadNotes(t *testing.T) {
	text := "## 0.3.0 更新\n\n### 新功能\n- 第一条\n-  第二条 \n\n### 修复\n- 第三条\n\n**兼容旧版**：兼容。\n\n## 下载哪个\n\n- **Mac** 下载这个\n\n## 0.2.9 更新\n### 改进\n- 以前的\n"
	got, err := readNotes(text, "0.3.0")
	want := []update.Notes{
		{Version: "0.3.0", Groups: []update.NoteGroup{{Title: "新功能", Items: []string{"第一条", "第二条"}}, {Title: "修复", Items: []string{"第三条"}}}},
		{Version: "0.2.9", Groups: []update.NoteGroup{{Title: "改进", Items: []string{"以前的"}}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("每个版本一节，按分类：%q %v", got, err)
	}
	section := func(v string) string { return "## " + v + " 更新\n### 修复\n- 一条\n" }
	for name, text := range map[string]string{
		"第一个不是要发布的": section("0.2.9") + section("0.3.0"),
		"没有这个版本":    section("0.2.9"),
		"没有说明":      "## 0.3.0 更新\n\n**兼容旧版**：兼容。\n",
		"没有分类":      "## 0.3.0 更新\n- 第一条\n",
		"不认识的分类":    "## 0.3.0 更新\n### 其他\n- 第一条\n",
		"空的分类":      "## 0.3.0 更新\n### 新功能\n### 修复\n- 第一条\n",
		"带着格式":      "## 0.3.0 更新\n### 修复\n- 见 [说明](https://example.com)\n",
		"顺序反了":      section("0.3.0") + section("0.2.8") + section("0.2.9"),
		"版本太多":      section("0.3.0") + section("0.2.9") + section("0.2.8") + section("0.2.7"),
	} {
		if got, err := readNotes(text, "0.3.0"); err == nil {
			t.Errorf("%s，应该报错：%q", name, got)
		}
	}
}

// 仓库里现在的发布说明要读得出来，免得推了标签、编译完了才发现写错。
func TestReleaseNotes(t *testing.T) {
	text, err := os.ReadFile("../../packaging/release-notes.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^## (\d+\.\d+\.\d+) 更新$`).FindSubmatch(text)
	if m == nil {
		t.Fatal("发布说明的标题应该像“## 0.3.0 更新”这样")
	}
	if _, err := readNotes(string(text), string(m[1])); err != nil {
		t.Fatal(err)
	}
}
