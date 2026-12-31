package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

var le = binary.LittleEndian

// readResources 按 PE/COFF 规范读资源段：三层目录（类型 → 编号 → 语言），最底层指向数据。
// base 是数据地址从哪里算起：目标文件里是 0，链接好的程序里是段的地址。返回 [类型, 编号] -> 数据。
func readResources(t *testing.T, sect []byte, base uint32) map[[2]uint32][]byte {
	t.Helper()
	const subdir = 0x80000000
	out := map[[2]uint32][]byte{}
	// entries 是一层目录里的条目，编号必须从小到大排，系统是按二分法找的
	entries := func(at uint32) (list [][2]uint32) {
		at &^= subdir
		if names := le.Uint16(sect[at+12:]); names != 0 {
			t.Fatalf("目录 %#x 里不应该有按名字的条目", at)
		}
		for i := range uint32(le.Uint16(sect[at+14:])) {
			e := sect[at+16+8*i:]
			id, target := le.Uint32(e), le.Uint32(e[4:])
			if i > 0 && id <= list[i-1][0] {
				t.Fatalf("目录 %#x 里的编号没有从小到大排", at)
			}
			list = append(list, [2]uint32{id, target})
		}
		return list
	}
	for _, typ := range entries(0) {
		if typ[1]&subdir == 0 {
			t.Fatalf("类型 %d 应该指向下一层目录", typ[0])
		}
		for _, id := range entries(typ[1]) {
			langs := entries(id[1])
			if id[1]&subdir == 0 || len(langs) != 1 || langs[0][1]&subdir != 0 {
				t.Fatalf("资源 %d/%d 的目录不对", typ[0], id[0])
			}
			e := sect[langs[0][1]:]
			at, n := le.Uint32(e)-base, le.Uint32(e[4:])
			if int(at+n) > len(sect) || at%4 != 0 {
				t.Fatalf("资源 %d/%d 的数据在 %#x、长 %d，不在段里或者没有对齐", typ[0], id[0], at, n)
			}
			out[[2]uint32{typ[0], id[0]}] = sect[at : at+n]
		}
	}
	return out
}

// info 是版本信息里的一块。
type info struct {
	key      string
	value    []byte
	children []info
}

// readInfo 按微软文档读版本信息里的一块，长度要正好对得上。返回这一块和它占的字节数（到下一个 4 的倍数）。
func readInfo(t *testing.T, b []byte) (info, int) {
	t.Helper()
	align := func(n int) int { return (n + 3) &^ 3 }
	size, n, text := int(le.Uint16(b)), int(le.Uint16(b[2:])), le.Uint16(b[4:]) == 1
	if size < 8 || size > len(b) {
		t.Fatalf("一块的长度是 %d，剩下只有 %d", size, len(b))
	}
	if text {
		n *= 2
	}
	b = b[:size]
	var x info
	at := 6
	for ; le.Uint16(b[at:]) != 0; at += 2 {
		x.key += string(rune(le.Uint16(b[at:])))
	}
	at = align(at + 2)
	if n > 0 {
		x.value = b[at : at+n]
		at += n
	}
	for at = align(at); at < size; {
		c, used := readInfo(t, b[at:])
		x.children = append(x.children, c)
		at += used
	}
	return x, align(size)
}

// text 是以 0 结尾的 UTF-16 文字。
func text(t *testing.T, b []byte) string {
	t.Helper()
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le.Uint16(b[2*i:])
	}
	if len(u) == 0 || u[len(u)-1] != 0 {
		t.Fatalf("文字没有以 0 结尾：%x", b)
	}
	return string(utf16.Decode(u[:len(u)-1]))
}

