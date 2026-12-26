// Package platform 放和操作系统打交道的部分：开机启动、防睡眠、错误弹窗、系统权限、Mac 上转到后台运行、托盘图标、剩余空间、有哪些磁盘、拿来的文件的标记、打开文件夹。
// 每个功能按系统分成 _darwin、_windows、_other 三份文件。
package platform

// appID 是写进 Windows 注册表"启动"项时用的名字。
const appID = "lan-video-review"

// Volume 是一个磁盘：给用户看的名字和路径。
type Volume struct{ Name, Path string }
