package platform

import "unicode/utf16"

// 系统通知：右上角（Mac）、右下角（Windows）弹出来的那种，网页关着也看得到。用法：
// StartNotes 接上系统，之后 PostNote 弹一条；用户点了哪一条，用它的 ID 调用 click。

// Note 是一条系统通知。ID 一样的，后一条替换前一条。
type Note struct{ ID, Title, Sub, Body string }

// clipUTF16 把 s 转成 Windows 接口要的 UTF-16，连同结尾的 0 放得进 n 个，放不下的截断。不会把一个字截成两半。
func clipUTF16(s string, n int) []uint16 {
	out := make([]uint16, 0, n)
	for _, r := range s {
		if r == 0 {
			continue
		}
		size := utf16.RuneLen(r)
		if size < 0 {
			r, size = '\uFFFD', 1
		}
		if len(out)+size+1 > n {
			break
		}
		out = utf16.AppendRune(out, r)
	}
	return append(out, 0)
}
