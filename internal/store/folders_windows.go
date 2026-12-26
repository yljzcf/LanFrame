package store

import "golang.org/x/sys/windows"

const documentsLabel = "文档"

// knownFolders 问 Windows 这几个文件夹现在在哪：中文系统开了 OneDrive 备份后，桌面在“OneDrive\桌面”，
// 也有人把它们挪到 D 盘，靠拼路径认不出来。
func knownFolders() []folder {
	var out []folder
	for _, f := range []struct {
		id    *windows.KNOWNFOLDERID
		label string
	}{
		{windows.FOLDERID_Desktop, "桌面"}, {windows.FOLDERID_Documents, documentsLabel}, {windows.FOLDERID_Downloads, "下载"},
		{windows.FOLDERID_Videos, "视频"}, {windows.FOLDERID_Pictures, "图片"}, {windows.FOLDERID_Music, "音乐"},
	} {
		if p, err := windows.KnownFolderPath(f.id, windows.KF_FLAG_DONT_VERIFY); err == nil && p != "" {
			out = append(out, folder{p, f.label})
		}
	}
	return out
}
