package platform

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// QuitListener 结束在本机 port 端口上监听的程序。没有窗口的程序在 Windows 上没法请它自己退出，只能直接结束：
// 设置、批注都是写完才换上的，不会坏，最多丢掉最后两秒的传输进度。
// 程序文件用户可能改过名，所以不看 name，调用之前要先问清楚端口上是谁；同时有几个程序在用这个端口时不动。
func QuitListener(port int, name string) error {
	pids := map[uint32]bool{}
	for _, v6 := range []bool{false, true} { // 监听所有地址的，只出现在 IPv6 的表里
		table, err := tcpListeners(v6)
		if err != nil {
			return err
		}
		for _, pid := range listenersOn(table, v6, port) {
			pids[pid] = true
		}
	}
	if len(pids) != 1 {
		return fmt.Errorf("在用端口 %d 的程序有 %d 个，不知道该退出哪个", port, len(pids))
	}
	for pid := range pids {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		return windows.TerminateProcess(h, 0)
	}
	return nil
}

// tcpListeners 是系统里所有正在监听的 TCP 端口和它们的进程，格式见 listenersOn。
func tcpListeners(v6 bool) ([]byte, error) {
	const ownerPIDListener = 3 // TCP_TABLE_OWNER_PID_LISTENER
	family := uintptr(windows.AF_INET)
	if v6 {
		family = windows.AF_INET6
	}
	size := uint32(16 << 10)
	for range 5 { // 两次调用之间又多了几个的话，要的地方会变大
		buf := make([]byte, size)
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, family, ownerPIDListener, 0)
		switch windows.Errno(r) {
		case windows.ERROR_SUCCESS:
			return buf, nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			continue
		}
		return nil, windows.Errno(r)
	}
	return nil, errors.New("读不出正在监听的端口")
}
