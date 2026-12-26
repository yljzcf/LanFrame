package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func canInstall(exe string) error {
	f, err := os.CreateTemp(filepath.Dir(exe), ".lan-video-review-check-")
	if err != nil {
		return fmt.Errorf("没有权限修改程序所在的文件夹 %s", filepath.Dir(exe))
	}
	f.Close()
	os.Remove(f.Name())
	return nil
}

func install(exe, pkg string) (undo func() error, err error) {
	if err := canInstall(exe); err != nil {
		return nil, err
	}
	return swapExe(exe, pkg)
}

func cleanup(exe string) { cleanExe(exe) }

// Windows 上子进程本来就不随父进程退出。
func detach(cmd *exec.Cmd) {}
