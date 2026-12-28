package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"syscall"
	"unicode"
)

// 给用户看的错误都是中文、说得清该怎么办。系统和标准库返回的英文错误在这里换成中文，原文只写进日志。

// errPeerGone 是连不上同事时统一的说法。
var errPeerGone = errors.New("连不上对方，可能退出了程序，或者断网了")

const isWindows = runtime.GOOS == "windows"

// Windows 的错误码，两个系统都能编译。
const (
	winWriteProtect = syscall.Errno(19)   // 写保护
	winCRC          = syscall.Errno(23)   // 数据校验不对，多半是坏道
	winSharing      = syscall.Errno(32)   // 正被别的程序占用
	winHandleFull   = syscall.Errno(39)   // 磁盘满
	winDiskFull     = syscall.Errno(112)  // 磁盘满
	winNameTooLong  = syscall.Errno(206)  // 路径太长
	winIODevice     = syscall.Errno(1117) // 读写硬盘出错
)

// explain 把错误换成用户看得懂的话。本来就是中文的原样返回。
func explain(err error) error {
	if err == nil || hasChinese(err.Error()) && !isSystemError(err) {
		return err
	}
	var tooBig *http.MaxBytesError
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case diskFull(err):
		return errors.New("磁盘满了，没有保存。腾出空间后再试")
	case readOnlyDisk(err):
		return errors.New("这块硬盘只能读、不能写（Mac 上接 NTFS 硬盘就会这样），请换个位置")
	case fileBusy(err):
		return errors.New("文件正被别的程序占用，关掉那个程序后再试")
	case errors.Is(err, fs.ErrPermission):
		return errors.New("没有权限读写这个位置，请换个文件夹，或者在系统里放开权限")
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("找不到文件或文件夹，可能被移动、改名，或者移动硬盘没接上")
	case errors.Is(err, syscall.ENAMETOOLONG), isWindows && errors.Is(err, winNameTooLong):
		return errors.New("文件名或者文件夹的路径太长了，改短一点再试")
	case diskBroken(err):
		return errors.New("硬盘读写出错，可能接触不良或者快坏了。请检查硬盘，重要的文件先拷出来")
	case isNetError(err):
		return errPeerGone
	case errors.As(err, &tooBig), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("内容太大或不完整，请删减一些再试")
	case errors.As(err, &syntax), errors.As(err, &typeErr), errors.Is(err, io.EOF):
		return errors.New("请求不对，请刷新页面再试")
	}
	return errors.New("没有成功，原因已写进日志，请稍后再试")
}

// logged 换成给用户看的说法，换过的把原文写进日志。
func logged(err error) error {
	shown := explain(err)
	if shown != nil && shown.Error() != err.Error() {
		log.Printf("出错：%v", err)
	}
	return shown
}

func hasChinese(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// isSystemError：里面包着系统或网络的错误（路径里可能带中文，不能只看有没有汉字）。
func isSystemError(err error) bool {
	return errors.As(err, new(*fs.PathError)) || errors.As(err, new(syscall.Errno)) || isNetError(err)
}

// isNetError 判断是不是网络的错误。不能用 net.Error 判断：它是个接口，系统错误码、读写文件的错误也都符合，
// 硬盘坏了会被说成“连不上对方”。
func isNetError(err error) bool {
	return errors.As(err, new(*net.OpError)) || errors.As(err, new(*net.DNSError)) || errors.As(err, new(*url.Error)) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded)
}

func diskBroken(err error) bool {
	return errors.Is(err, syscall.EIO) || isWindows && (errors.Is(err, winCRC) || errors.Is(err, winIODevice))
}

func diskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, winDiskFull) && isWindows || errors.Is(err, winHandleFull) && isWindows
}

func readOnlyDisk(err error) bool {
	return errors.Is(err, syscall.EROFS) || errors.Is(err, winWriteProtect) && isWindows
}

func fileBusy(err error) bool { return errors.Is(err, winSharing) && isWindows }
