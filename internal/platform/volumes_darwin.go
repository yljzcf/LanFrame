package platform

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Volumes 是选文件夹时能去的磁盘。Recovery 这类系统自己用的卷不列，和访达一样，看的是挂载时有没有标“不显示”。
func Volumes() []Volume {
	hidden := map[string]bool{}
	if n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT); err == nil {
		mounts := make([]unix.Statfs_t, n+8)
		if n, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT); err == nil {
			for _, m := range mounts[:min(n, len(mounts))] {
				if m.Flags&unix.MNT_DONTBROWSE != 0 {
					hidden[unix.ByteSliceToString(m.Mntonname[:])] = true
				}
			}
		}
	}
	var out []Volume
	entries, _ := os.ReadDir("/Volumes")
	for _, e := range entries {
		if p := filepath.Join("/Volumes", e.Name()); !hidden[p] && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, Volume{e.Name(), p})
		}
	}
	return out
}
