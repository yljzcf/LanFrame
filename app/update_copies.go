package main

import (
	"fmt"
	"log"
	"strings"
	"time"

	"lanreview/internal/platform"
	"lanreview/internal/update"
)

// 这台电脑上只留一份程序。点“更新”是原地换掉，不会多出来；自己下载安装的会各留一份，Mac 上装进“应用程序”以后原来那份也还在：
// 不小心又打开旧的，Mac 的“隐私与安全性”里也可能认错、列不出来（苹果的已知问题 FB15568200）。

// 测试里换掉
var (
	otherCopies = platform.OtherCopies
	copiesAfter = 10 * time.Second // 等新版本站稳、更新留下的临时文件收拾完
)

// cleanCopies 把别的旧的、一样的版本移到废纸篓，并告诉用户。比正在运行的还新的、认不出版本的不动。
// 自己就是开发版的时候什么都不动。
func (a *App) cleanCopies() {
	if !update.Valid(version) {
		return
	}
	var gone []string
	for _, c := range otherCopies() {
		if !update.Valid(c.Version) || update.Newer(c.Version, version) {
			log.Printf("这台电脑上还有一份 %s（%s），不动它", c.Version, c.Path)
			continue
		}
		if err := trashPath(c.Path); err != nil {
			log.Printf("旧版本 %s（%s）没能移到%s：%v", c.Version, c.Path, platform.TrashName, err)
			continue
		}
		log.Printf("旧版本 %s（%s）移到%s了", c.Version, c.Path, platform.TrashName)
		gone = append(gone, c.Version)
	}
	if len(gone) > 0 {
		a.notice.add(fmt.Sprintf("这台电脑上还有 %d 份多余的“资产与审片”（%s），已经移到%s，只留正在用的 %s。项目和批注不受影响。",
			len(gone), strings.Join(gone, "、"), platform.TrashName, version))
	}
}
