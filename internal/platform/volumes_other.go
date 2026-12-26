//go:build !darwin && !windows

package platform

func Volumes() []Volume { return nil }
