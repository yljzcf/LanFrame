package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 日志太大了就换一个新的，运行中也换；第二次双击的那个进程只写，不换。
func TestLogTurns(t *testing.T) {
	setVar(t, &maxLog, 1000)
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	path, old := filepath.Join(dir, "log.txt"), filepath.Join(dir, "log.old.txt")
	regressionCheck(t, os.WriteFile(path, []byte(strings.Repeat("旧", 500)+"\n"), 0o644))
	second := openLog(dir)
	log.Print("第二次双击")
	if fileExists(old) || !strings.HasSuffix(readFile(t, path), "第二次双击\n") {
		t.Fatal("还没占住端口的，只能接着写")
	}
	second.f.Close()

	l := openLog(dir)
	l.own()
	log.Print("启动了")
	if s := readFile(t, path); !fileExists(old) || !strings.HasSuffix(s, "启动了\n") || strings.Contains(s, "旧") {
		t.Fatalf("启动时太大了应该换：%d 字节", len(s))
	}
	for range 60 {
		log.Print("运行中一直在写日志")
	}
	log.Print("最后一行")
	s, o := readFile(t, path), readFile(t, old)
	if len(s) > 1200 || len(o) > 1200 || !strings.Contains(s, "最后一行") || strings.Contains(o, "旧旧") {
		t.Errorf("运行中太大了也应该换：%d %d", len(s), len(o))
	}
	l.f.Close()
}
