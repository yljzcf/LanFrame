//go:build !darwin && !windows

package platform

import "runtime"

func OSVersion() string { return runtime.GOOS }
