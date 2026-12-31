package platform

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// OSVersion 是系统的名称和版本，例如“Windows 11（26100）”。Windows 11 自己报的主版本号还是 10，要看内部版本号。
func OSVersion() string {
	v := windows.RtlGetVersion()
	name := fmt.Sprintf("Windows %d", v.MajorVersion)
	if v.MajorVersion == 10 && v.BuildNumber >= 22000 {
		name = "Windows 11"
	}
	return fmt.Sprintf("%s（%d）", name, v.BuildNumber)
}
