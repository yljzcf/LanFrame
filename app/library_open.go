package main

import (
	"log"
	"net/http"
	"strconv"
	"time"

	"lanreview/internal/store"
)

// 资产库什么时候对大家开放。
//
//   - 开放以前，只有管理员的电脑上有资产库，他可以先录好资产、分配好创建人。别人的程序和没有资产库时一样：
//     首页是审片，不建「资产库」文件夹，也不挪项目；
//   - 管理员点了开放，写一份签名的说明，跟着基本信息（/peer/info）发出去。收到的人存下来，自己也往外发，
//     所以管理员没开机时也传得到。签名是管理员的，别人编不出来；
//   - 开放以后收不回去：大家的文件夹已经挪好了。

// 规则改得和以前的版本不能混用时，换一个编号：没更新的电脑不认，继续藏着，等更新以后再开放给它。
// 1 是 0.8.8 到 0.8.10，那时创建人只能打清理标记，不能删除。开放以后就不能再这样换了
const openDomain = "lanreview-library-open-2"

type libOpen struct {
	At  int64  `json:"at"`
	Sig string `json:"sig"`
}

func (o *libOpen) valid() bool {
	return o != nil && o.At > 0 && store.VerifyBytes(libraryAdmin, o.Sig, openDomain, []byte(strconv.FormatInt(o.At, 10)))
}

// opened：管理员已经对大家开放了资产库。
func (a *App) opened() bool { return a.config().LibraryOpen.valid() }

// libraryOn：这台电脑上现在有没有资产库。
func (a *App) libraryOn() bool { return a.isLibraryAdmin() || a.opened() }

// launchLibrary 是管理员点了开放。
func (a *App) launchLibrary() error {
	if !a.isLibraryAdmin() {
		return errAdmin
	}
	if a.opened() {
		return nil
	}
	if lib, _ := a.lib.now(); lib == nil {
		return errNoLibrary
	}
	at := time.Now().UnixMilli()
	open := &libOpen{At: at, Sig: a.me().SignBytes(openDomain, []byte(strconv.FormatInt(at, 10)))}
	if err := a.editConfig(func(c *Config) { c.LibraryOpen = open }); err != nil {
		return err
	}
	log.Printf("资产库对大家开放了")
	return nil
}

// heardOpen 从别人那里听说资产库开放了。马上就能用；项目的文件夹现在可能正在用，下次启动时再挪。
func (a *App) heardOpen(open *libOpen) {
	if open == nil || a.opened() || !open.valid() {
		return
	}
	a.projMu.Lock() // 可能同时从几个人那里听说
	defer a.projMu.Unlock()
	if a.opened() {
		return
	}
	if err := a.editConfig(func(c *Config) { c.LibraryOpen = open }); err != nil {
		log.Printf("没能记下资产库开放了，下次再试：%v", err)
		return
	}
	log.Printf("管理员开放了资产库")
	note := "资产库开放了，点左上角的 MOREnMO 进去看。"
	if a.config().LibraryDir == "" {
		if root := a.guessHome(); root != "" {
			if err := a.makeHome(root); err != nil {
				log.Printf("没能建「资产库」文件夹 %s，下次启动再试：%v", root, err)
			} else {
				note += "审片项目会在下次打开程序时挪进「资产库」文件夹（" + root + "），到时剪辑软件里用到这些文件的工程要重新链接一次素材。"
			}
		}
	}
	a.notice.add(note)
}

func (a *App) apiLaunchLibrary(w http.ResponseWriter, r *http.Request) { reply(w, a.launchLibrary()) }
