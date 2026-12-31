package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"unicode/utf16"
)

// Windows 从程序里的"版本信息"资源取显示的名字：防火墙的询问和允许列表、任务管理器、文件属性。
// 没有的话只能显示文件名，用户照着说明去列表里找"资产与审片"会找不到。

const (
	displayName = "资产与审片"
	langChinese = 0x0804 // 简体中文
	codeUnicode = 0x04B0 // 文字用 UTF-16
)

// versionInfo 生成版本信息（VS_VERSIONINFO），version 是 0.8.0 这样的三段数字。
func versionInfo(version string) ([]byte, error) {
	var major, minor, patch uint16
	if _, err := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); err != nil {
		return nil, fmt.Errorf("版本号 %q 不对，应该像 0.8.0 这样", version)
	}
	var strs [][]byte
	for _, s := range [][2]string{
		{"CompanyName", "LanFrame"},
		{"FileDescription", displayName},
		{"FileVersion", version},
		{"InternalName", "lan-video-review"},
		{"OriginalFilename", "lan-video-review.exe"},
		{"ProductName", displayName},
		{"ProductVersion", version},
	} {
		strs = append(strs, infoBlock(s[0], true, utf16z(s[1])))
	}
	high, low := uint32(major)<<16|uint32(minor), uint32(patch)<<16
	var fixed, lang bytes.Buffer
	writeLE(&fixed, uint32(0xFEEF04BD), uint32(0x00010000), // 标记、结构的版本
		high, low, high, low, // 文件版本、产品版本
		uint32(0x3F), uint32(0), // 标志：都没有
		uint32(0x00040004), uint32(1), uint32(0), // Windows 的程序
		uint32(0), uint32(0)) // 日期不用
	writeLE(&lang, uint16(langChinese), uint16(codeUnicode))
	return infoBlock("VS_VERSION_INFO", false, fixed.Bytes(),
		infoBlock("StringFileInfo", true, nil,
			infoBlock(fmt.Sprintf("%04x%04x", langChinese, codeUnicode), true, nil, strs...)),
		infoBlock("VarFileInfo", true, nil,
			infoBlock("Translation", false, lang.Bytes()))), nil
}

// infoBlock 是版本信息里的一块。开头是整块的长度、值的长度、类型（1 是文字）和名字，然后是值，再套着更小的块。
// 值和小块都从 4 的倍数开始；文字的长度按字数算，其他的按字节算。
func infoBlock(key string, text bool, value []byte, children ...[]byte) []byte {
	n, typ := len(value), 0
	if text {
		n, typ = len(value)/2, 1
	}
	var b bytes.Buffer
	writeLE(&b, uint16(0), uint16(n), uint16(typ))
	b.Write(utf16z(key))
	for _, part := range append([][]byte{value}, children...) {
		if len(part) > 0 {
			b.Write(make([]byte, -b.Len()&3))
			b.Write(part)
		}
	}
	binary.LittleEndian.PutUint16(b.Bytes(), uint16(b.Len()))
	return b.Bytes()
}

// utf16z 是以 0 结尾的 UTF-16 文字。
func utf16z(s string) []byte {
	var b bytes.Buffer
	writeLE(&b, utf16.Encode([]rune(s+"\x00")))
	return b.Bytes()
}
