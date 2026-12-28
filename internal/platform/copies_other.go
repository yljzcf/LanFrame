//go:build !darwin && !windows

package platform

func OtherCopies() []Copy { return nil }
