package update

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Mac 上替换整个 .app：在 .app 所在的文件夹里建一个隐藏的临时文件夹，解压新版本，再把新旧两个 .app 换个位置。
// 运行中的程序文件被挪走后，进程照常运行到退出。旧的 .app 留在临时文件夹里，新版本跑起来以后再删。

const stagePrefix = ".lan-video-review-update-"

// appPath 是程序所在的 .app。
func appPath(exe string) (string, error) {
	dir := filepath.Dir(exe)
	if !strings.HasSuffix(dir, ".app/Contents/MacOS") {
		return "", errors.New("程序不在 .app 里，不能自动更新")
	}
	return filepath.Dir(filepath.Dir(dir)), nil
}

func canInstall(exe string) error {
	app, err := appPath(exe)
	if err != nil {
		return err
	}
	// 从“下载”里直接双击、没有拖到别处的 .app，系统会把它放在一个只读的随机位置运行
	if strings.Contains(app, "/AppTranslocation/") {
		return errors.New("程序是从“下载”文件夹里直接打开的，macOS 不允许它替换自己。请退出程序，把“局域网审片”拖进“应用程序”文件夹，再从那里打开")
	}
	dir, err := os.MkdirTemp(filepath.Dir(app), stagePrefix)
	if err != nil {
		return fmt.Errorf("没有权限修改程序所在的文件夹 %s", filepath.Dir(app))
	}
	os.Remove(dir)
	return nil
}

// install 用安装包 pkg 替换 exe 所在的 .app，返回换回去的函数。
func install(exe, pkg string) (undo func() error, err error) {
	if err := canInstall(exe); err != nil {
		return nil, err
	}
	app, _ := appPath(exe)
	stage, err := os.MkdirTemp(filepath.Dir(app), stagePrefix)
	if err != nil {
		return nil, notInstalled("没有权限修改程序所在的文件夹", err)
	}
	old, keep := filepath.Join(stage, "old.app"), false
	defer func() {
		if !keep {
			os.RemoveAll(stage)
		}
	}()
	// ditto 解压能保留可执行权限和签名
	if out, err := exec.Command("ditto", "-x", "-k", pkg, stage).CombinedOutput(); err != nil {
		return nil, notInstalled("新版本解压不了，可能是磁盘满了", fmt.Errorf("%v %s", err, strings.TrimSpace(string(out))))
	}
	newApp := ""
	entries, _ := os.ReadDir(stage)
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
			newApp = filepath.Join(stage, e.Name())
			break
		}
	}
	rel := strings.TrimPrefix(exe, app) // /Contents/MacOS/lan-video-review
	if st, err := os.Stat(newApp + rel); newApp == "" || err != nil || st.Mode()&0o111 == 0 {
		return nil, notInstalled("安装包里找不到程序", err)
	}
	if err := os.Rename(app, old); err != nil {
		return nil, notInstalled("换不上新版本", err)
	}
	keep = true
	if err := os.Rename(newApp, app); err != nil {
		if uerr := os.Rename(old, app); uerr != nil {
			return nil, stuck(uerr)
		}
		keep = false
		return nil, notInstalled("换不上新版本", err)
	}
	return func() error {
		broken := filepath.Join(stage, "broken.app")
		if err := os.Rename(app, broken); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Rename(old, app); err != nil {
			os.Rename(broken, app)
			return err
		}
		os.RemoveAll(stage)
		return nil
	}, nil
}

// cleanup 删掉更新用的临时文件夹，换下来的旧 .app 也在里面。
func cleanup(exe string) {
	app, err := appPath(exe)
	if err != nil {
		return
	}
	entries, _ := os.ReadDir(filepath.Dir(app))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagePrefix) {
			os.RemoveAll(filepath.Join(filepath.Dir(app), e.Name()))
		}
	}
}

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
