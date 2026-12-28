package update

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

var (
	// ErrBroken：新版本在这台电脑上打不开，已经换回旧版本。
	ErrBroken = errors.New("新版本打不开，已经换回原来的版本")
	// ErrStuck：没更新成，旧版本也没能放回去。正在运行的还能用，但退出后就打不开了。
	ErrStuck = errors.New("没有更新成，也没能换回原来的版本")
)

// current 是正在运行的程序文件的真实路径，测试里换掉。
var current = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return exe, nil
}

// CanInstall 判断能不能自动换上新版本，不能时返回原因（用户能照着做的话）。
func CanInstall() error {
	exe, err := current()
	if err != nil {
		return err
	}
	return canInstall(exe)
}

// replacing 在换新版本时锁着，这时不能清理：换下来的旧程序可能还要换回去。
// 换成功以后不再放开，留给新程序清理，这个进程马上就退出了。
var replacing sync.Mutex

// Replace 用安装包 pkg 换掉正在运行的程序，带着 args 启动新的，再看它 watch 这么久。
// 新的打不开、或者一启动就退出了，就换回旧的，返回 ErrBroken 或者 ErrStuck。
// 正在运行的进程不受影响，要自己退出；换下来的旧程序先留着，等新程序跑起来以后由它调用 Cleanup 清掉。
func Replace(pkg string, args []string, watch time.Duration) error {
	exe, err := current()
	if err != nil {
		return err
	}
	replacing.Lock()
	if err := replace(exe, pkg, args, watch); err != nil {
		replacing.Unlock()
		return err
	}
	return nil
}

func replace(exe, pkg string, args []string, watch time.Duration) error {
	now, undo, err := install(exe, pkg)
	if err != nil {
		return err
	}
	if err = start(now, args, watch); err == nil {
		return nil
	}
	log.Printf("更新：换上的新版本打不开，换回旧版本：%v", err)
	if err := undo(); err != nil {
		return stuck(err)
	}
	return ErrBroken
}

// start 启动新程序，并和当前进程脱离关系：当前进程退出后它继续运行。然后看它 watch 这么久，已经结束了就返回原因。
// 只看进程还在不在：它要等当前进程让出端口才开始服务，这时还问不出别的。
func start(exe string, args []string, watch time.Duration) error {
	cmd := exec.Command(exe, args...)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		return fmt.Errorf("刚启动就退出了：%w", cmp.Or(err, errors.New("exit status 0")))
	case <-time.After(watch):
		return nil
	}
}

// Cleanup 清掉上次更新换下来的旧程序，和中途退出时留下的临时文件。程序跑起来以后才能调用。
func Cleanup() {
	if !replacing.TryLock() {
		return
	}
	defer replacing.Unlock()
	if exe, err := current(); err == nil {
		cleanup(exe)
	}
}

// notInstalled 把没换成的原因写进日志，返回给用户看的话。这时旧程序还在原来的位置。
func notInstalled(what string, err error) error {
	log.Printf("更新：%s：%v", what, err)
	return errors.New(what + "。这次没有更新，程序照常能用")
}

func stuck(err error) error {
	log.Printf("更新：没能换回旧版本：%v", err)
	return ErrStuck
}
