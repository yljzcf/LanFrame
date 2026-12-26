package media

import (
	"regexp"
	"unicode/utf8"

	"lanreview/internal/store"
)

// 版本组号是 RandomHex 生成的（见 versions.go），同事发来的别的写法不收。
var reGroup = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

const (
	maxNameLen  = 255  // 文件名，Mac 和 Windows 都不会更长
	maxDirLen   = 4096 // 共享文件夹里的相对目录
	maxTitleLen = 100  // 视频名称，和 renameVideo 的限制一样
)

// CleanEntries 收拾同事发来的文件列表。对方的程序可能出错，也可能被改过，列表里的字会显示在本机的网页上，
// 所以空的、指纹或版本组写法不对的、名字太长的都丢掉，其余的去掉控制字符，只给本机网页用的字段清空。
func CleanEntries(list []*VideoEntry) []*VideoEntry {
	out := make([]*VideoEntry, 0, len(list))
	for _, e := range list {
		if e == nil || !ValidFP(e.FP) || !reGroup.MatchString(e.Group) || e.Size < 0 ||
			(e.Origin != "" && !store.ValidDeviceID(e.Origin)) ||
			tooLong(e.Name, maxNameLen) || tooLong(e.Dir, maxDirLen) || tooLong(e.Title, maxTitleLen) {
			continue
		}
		e.Name = store.CleanName(e.Name, maxNameLen)
		if e.Name == "" {
			continue
		}
		e.Dir = store.CleanName(e.Dir, maxDirLen)
		e.Title = store.CleanName(e.Title, maxTitleLen)
		e.OriginName = store.CleanName(e.OriginName, store.MaxPersonName)
		e.Codec = store.CleanName(e.Codec, 32)
		e.Kind = cleanKind(e.Kind, e.Name)
		e.Suggest, e.Holders, e.Backup, e.Old, e.Local = "", nil, false, false, false
		out = append(out, e)
	}
	return out
}

func tooLong(s string, limit int) bool {
	return len(s) > limit && utf8.RuneCountInString(s) > limit
}

// cleanKind 是文件的类型：按文件名定，不听对方的。对方支持的格式比这台多、这里认不出来时才用他说的。
func cleanKind(kind, name string) string {
	if k := KindOf(name); k != "" {
		return k
	}
	switch kind {
	case KindVideo, KindImage, KindAudio:
		return kind
	}
	return KindVideo
}
