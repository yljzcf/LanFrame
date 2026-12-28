//go:build !darwin && !windows

package platform

import "errors"

func QuitListener(port int, name string) error { return errors.New("这个系统上不支持") }
