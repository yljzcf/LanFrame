package platform

import "syscall"

// OSVersion 是系统的名称和版本，例如“macOS 27.2.1”。
func OSVersion() string {
	v, err := syscall.Sysctl("kern.osproductversion")
	if err != nil {
		return "macOS"
	}
	return "macOS " + v
}
