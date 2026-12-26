package platform

import (
	"context"
	"os/exec"
	"time"
)

// SystemProxy 读"系统设置 → 网络"里的代理，读不出来就当没有。
func SystemProxy() Proxy {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return Proxy{}
	}
	return parseScutil(string(out))
}
