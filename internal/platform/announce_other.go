//go:build !darwin

package platform

import "errors"

// Announce 见 Mac 版。管理员的电脑是 Mac，别的系统没有做，用 IP 打开。
func Announce(name, label, ip string, port int) (stop func(), gone <-chan struct{}, err error) {
	return nil, nil, errors.ErrUnsupported
}
