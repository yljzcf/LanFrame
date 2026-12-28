package platform

import (
	"errors"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows 的通知要有一个托盘图标才弹得出来，借托盘库（fyne.io/systray）建好的那一个：找到它的窗口，用同一个图标编号弹；
// 用户点了通知，消息也发到那个窗口，托盘库不认得，所以在它前面加一层自己的处理。

// NotesAtOnce：几条一起来时合成一条。系统只告诉程序“通知被点了”，不说是哪一条，分开弹会认错。
const NotesAtOnce = 1

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procFindWindowEx     = user32.NewProc("FindWindowExW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc   = user32.NewProc("CallWindowProcW")
	procShellNotifyIcon  = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")

	noteWindow  windows.HWND // 托盘库的窗口
	noteWndProc uintptr      // 托盘库自己的消息处理
	noteFailed  atomic.Bool  // 上一条没弹出来

	noteMu   sync.Mutex
	noteLast string // 最近弹的那一条
)

const (
	trayClass   = "SystrayClass" // 托盘库的窗口类名、图标编号、图标消息，见它的 systray_windows.go
	trayIconID  = 100
	trayMessage = 0x0400 + 1

	balloonClicked = 0x0400 + 5 // NIN_BALLOONUSERCLICK
	nimModify      = 1
	nifInfo        = 0x10
	niifQuiet      = 0x80 // 用户开着“专注”时不打扰
)

// notifyIconData 对应 NOTIFYICONDATAW。
type notifyIconData struct {
	size        uint32
	wnd         windows.HWND
	id          uint32
	flags       uint32
	callback    uint32
	icon        windows.Handle
	tip         [128]uint16
	state       uint32
	stateMask   uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloonIcon windows.Handle
}

var _ = [1]int{}[unsafe.Sizeof(notifyIconData{})-976] // 大小和系统的不一样时编译不过

// StartNotes 接上系统通知。要在托盘图标出来以后调用，找不到托盘时返回 false。
func StartNotes(click func(id string)) bool {
	class, _ := windows.UTF16PtrFromString(trayClass)
	for after := uintptr(0); ; {
		h, _, _ := procFindWindowEx.Call(0, after, uintptr(unsafe.Pointer(class)), 0)
		if h == 0 {
			return false
		}
		var pid uint32
		windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
		if pid == windows.GetCurrentProcessId() { // 用同一个托盘库的别的程序，类名也一样
			noteWindow = windows.HWND(h)
			break
		}
		after = h
	}
	proc := windows.NewCallback(func(wnd, msg, w, l uintptr) uintptr {
		if msg == trayMessage && l == balloonClicked {
			noteMu.Lock()
			id := noteLast
			noteMu.Unlock()
			go click(id)
			return 0
		}
		r, _, _ := procCallWindowProc.Call(noteWndProc, wnd, msg, w, l)
		return r
	})
	const gwlpWndProc = ^uintptr(3) // -4
	// 换上的一瞬间就可能有消息来，先记下原来的
	noteWndProc, _, _ = user32.NewProc("GetWindowLongPtrW").Call(uintptr(noteWindow), gwlpWndProc)
	if noteWndProc == 0 {
		return false
	}
	old, _, _ := procSetWindowLongPtr.Call(uintptr(noteWindow), gwlpWndProc, proc)
	return old != 0
}

// NotesState：Windows 不用先问。上一条没弹出来的话算弹不了，网页开着时由浏览器来弹。
func NotesState() PermState {
	if noteFailed.Load() {
		return ""
	}
	return PermOK
}

func AskNotes() {}

// PostNote 弹一条系统通知。
func PostNote(n Note) error {
	d := notifyIconData{wnd: noteWindow, id: trayIconID, flags: nifInfo, infoFlags: niifQuiet}
	d.size = uint32(unsafe.Sizeof(d))
	body := n.Body
	if n.Sub != "" {
		body = n.Sub + "\n" + body
	}
	copy(d.infoTitle[:], clipUTF16(n.Title, len(d.infoTitle)))
	copy(d.info[:], clipUTF16(body, len(d.info)))
	noteMu.Lock()
	noteLast = n.ID
	noteMu.Unlock()
	r, _, _ := procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d)))
	noteFailed.Store(r == 0)
	if r == 0 {
		return errors.New("系统没有接受这条通知")
	}
	return nil
}
