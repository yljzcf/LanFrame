//go:build !windows

package store

const documentsLabel = "文稿"

// knownFolders 是系统说的真实位置，Mac 上就在个人文件夹下面，不用另外问。
func knownFolders() []folder { return nil }
