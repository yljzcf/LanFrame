package platform

import (
	"context"
	"syscall"
	"unsafe"
)

// ShowError 用系统的提示框显示错误。
func ShowError(title, msg string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	const mbIconError = 0x10
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbIconError)
}

// Ask 用系统的提示框问用户，点了 ok 返回 true。会一直等到用户回答，或者 ctx 取消（这时收掉提示框，返回 false）。
// 系统提示框的按钮只能是"是""否"，各是什么意思写在内容里。
func Ask(ctx context.Context, title, msg, ok, later string) bool {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg + "\n\n点“是”" + ok + "，点“否”" + later + "。")
	const (
		mbYesNo         = 0x4
		mbIconInfo      = 0x40
		mbSetForeground = 0x10000
		mbTopmost       = 0x40000
		idYes           = 6
		idNo            = 7
		wmCommand       = 0x111
	)
	user32 := syscall.NewLazyDLL("user32.dll")
	stop := context.AfterFunc(ctx, func() { // 找到自己的提示框，替用户点"否"
		class, _ := syscall.UTF16PtrFromString("#32770")
		if h, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(t))); h != 0 {
			user32.NewProc("PostMessageW").Call(h, wmCommand, idNo, 0)
		}
	})
	defer stop()
	r, _, _ := user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)),
		mbYesNo|mbIconInfo|mbSetForeground|mbTopmost)
	return r == idYes && ctx.Err() == nil
}
