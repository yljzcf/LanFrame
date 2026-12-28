package platform

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
)

// 解析 Windows 的监听表：端口是网络字节序，行数写得比实际多时不越界。
func TestListenersOn(t *testing.T) {
	row := func(v6 bool, port uint16, pid uint32) []byte {
		b, portAt, pidAt := make([]byte, 24), 8, 20
		if v6 {
			b, portAt, pidAt = make([]byte, 56), 20, 52
		}
		binary.BigEndian.PutUint16(b[portAt:], port)
		binary.LittleEndian.PutUint32(b[pidAt:], pid)
		return b
	}
	for _, v6 := range []bool{false, true} {
		table := slices.Concat([]byte{3, 0, 0, 0}, row(v6, 80, 7), row(v6, 28380, 4321), row(v6, 28381, 9), make([]byte, 100))
		if got := listenersOn(table, v6, 28380); !slices.Equal(got, []uint32{4321}) {
			t.Errorf("v6=%v：%v", v6, got)
		}
		if got := listenersOn(table, v6, 443); got != nil {
			t.Errorf("没有人在用的端口：%v", got)
		}
		table[0] = 200
		if got := listenersOn(table, v6, 28381); !slices.Equal(got, []uint32{9}) {
			t.Errorf("行数写多了也不能越界：%v", got)
		}
	}
	if listenersOn(nil, false, 80) != nil {
		t.Error("空的表")
	}
}

// 请另一个进程退出：名字对不上的不动；对得上的正常收尾，不是被强行结束。
func TestQuitListener(t *testing.T) {
	if os.Getenv("LISTEN_FOR_TEST") != "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(3)
		}
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, syscall.SIGTERM)
		fmt.Println(ln.Addr().(*net.TCPAddr).Port)
		<-stop
		os.Exit(42) // 收好尾才退出的记号
	}
	if runtime.GOOS != "darwin" {
		t.Skip("只在 Mac 上能请对方正常退出")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestQuitListener$")
	cmd.Env = append(os.Environ(), "LISTEN_FOR_TEST=1")
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var port int
	if _, err := fmt.Fscan(out, &port); err != nil {
		t.Fatal(err)
	}
	if err := QuitListener(port, "别的程序"); err == nil {
		t.Error("名字对不上的不能动")
	}
	if err := QuitListener(port, filepath.Base(os.Args[0])); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("没有退出")
	}
	if code := cmd.ProcessState.ExitCode(); code != 42 {
		t.Errorf("应该是自己收好尾退出的：%d", code)
	}
	if err := QuitListener(port, filepath.Base(os.Args[0])); err == nil {
		t.Error("端口上已经没有人了")
	}
}
