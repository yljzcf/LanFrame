package platform

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <string.h>

// ask 弹出系统的提示框，不用程序自己有窗口，会显示在别的窗口前面。icon 是图标文件的路径，没有就给空的。
// 提示框由系统显示，程序退出后它还会留着，所以要能收掉（closeAsk）。
static CFUserNotificationRef ask(const char *title, const char *msg, const char *ok, const char *later, const char *icon) {
	CFStringRef t = CFStringCreateWithCString(NULL, title, kCFStringEncodingUTF8);
	CFStringRef m = CFStringCreateWithCString(NULL, msg, kCFStringEncodingUTF8);
	CFStringRef o = CFStringCreateWithCString(NULL, ok, kCFStringEncodingUTF8);
	CFStringRef l = CFStringCreateWithCString(NULL, later, kCFStringEncodingUTF8);
	CFURLRef u = icon[0] ? CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)icon, strlen(icon), false) : NULL;
	CFMutableDictionaryRef d = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	if (t) CFDictionarySetValue(d, kCFUserNotificationAlertHeaderKey, t);
	if (m) CFDictionarySetValue(d, kCFUserNotificationAlertMessageKey, m);
	if (o) CFDictionarySetValue(d, kCFUserNotificationDefaultButtonTitleKey, o);
	if (l) CFDictionarySetValue(d, kCFUserNotificationAlternateButtonTitleKey, l);
	if (u) CFDictionarySetValue(d, kCFUserNotificationIconURLKey, u);
	SInt32 err = 0;
	CFUserNotificationRef n = CFUserNotificationCreate(NULL, 0, kCFUserNotificationNoteAlertLevel, &err, d);
	CFRelease(d);
	if (u) CFRelease(u);
	if (t) CFRelease(t);
	if (m) CFRelease(m);
	if (o) CFRelease(o);
	if (l) CFRelease(l);
	return n;
}

// waitAsk 等一小会儿：-1 还没回答，1 点了第一个按钮，0 点了别的。
static int waitAsk(CFUserNotificationRef n) {
	CFOptionFlags answer = 0;
	if (CFUserNotificationReceiveResponse(n, 0.2, &answer) != 0) return -1;
	return (answer & 0x3) == kCFUserNotificationDefaultResponse;
}

static void closeAsk(CFUserNotificationRef n, int cancel) {
	if (cancel) CFUserNotificationCancel(n);
	CFRelease(n);
}
*/
import "C"

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"
)

// ShowError 用系统的提示框显示错误。
func ShowError(title, msg string) {
	q := func(s string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"` }
	exec.Command("osascript", "-e", "display alert "+q(title)+" message "+q(msg)+" as critical").Run()
}

// Ask 用系统的提示框问用户，两个按钮是 ok 和 later，点了 ok 返回 true。
// 会一直等到用户回答，或者 ctx 取消（这时收掉提示框，返回 false）。
func Ask(ctx context.Context, title, msg, ok, later string) bool {
	runtime.LockOSThread() // 提示框的回答要在弹出它的那个线程上等
	defer runtime.UnlockOSThread()
	icon := ""
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(filepath.Dir(exe)), "Resources", "AppIcon.icns")
		if _, err := os.Stat(p); err == nil {
			icon = p
		}
	}
	var args [5]*C.char
	for i, s := range []string{title, msg, ok, later, icon} {
		args[i] = C.CString(s)
		defer C.free(unsafe.Pointer(args[i]))
	}
	n := C.ask(args[0], args[1], args[2], args[3], args[4])
	if n == 0 {
		return false
	}
	for ctx.Err() == nil {
		if r := C.waitAsk(n); r >= 0 {
			C.closeAsk(n, 0)
			return r == 1
		}
	}
	C.closeAsk(n, 1)
	return false
}
