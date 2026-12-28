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

// sysApps 是 Mac 系统的“应用程序”。开发测试时用 -ldflags "-X lanreview/internal/platform.sysApps=临时目录" 换掉。
var sysApps = "/Applications"

// macInstalled 判断 .app 是不是放在“应用程序”里（系统的，或者个人文件夹下的）。
func macInstalled(app, home string) bool {
	dir := filepath.Dir(app)
	return dir == sysApps || dir == filepath.Join(home, "Applications")
}

// macLoose 判断 .app 是不是在平时放程序、放下载的地方：“应用程序”、桌面、文稿，和“下载”里的任何一层。
// 别处的多半是有意留着的，比如开发时编译出来的，不算。
func macLoose(app, home string) bool {
	dir := filepath.Dir(app)
	return macInstalled(app, home) || slices.Contains([]string{filepath.Join(home, "Desktop"), filepath.Join(home, "Documents")}, dir) ||
		strings.HasPrefix(dir+"/", filepath.Join(home, "Downloads")+"/")
}

// macMoved 判断 .app 是不是被系统挪到只读的临时位置运行：从网上下载的、没有用访达拖到别处就直接打开，都会这样。
// 这个位置退出后就没有了。
func macMoved(app string) bool { return strings.Contains(app, "/AppTranslocation/") }

// macStray 判断 .app 是不是还没放进“应用程序”：在桌面、文稿、“下载”里，或者从那里打开、被系统挪走了。
func macStray(app, home string) bool {
	return macMoved(app) || macLoose(app, home) && !macInstalled(app, home)
}
