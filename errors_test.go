package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// 系统的英文错误都换成中文，说的是真正的原因：硬盘的问题不能说成“连不上对方”。
func TestExplain(t *testing.T) {
	path := func(e error) error { return &fs.PathError{Op: "read", Path: "/Volumes/素材盘/a.mp4", Err: e} }
	for _, c := range []struct {
		err  error
		want string
	}{
		{path(syscall.EIO), "硬盘读写出错"},
		{path(syscall.ENAMETOOLONG), "太长"},
		{path(syscall.ENOSPC), "磁盘满了"},
		{path(syscall.EROFS), "只能读"},
		{path(syscall.EACCES), "没有权限"},
		{path(syscall.ENOENT), "找不到"},
		{path(syscall.EMFILE), "没有成功"}, // 认不出来的不乱猜
		{syscall.EIO, "硬盘读写出错"},
		{&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, "连不上对方"},
		{&url.Error{Op: "Get", URL: "http://192.168.1.5/", Err: errors.New("EOF")}, "连不上对方"},
		{&net.DNSError{Err: "no such host"}, "连不上对方"},
		{fmt.Errorf("取列表：%w", context.DeadlineExceeded), "连不上对方"},
		{os.ErrDeadlineExceeded, "连不上对方"},
		{errors.New("本来就是中文的"), "本来就是中文的"},
	} {
		if got := explain(c.err).Error(); !strings.Contains(got, c.want) || strings.Contains(got, "/") {
			t.Errorf("%v：%q，应该说%s", c.err, got, c.want)
		}
	}
	_, err := os.Stat(filepath.Join(t.TempDir(), strings.Repeat("长", 300)))
	if got := explain(err).Error(); !strings.Contains(got, "太长") {
		t.Errorf("真的太长的名字：%v → %s", err, got)
	}
}

// 启动不了时，弹框里写明原因、设置放在哪、怎么办。
func TestStartupText(t *testing.T) {
	for err, want := range map[error]string{
		&fs.PathError{Op: "open", Path: "x", Err: syscall.EACCES}:  "没有权限",
		&fs.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}: "磁盘满了",
		errors.New("something else"):                               "重启电脑",
	} {
		if got := startupText("/配置", err); !strings.Contains(got, want) || !strings.Contains(got, "/配置") || strings.Contains(got, "something") {
			t.Errorf("%v：%s", err, got)
		}
	}
}
