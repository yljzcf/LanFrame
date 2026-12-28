package main

import (
	"errors"
	"strings"
	"testing"

	"lanreview/internal/platform"
)

// 只留正在运行的这一份：旧的、一样的移到废纸篓；更新的、认不出版本的不动；移不走的不说已经移走。
func TestCleanCopies(t *testing.T) {
	a := newTestApp(t, "A")
	setVar(t, &version, "0.8.3")
	setVar(t, &otherCopies, func() []platform.Copy {
		return []platform.Copy{{Path: "旧", Version: "0.8.0"}, {Path: "占着", Version: "0.8.1"}, {Path: "一样", Version: "0.8.3"},
			{Path: "更新", Version: "0.9.0"}, {Path: "开发版", Version: "dev"}, {Path: "空的", Version: ""}}
	})
	var moved []string
	setVar(t, &trashPath, func(p string) error {
		if p == "占着" {
			return errors.New("正在使用")
		}
		moved = append(moved, p)
		return nil
	})
	a.cleanCopies()
	if got := strings.Join(moved, " "); got != "旧 一样" {
		t.Errorf("移走的是：%s", got)
	}
	if s := a.notice.text(); !strings.Contains(s, "2 份") || !strings.Contains(s, "0.8.0、0.8.3") || strings.Contains(s, "0.8.1") {
		t.Errorf("提示：%s", s)
	}

	// 开发版不认识谁新谁旧，什么都不动；没有多余的时候不提示
	moved = nil
	a.notice.clear()
	version = "dev"
	a.cleanCopies()
	version = "0.7.0"
	a.cleanCopies()
	otherCopies = func() []platform.Copy { return nil }
	a.cleanCopies()
	if len(moved) != 0 || a.notice.text() != "" {
		t.Errorf("不该动，也不该提示：%v %s", moved, a.notice.text())
	}
}
