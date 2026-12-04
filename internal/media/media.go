// Package media 放能审的文件（视频、图片、音频）相关的部分：扫描共享文件夹、算文件指纹、读取 MP4 帧表，以及版本组和改名。
// 类型和名字里的"视频"是最早只有视频时起的，现在指这三类文件。
package media

// ValidFP 判断是不是合法的文件指纹。
func ValidFP(s string) bool { return reFP.MatchString(s) }

// Path 是文件在本机上的完整路径（不会发给同事）。
func (v *VideoInfo) Path() string { return v.path }
