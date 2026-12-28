package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>

// appCopies 是系统登记过的、标识是 bundleID 的所有 .app，一行一个，用完要 free。
// 问的是系统的登记，不用自己去翻文件夹，所以不会让系统弹出“想访问下载文件夹”的询问。
static char *appCopies(const char *bundleID) {
	@autoreleasepool {
		NSMutableString *out = [NSMutableString string];
		for (NSURL *url in [[NSWorkspace sharedWorkspace] URLsForApplicationsWithBundleIdentifier:[NSString stringWithUTF8String:bundleID]])
			[out appendFormat:@"%@\n", url.path];
		return strdup(out.UTF8String);
	}
}
*/
import "C"

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"
)

// selfApp 是正在运行的 .app，和个人文件夹。不是从 .app 里运行的，ok 是 false。
func selfApp() (app, home string, ok bool) {
	exe, err := os.Executable()
	home, herr := os.UserHomeDir()
	app, ok = strings.CutSuffix(exe, "/Contents/MacOS/"+filepath.Base(exe))
	return app, home, ok && err == nil && herr == nil
}

// Stray 判断正在运行的 .app 是不是还没放进“应用程序”，见 macStray。
func Stray() bool {
	app, home, ok := selfApp()
	return ok && macStray(app, home)
}

// OtherCopies 是这台电脑上除了正在运行的这份以外，还装着的本程序。正在运行的不在“应用程序”里时不找：
// 从“下载”里直接打开的只是临时用一下，不能反过来把装好的那份当成多余的。
func OtherCopies() []Copy {
	self, home, ok := selfApp()
	if !ok || !macInstalled(self, home) {
		return nil
	}
	mine, err := os.Stat(self)
	if err != nil {
		return nil
	}
	var out []Copy
	for _, app := range registeredApps(launchAgentLabel) { // 和 .app 的 CFBundleIdentifier 一样
		if !macLoose(app, home) {
			continue
		}
		// 在“下载”里的，第一次读时系统会问用户，原因写在 Info.plist 的 NSDownloadsFolderUsageDescription 里
		if st, err := os.Stat(app); err != nil || os.SameFile(st, mine) {
			continue
		}
		ver, err := appVersion(app)
		if err != nil {
			log.Printf("读不出 %s 的版本，不动它：%v", app, err)
			continue
		}
		out = append(out, Copy{app, ver})
	}
	return out
}

// registeredApps 是系统登记过的、标识是 id 的所有 .app 的位置。
func registeredApps(id string) []string {
	s := C.CString(id)
	defer C.free(unsafe.Pointer(s))
	list := C.appCopies(s)
	defer C.free(unsafe.Pointer(list))
	return strings.FieldsFunc(C.GoString(list), func(r rune) bool { return r == '\n' })
}

func appVersion(app string) (string, error) {
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", filepath.Join(app, "Contents", "Info.plist")).Output()
	return strings.TrimSpace(string(out)), err
}
