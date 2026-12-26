package store

import (
	"strings"
	"unicode"
)

// 名字最多多少个字，同事发来的超过了就截断。
const (
	MaxPersonName  = 20 // 用户名
	MaxProjectName = 40 // 项目名称
)

// CleanName 收拾同事发来的名字：去掉控制字符、换行和能把整行文字倒过来显示的方向符，太长的截到 limit 个字。
func CleanName(s string, limit int) string {
	out := make([]rune, 0, limit)
	for _, r := range s {
		if len(out) == limit {
			break
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) || r == unicode.ReplacementChar {
			continue
		}
		if len(out) == 0 && unicode.IsSpace(r) {
			continue
		}
		out = append(out, r)
	}
	return strings.TrimSpace(string(out))
}
