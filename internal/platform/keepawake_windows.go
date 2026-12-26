package platform

import (
	"runtime"
	"syscall"
)

// KeepAwake 在程序运行期间阻止 Windows 空闲睡眠，同事才能一直看得到这边的文件。
// SetThreadExecutionState 只对调用它的线程有效，线程没了就不算数了，所以占住一个线程一直不放。
func KeepAwake() {
	go func() {
		runtime.LockOSThread()
		const esContinuous, esSystemRequired = 0x80000000, 0x00000001
		syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState").Call(uintptr(esContinuous | esSystemRequired))
		select {}
	}()
}
