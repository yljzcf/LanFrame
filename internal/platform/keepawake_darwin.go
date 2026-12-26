package platform

import (
	"log"
	"os"
	"os/exec"
	"strconv"
)

// KeepAwake 在程序运行期间阻止 Mac 空闲睡眠（合上笔记本盖子仍会睡眠），同事才能一直看得到这边的文件。
// 程序退出后 caffeinate 会自己结束。
func KeepAwake() {
	cmd := exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		log.Printf("无法阻止睡眠：%v", err)
		return
	}
	go cmd.Wait()
}
