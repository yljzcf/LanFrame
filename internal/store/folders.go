package store

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// 系统文件夹：个人文件夹、桌面、文稿、整个网盘、整个磁盘这些。里面有用户的各种私人文件，不能直接当共享文件夹，
// 不然会全部开放给同事，原有的东西还会被挪进“分享”。

// folder 是一个系统文件夹：位置，和给用户看的名字。
type folder struct{ path, label string }

// homeFolders 是个人文件夹下的系统文件夹。真实的文件夹名是英文，中文 Windows 只有放进 OneDrive 以后才用中文名（cloud）。
var homeFolders = []struct{ name, cloud, label string }{
	{"Desktop", "桌面", "桌面"}, {"Documents", "文档", documentsLabel}, {"Downloads", "下载", "下载"},
	{"Movies", "影片", "影片"}, {"Videos", "视频", "视频"}, {"Pictures", "图片", "图片"}, {"Music", "音乐", "音乐"},
}

// SystemFolder 判断一个文件夹是不是系统文件夹，是的话返回给用户看的名字。只比较路径，不去读里面的东西。
func SystemFolder(dir string) string {
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	if parent == dir || (runtime.GOOS == "darwin" && parent == "/Volumes") {
		return "整个磁盘"
	}
	home, _ := os.UserHomeDir()
	// 系统说的真实位置在前：开了 OneDrive 备份，或者挪到别的盘以后，它们不在个人文件夹下面
	folders := knownFolders()
	if home != "" {
		for _, f := range homeFolders {
			folders = append(folders, folder{filepath.Join(home, f.name), f.label})
		}
	}
	for _, f := range folders {
		// 把桌面挪到别的盘、再链接回来的，两头都算桌面
		if real, err := filepath.EvalSymlinks(f.path); samePath(f.path, dir) || (err == nil && samePath(real, dir)) {
			return "“" + f.label + "”"
		}
	}
	switch {
	case samePath(home, dir):
		return "个人文件夹"
	case isOneDrive(home, dir):
		return "“OneDrive”"
	case isOneDrive(home, parent):
		for _, f := range homeFolders {
			if name := filepath.Base(dir); strings.EqualFold(name, f.name) || name == f.cloud {
				return "“" + f.label + "”"
			}
		}
	}
	return ""
}

// isOneDrive 判断一个文件夹是不是 OneDrive 的根：一般在个人文件夹下，公司账号的叫“OneDrive - 公司名”；
// 挪过地方的，Windows 把位置放在环境变量里。
func isOneDrive(home, dir string) bool {
	const name = "OneDrive"
	if base := filepath.Base(dir); samePath(home, filepath.Dir(dir)) && len(base) >= len(name) && strings.EqualFold(base[:len(name)], name) {
		return true
	}
	return slices.ContainsFunc([]string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"}, func(env string) bool {
		return samePath(os.Getenv(env), dir)
	})
}

// samePath 比较两个路径，不分大小写（Win 和 Mac 的磁盘默认都不分）。空的和谁都不一样。
func samePath(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// DesktopDir 是桌面的真实位置。
func DesktopDir() string {
	for _, f := range knownFolders() {
		if f.label == "桌面" {
			return f.path
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Desktop")
}
