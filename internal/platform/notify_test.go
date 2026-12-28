package platform

import (
	"strings"
	"testing"
	"unicode/utf16"
)

// Windows 的通知标题最多 63 个、内容最多 255 个，超过的截断，不能把一个字截成两半。
func TestClipUTF16(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"小乙 批注了你的视频", 64, "小乙 批注了你的视频"},
		{"一二三四", 4, "一二三"},
		{"一二😀", 4, "一二"}, // 表情占两个，只剩一个的位置
		{"一二😀", 5, "一二😀"},
		{"前\x00后", 64, "前后"},
		{"", 64, ""},
		{strings.Repeat("长", 500), 256, strings.Repeat("长", 255)},
	} {
		got := clipUTF16(c.in, c.n)
		if got[len(got)-1] != 0 || len(got) > c.n || string(utf16.Decode(got[:len(got)-1])) != c.want {
			t.Errorf("%q 截到 %d：%q", c.in, c.n, string(utf16.Decode(got)))
		}
	}
}

// 测试程序不在 .app 里，系统不让弹：要说得出来，不能崩溃。
func TestNotesOutsideApp(t *testing.T) {
	if StartNotes(func(string) {}) {
		t.Skip("从 .app 里运行的")
	}
	if s := NotesState(); s == PermOK {
		t.Error("弹不了的，不能说可以：", s)
	}
	AskNotes()
	if PostNote(Note{ID: "x", Title: "测试"}) == nil {
		t.Error("弹不了的要返回错误")
	}
}
