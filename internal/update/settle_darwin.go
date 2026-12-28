package update

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// openApp 像双击一样打开 .app，测试里换掉。不直接运行里面的程序文件：由系统打开，它才认得权限是给“应用程序”里这一份的。
var openApp = func(app string, args []string) error {
	out, err := exec.Command("/usr/bin/open", append([]string{"-n", app, "--args"}, args...)...).CombinedOutput()
	if err != nil {
		return errors.New(cmp.Or(strings.TrimSpace(string(out)), err.Error()))
	}
	return nil
}

// Settle 把正在运行的 .app（版本 version）装进“应用程序”，带着 args 从那里打开，自己接着就该退出。
// 那里已经有一样的或者更新的，直接打开那份；有旧的就换掉。返回错误时什么都没变，可以接着从现在的位置运行。
func Settle(version string, args []string) error {
	exe, err := current()
	if err != nil {
		return err
	}
	app, err := appPath(exe)
	if err != nil {
		return err
	}
	for _, dir := range appDirs() {
		to := filepath.Join(dir, bundleName)
		if have := plistValue(to, "CFBundleShortVersionString"); Valid(have) && !Newer(version, have) && vacant(to, app) {
			log.Printf("“应用程序”里已经有 %s，打开它：%s", have, to)
			return openApp(to, args)
		}
	}
	err = errors.New("没有能装的地方")
	for _, dir := range appDirs() {
		to := filepath.Join(dir, bundleName)
		if !vacant(to, app) {
			log.Printf("%s 是别的程序，不动它", to)
			continue
		}
		if err = settle(app, to, strings.TrimPrefix(exe, app), args); err == nil {
			log.Printf("%s 装进“应用程序”了：%s", version, to)
			return nil
		}
	}
	return err
}

func settle(app, to, rel string, args []string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	undo, err := swapApp(to, rel, func(stage string) error {
		dst := filepath.Join(stage, bundleName)
		if err := ditto(app, dst); err != nil {
			return err
		}
		// 去掉“从网上下载”的标记：用户刚才已经允许打开了。带着的话，下次打开又会被挪到只读的位置运行。
		// ditto 的 --noqtn 去不掉 .app 自己的那个
		if out, err := exec.Command("/usr/bin/xattr", "-dr", "com.apple.quarantine", dst).CombinedOutput(); err != nil {
			return fmt.Errorf("去不掉隔离标记：%v %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := openApp(to, args); err != nil {
		if uerr := undo(); uerr != nil {
			log.Printf("没能放回 %s 原来的程序：%v", to, uerr)
		}
		return err
	}
	return nil
}
