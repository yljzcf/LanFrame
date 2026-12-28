//go:build !darwin && !windows

package platform

import "errors"

const NotesAtOnce = 3

func StartNotes(click func(id string)) bool { return false }

func NotesState() PermState { return "" }

func AskNotes() {}

func PostNote(n Note) error { return errors.New("这个系统上不能弹通知") }