// checkResources 看程序里的图标和版本信息对不对。
func checkResources(t *testing.T, res map[[2]uint32][]byte) {
	t.Helper()
	root, _ := readInfo(t, res[[2]uint32{16, 1}])
	if root.key != "VS_VERSION_INFO" || len(root.value) != 52 || len(root.children) != 2 {
		t.Fatalf("版本信息的最外层不对：%q，值长 %d，里面 %d 块", root.key, len(root.value), len(root.children))
	}
	fixed := root.value
	if le.Uint32(fixed) != 0xFEEF04BD || le.Uint32(fixed[4:]) != 0x10000 {
		t.Fatalf("版本信息的标记不对：%x", fixed[:8])
	}
	for at, what := range map[int]string{8: "文件版本", 16: "产品版本"} { // 12.3.456.0，每段 16 位，高位在前
		if hi, lo := le.Uint32(fixed[at:]), le.Uint32(fixed[at+4:]); hi != 12<<16|3 || lo != 456<<16 {
			t.Errorf("%s不对：%x %x", what, hi, lo)
		}
	}
	if le.Uint32(fixed[32:]) != 0x40004 || le.Uint32(fixed[36:]) != 1 {
		t.Errorf("应该是 Windows 的程序：%x", fixed[32:40])
	}

	strs, vars := root.children[0], root.children[1]
	if strs.key != "StringFileInfo" || len(strs.children) != 1 || vars.key != "VarFileInfo" || len(vars.children) != 1 {
		t.Fatalf("版本信息的两块不对：%q %q", strs.key, vars.key)
	}
	// 系统先从 Translation 拿到语言和编码，再拼成名字去找对应的那组文字，两边要对得上
	table, tr := strs.children[0], vars.children[0]
	if tr.key != "Translation" || !bytes.Equal(tr.value, []byte{0x04, 0x08, 0xB0, 0x04}) || table.key != "080404b0" {
		t.Fatalf("语言不对：%q %x，文字那组叫 %q", tr.key, tr.value, table.key)
	}
	got := map[string]string{}
	for _, s := range table.children {
		got[s.key] = text(t, s.value)
	}
	for k, want := range map[string]string{
		"FileDescription": "资产与审片", "ProductName": "资产与审片", "FileVersion": "12.3.456", "ProductVersion": "12.3.456",
		"InternalName": "lan-video-review", "OriginalFilename": "lan-video-review.exe", "CompanyName": "LanFrame",
	} {
		if got[k] != want {
			t.Errorf("%s 是 %q，应该是 %q", k, got[k], want)
		}
	}

	group := res[[2]uint32{14, 1}]
	if len(group) != 6+14*len(windowsIconSizes) {
		t.Fatalf("图标组的长度不对：%d", len(group))
	}
	for i, size := range windowsIconSizes {
		e := group[6+14*i:]
		img := res[[2]uint32{3, uint32(le.Uint16(e[12:]))}]
		if int(e[0]) != size%256 || int(le.Uint32(e[8:])) != len(img) || len(img) == 0 {
			t.Errorf("%d 像素的图标对不上", size)
		}
	}
	if img, err := png.Decode(bytes.NewReader(res[[2]uint32{3, 7}])); err != nil || img.Bounds().Dx() != 256 {
		t.Errorf("最大的图标应该是 256 像素的 PNG：%v", err)
	}
}

func TestWindowsResources(t *testing.T) {
	if _, err := windowsSyso(""); err == nil {
		t.Error("没给版本号应该报错")
	}
	syso, err := windowsSyso("12.3.456")
	if err != nil {
		t.Fatal(err)
	}
	obj, err := pe.NewFile(bytes.NewReader(syso))
	if err != nil {
		t.Fatal(err)
	}
	sect := obj.Section(".rsrc")
	data, err := sect.Data()
	if err != nil || obj.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		t.Fatalf("目标文件不对：%#x %v", obj.Machine, err)
	}
	res := readResources(t, data, 0)
	if len(res) != len(windowsIconSizes)+2 || len(sect.Relocs) != len(res) {
		t.Fatalf("应该有 %d 个资源，每个一处重定位，实际 %d 个、%d 处", len(windowsIconSizes)+2, len(res), len(sect.Relocs))
	}
	checkResources(t, res)
}

// 真的编译一个 Windows 程序，看资源链接进去以后还对不对。
func TestLinkedResources(t *testing.T) {
	dir := t.TempDir()
	syso, err := windowsSyso("12.3.456")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"go.mod": []byte("module x\n"), "main.go": []byte("package main\n\nfunc main() {}\n"), "rsrc_windows_amd64.syso": syso,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "build", "-o", "x.exe", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译失败：%v %s", err, out)
	}
	exe, err := pe.Open(filepath.Join(dir, "x.exe"))
	if err != nil {
		t.Fatal(err)
	}
	defer exe.Close()
	sect := exe.Section(".rsrc")
	if sect == nil {
		t.Fatal("程序里没有资源段")
	}
	data, err := sect.Data()
	if err != nil {
		t.Fatal(err)
	}
	dirEntry := exe.OptionalHeader.(*pe.OptionalHeader64).DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_RESOURCE]
	if dirEntry.VirtualAddress != sect.VirtualAddress || dirEntry.Size == 0 {
		t.Fatalf("程序头里没有指到资源段：%+v，段在 %#x", dirEntry, sect.VirtualAddress)
	}
	checkResources(t, readResources(t, data, sect.VirtualAddress))
}
