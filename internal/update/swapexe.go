package update

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"time"
)

// Windows 上替换程序文件的步骤。只用到普通的文件操作，所以不放在 _windows 文件里，在 Mac 上也能测。
//
// 运行中的 .exe 不能覆盖、不能删除，但可以改名：新版本先复制成 .exe.new，旧的改名为 .exe.old，
// 再把新的改成原来的名字。.old 等新版本跑起来以后再删。
// 路径不变，开机启动项和防火墙规则都照样有效；程序自己下载的文件没有“来自网络”的标记，打开时不会弹 SmartScreen。

const (
	newExt = ".new" // 还没换上的新版本，或者换上后打不开、挪开的新版本
	oldExt = ".old" // 换下来的旧版本
)

// swapExe 把 exe 换成 pkg，返回换回去的函数。
func swapExe(exe, pkg string) (undo func() error, err error) {
	if err := copyFile(pkg, exe+newExt); err != nil {
		os.Remove(exe + newExt)
		return nil, notInstalled("新版本复制不过来，可能是磁盘满了，或者被杀毒软件拦下了", err)
	}
	os.Remove(exe + oldExt) // 上次更新留下的
	if err := renameSoon(exe, exe+oldExt); err != nil {
		os.Remove(exe + newExt)
		return nil, notInstalled("换不上新版本", err)
	}
	if err := renameSoon(exe+newExt, exe); err != nil {
		if uerr := unswapExe(exe); uerr != nil {
			return nil, stuck(uerr)
		}
		return nil, notInstalled("换不上新版本，可能被杀毒软件拦下了", err)
	}
	return func() error { return unswapExe(exe) }, nil
}

// unswapExe 把新版本挪开，换回旧的。新版本可能已经被杀毒软件删了。
func unswapExe(exe string) error {
	if err := renameSoon(exe, exe+newExt); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := renameSoon(exe+oldExt, exe); err != nil {
		os.Rename(exe+newExt, exe)
		return err
	}
	os.Remove(exe + newExt)
	return nil
}

// renameSoon 改名，文件还被占着时多等一会儿：刚复制好、刚结束运行的程序，系统或者杀毒软件可能还没放开。
func renameSoon(from, to string) error {
	for try := 0; ; try++ {
		err := os.Rename(from, to)
		if err == nil || errors.Is(err, fs.ErrNotExist) || try == 10 {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func cleanExe(exe string) {
	os.Remove(exe + oldExt)
	os.Remove(exe + newExt)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
