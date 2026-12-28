package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
)

// logFile 是配置目录里的 log.txt。程序没有命令行窗口，出了问题靠它排查，崩溃时的信息也写在里面。
// 超过 maxLog 就换一个新的，上一个留成 log.old.txt。
type logFile struct {
	path string

	mu   sync.Mutex
	f    *os.File
	size int64
	ours bool // 见 own
}

var maxLog int64 = 5 << 20

// openLog 把日志写到配置目录的 log.txt。
func openLog(dir string) *logFile {
	l := &logFile{path: filepath.Join(dir, "log.txt")}
	l.open()
	// 文件放在前面：没有命令行窗口时写 stderr 会失败，但不影响写文件
	log.SetOutput(io.MultiWriter(l, os.Stderr))
	return l
}

func (l *logFile) open() {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	l.f = f
	if st, err := f.Stat(); err == nil {
		l.size = st.Size()
	}
	if l.ours {
		debug.SetCrashOutput(f, debug.CrashOptions{})
	}
}

// own 在占住端口、确定由这个进程运行以后调用。第二次双击时，那个进程也会往里写一两行，它不能把正在用的换掉。
func (l *logFile) own() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return
	}
	l.ours = true
	debug.SetCrashOutput(l.f, debug.CrashOptions{})
	l.turnLocked()
}

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return len(p), nil
	}
	l.turnLocked()
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// turnLocked 太大了就换一个新的。
func (l *logFile) turnLocked() {
	if !l.ours || l.size <= maxLog {
		return
	}
	debug.SetCrashOutput(nil, debug.CrashOptions{}) // 它也拿着这个文件，Windows 上不放开就改不了名
	l.f.Close()
	l.f = nil
	err := os.Rename(l.path, filepath.Join(filepath.Dir(l.path), "log.old.txt"))
	l.open()
	if err != nil {
		l.size = 0 // 没换成，接着写原来的，再攒这么多才又试一次
	}
}
