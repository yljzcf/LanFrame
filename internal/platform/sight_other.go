//go:build !darwin

package platform

import "errors"

// CanLook、Look 见 Mac 版。别的系统没有自带能认人的，不提醒，由管理员的 Mac 检查。
const CanLook = false

func Look([]byte) (*Sight, error) { return nil, errors.ErrUnsupported }
