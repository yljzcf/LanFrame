package platform

import (
	"path/filepath"
	"slices"
	"strings"
)

// Copy 是这台电脑上装着的一份本程序。
type Copy struct {
	Path    string // Mac 是 .app，Windows 是 .exe
	Version string
}

// macInstalled 判断 .app 是不是放在“应用程序”里（系统的，或者个人文件夹下的）。
func macInstalled(app, home string) bool {
	dir := filepath.Dir(app)
	return dir == "/Applications" || dir == filepath.Join(home, "Applications")
}

// macLoose 判断 .app 是不是在平时放程序、放下载的地方：“应用程序”、桌面、文稿，和“下载”里的任何一层。
// 别处的多半是有意留着的，比如开发时编译出来的，不算。
func macLoose(app, home string) bool {
	dir := filepath.Dir(app)
	return macInstalled(app, home) || slices.Contains([]string{filepath.Join(home, "Desktop"), filepath.Join(home, "Documents")}, dir) ||
		strings.HasPrefix(dir+"/", filepath.Join(home, "Downloads")+"/")
}
