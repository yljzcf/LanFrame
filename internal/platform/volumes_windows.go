package platform

import "os"

// Volumes 是选文件夹时能去的磁盘，A、B 是软驱，不看。
func Volumes() []Volume {
	var out []Volume
	for c := 'C'; c <= 'Z'; c++ {
		if p := string(c) + `:\`; dirExists(p) {
			out = append(out, Volume{string(c) + " 盘", p})
		}
	}
	return out
}

func dirExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
