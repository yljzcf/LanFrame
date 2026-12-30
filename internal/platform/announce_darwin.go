package platform

import (
	"io"
	"os/exec"
	"strconv"
)

// Announce 在局域网里广播一个固定的名字（name.local 指向 ip），IP 变了名字不变。用的是系统自带的 Bonjour，不改电脑本身的名称。
// 返回停下来的函数；gone 在它自己停了（比如名字被别的电脑占着）时关上。
func Announce(name, label, ip string, port int) (stop func(), gone <-chan struct{}, err error) {
	// 程序被强行结束时管道会断，外面这层 shell 就把 dns-sd 一起结束，不会留下一个广播着旧地址的
	const script = `/usr/bin/dns-sd -P "$@" >/dev/null 2>&1 & p=$!; read _; kill $p`
	cmd := exec.Command("/bin/sh", "-c", script, "sh", label, "_http._tcp", "local", strconv.Itoa(port), name+".local", ip)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	return func() { io.WriteString(in, "\n"); in.Close(); <-done }, done, nil
}
