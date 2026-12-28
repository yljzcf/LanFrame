package platform

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Stray：Windows 版放在哪里都能用、能更新，不用挪。
func Stray() bool { return false }

// OtherCopies 是这台电脑上除了正在运行的这份以外，还放着的本程序：和它放在一起的，还有“下载”里的。
// 版本从文件里读，不看文件名：自动更新是原地换掉内容，文件名还是原来的版本号。
func OtherCopies() []Copy {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	mine, err := os.Stat(exe)
	if err != nil {
		return nil
	}
	dirs := []string{filepath.Dir(exe)}
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DONT_VERIFY); err == nil && p != dirs[0] {
		dirs = append(dirs, p)
	}
	var out []Copy
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if ok, _ := filepath.Match(appID+"*.exe", e.Name()); !ok || !e.Type().IsRegular() {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if st, err := os.Stat(path); err != nil || os.SameFile(st, mine) {
				continue
			}
			ver, err := exeVersion(path)
			if err != nil {
				log.Printf("读不出 %s 的版本，不动它：%v", path, err)
				continue
			}
			out = append(out, Copy{path, ver})
		}
	}
	return out
}

// exeVersion 读 .exe 里写着的版本（见 tools/appicon/versioninfo.go），不是本程序的返回错误。
func exeVersion(path string) (string, error) {
	var zero windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &zero)
	if err != nil {
		return "", err
	}
	info := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&info[0])); err != nil {
		return "", err
	}
	var n uint32
	var name *uint16
	if err := windows.VerQueryValue(unsafe.Pointer(&info[0]), `\StringFileInfo\080404b0\InternalName`, unsafe.Pointer(&name), &n); err != nil {
		return "", err
	}
	if n == 0 || windows.UTF16PtrToString(name) != appID {
		return "", errors.New("不是本程序")
	}
	var v *windows.VS_FIXEDFILEINFO
	if err := windows.VerQueryValue(unsafe.Pointer(&info[0]), `\`, unsafe.Pointer(&v), &n); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d.%d.%d", v.FileVersionMS>>16, v.FileVersionMS&0xffff, v.FileVersionLS>>16), nil
}
