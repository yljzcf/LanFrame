//go:build !darwin && !windows

package platform

import (
	"errors"
	"time"
)

var PermKinds []string

func LocalNetwork(host string, wait time.Duration) PermState { return PermOK }

func Firewall() PermState { return PermOK }

func OpenPermSettings(kind string) error { return errors.New("没有这一项设置") }
