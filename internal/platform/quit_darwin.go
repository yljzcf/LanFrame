package platform

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// QuitListener 请在本机 port 端口上监听的程序退出，和关机时系统叫它退出一样，它会先收好尾。
// name 是它程序文件名的开头，对不上的不动。只是请它退出，不等它退完。
func QuitListener(port int, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-t", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN").Output()
	if err != nil {
		return fmt.Errorf("查不到谁在用端口 %d：%w", port, err)
	}
	found := false
	for _, id := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(id)
		if err != nil {
			continue
		}
		exe, err := exec.CommandContext(ctx, "/bin/ps", "-p", id, "-o", "comm=").Output()
		if err != nil || !strings.HasPrefix(filepath.Base(strings.TrimSpace(string(exe))), name) {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
			return err
		}
		found = true
	}
	if !found {
		return errors.New("在用这个端口的不是要找的程序")
	}
	return nil
}
