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
// 换不了原来的位置时（系统把它放在只读的地方运行、没有权限），新版本装进“应用程序”。

const (
	stagePrefix = ".lan-video-review-update-"
	bundleName  = "局域网审片.app" // 硬盘上的名字不改：自动更新是原地换掉，系统权限也认着它。看到的名字见 packaging/lproj
)

// sysApps 是系统的“应用程序”。开发测试时用 -ldflags "-X lanreview/internal/update.sysApps=临时目录" 换掉，免得动到正在用的程序。
var sysApps = "/Applications"

// appDirs 是可以装程序的文件夹，前面的不行再用后面的：不是管理员的账号写不了系统的“应用程序”，用个人文件夹下的。测试里换掉。
var appDirs = func() []string {
	dirs := []string{sysApps}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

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
	_, err = place(app)
	return err
}

// place 是新版本要放的位置：能换掉原来的就用原来的，不能的话装进“应用程序”。都不行时返回原来的位置为什么不行。
func place(app string) (string, error) {
	why := writable(app)
	if why == nil {
		return app, nil
	}
	for _, dir := range appDirs() {
		to := filepath.Join(dir, bundleName)
		if dir != filepath.Dir(app) && vacant(to, app) && os.MkdirAll(dir, 0o755) == nil && writable(to) == nil {
			return to, nil
		}
	}
	return "", why
}

// writable 判断能不能在 app 所在的文件夹里换掉它。
func writable(app string) error {
	// 从“下载”里直接双击、没有拖到别处的 .app，系统会把它放在一个只读的随机位置运行
	if strings.Contains(app, "/AppTranslocation/") {
		return errors.New("程序是从“下载”文件夹里直接打开的，macOS 不允许它替换自己。请退出程序，把“资产与审片”拖进“应用程序”文件夹，再从那里打开")
	}
	dir, err := os.MkdirTemp(filepath.Dir(app), stagePrefix)
	if err != nil {
		return fmt.Errorf("没有权限修改程序所在的文件夹 %s", filepath.Dir(app))
	}
	os.Remove(dir)
	return nil
}

// vacant 判断 to 能不能用来放 app 的新版本：还空着，或者放的就是同一个程序。别的程序不能盖掉。
func vacant(to, app string) bool {
	if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	id := plistValue(app, "CFBundleIdentifier")
	return id != "" && plistValue(to, "CFBundleIdentifier") == id
}

// plistValue 读 .app 的 Info.plist 里的一项，读不出来时是空的。
func plistValue(app, key string) string {
	out, err := exec.Command("/usr/bin/plutil", "-extract", key, "raw", filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// install 用安装包 pkg 换掉 exe 所在的 .app，返回新程序的路径和换回去的函数。
func install(exe, pkg string) (now string, undo func() error, err error) {
	app, err := appPath(exe)
	if err != nil {
		return "", nil, err
	}
	to, err := place(app)
	if err != nil {
		return "", nil, err
	}
	rel := strings.TrimPrefix(exe, app) // /Contents/MacOS/lan-video-review
	undo, err = swapApp(to, rel, func(stage string) error {
		// ditto 解压能保留可执行权限和签名
		if err := ditto("-x", "-k", pkg, stage); err != nil {
			return notInstalled("新版本解压不了，可能是磁盘满了", err)
		}
		return nil
	})
	return to + rel, undo, err
}

func ditto(args ...string) error {
	if out, err := exec.Command("/usr/bin/ditto", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// swapApp 把 fill 放进临时文件夹的 .app 换到 app 的位置，那里可以还没有东西。rel 是程序文件在 .app 里的路径。返回换回去的函数。
func swapApp(app, rel string, fill func(stage string) error) (undo func() error, err error) {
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
	if err := fill(stage); err != nil {
		return nil, err
	}
	newApp := ""
	entries, _ := os.ReadDir(stage)
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
			newApp = filepath.Join(stage, e.Name())
			break
		}
	}
	if st, err := os.Stat(newApp + rel); newApp == "" || err != nil || st.Mode()&0o111 == 0 {
		return nil, notInstalled("安装包里找不到程序", err)
	}
	had := true
	if err := os.Rename(app, old); errors.Is(err, fs.ErrNotExist) {
		had = false
	} else if err != nil {
		return nil, notInstalled("换不上新版本", err)
	}
	keep = had
	if err := os.Rename(newApp, app); err != nil {
		if had {
			if uerr := os.Rename(old, app); uerr != nil {
				return nil, stuck(uerr)
			}
		}
		keep = false
		return nil, notInstalled("换不上新版本", err)
	}
	return func() error {
		if !had { // 原来那份在别处，没有动过
			return os.RemoveAll(app)
		}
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
