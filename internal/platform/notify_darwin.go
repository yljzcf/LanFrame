package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework UserNotifications
#include <stdlib.h>

// 都在 notify_darwin.m 里：要让系统回头调用 Go（noteClicked）的时候，这里只能写声明
int notesStart(void);
int notesState(void);
void notesAsk(void);
char *notesPost(const char *ident, const char *title, const char *sub, const char *body);
*/
import "C"

import (
	"errors"
	"unsafe"
)

// NotesAtOnce 是一下子来了好几条时，最多分开弹几条，再多就合成一条。
const NotesAtOnce = 3

var onNote func(id string)

//export noteClicked
func noteClicked(id *C.char) { go onNote(C.GoString(id)) }

// StartNotes 接上系统通知。不是从 .app 里运行的（开发、测试时）系统不让弹，返回 false。
func StartNotes(click func(id string)) bool {
	onNote = click
	return C.notesStart() != 0
}

// NotesState 看用户让不让弹：没问过、还没回答是 PermUnknown。
func NotesState() PermState {
	switch C.notesState() {
	case 1:
		return PermDenied
	case 2:
		return PermOK
	}
	return PermUnknown
}

// AskNotes 让系统问用户让不让弹，不等他回答。系统只问一次，回答过的不会再弹出来。
func AskNotes() { C.notesAsk() }

// PostNote 弹一条系统通知。
func PostNote(n Note) error {
	var args [4]*C.char
	for i, s := range []string{n.ID, n.Title, n.Sub, n.Body} {
		args[i] = C.CString(s)
		defer C.free(unsafe.Pointer(args[i]))
	}
	if msg := C.notesPost(args[0], args[1], args[2], args[3]); msg != nil {
		defer C.free(unsafe.Pointer(msg))
		return errors.New(C.GoString(msg))
	}
	return nil
}
