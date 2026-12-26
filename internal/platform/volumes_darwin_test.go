package platform

import (
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// 选文件夹时不列 Recovery 这类系统自己用的卷，平时用的磁盘还在。
func TestVolumesHidesSystemOnes(t *testing.T) {
	vols := Volumes()
	names := []string{}
	for _, v := range vols {
		names = append(names, v.Name)
		var st unix.Statfs_t
		if err := unix.Statfs(v.Path, &st); err == nil && st.Flags&unix.MNT_DONTBROWSE != 0 {
			t.Errorf("%s 在访达里不显示，这里也不该列", v.Name)
		}
	}
	entries, _ := os.ReadDir("/Volumes")
	for _, e := range entries {
		var st unix.Statfs_t
		if err := unix.Statfs("/Volumes/"+e.Name(), &st); err != nil || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if hidden := st.Flags&unix.MNT_DONTBROWSE != 0; hidden == slices.Contains(names, e.Name()) {
			t.Errorf("%s：访达里隐藏=%v，这里列出=%v", e.Name(), hidden, !hidden)
		}
	}
	t.Logf("列出 %v", names)
}
