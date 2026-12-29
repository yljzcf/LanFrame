package main

import (
	"cmp"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// 共享文件夹：打开、扫描，和运行中不见了怎么办。
//
//   - 双击程序后马上就有界面，共享文件夹在后台打开、扫描（见 tick）。还没打开完时 store 和 shareErr 都是空的，
//     打不开时 shareErr 是原因，网页顶部会提示，每 15 秒再试一次。
//   - 扫描一片一片来：每片最多花 2 秒查新文件，查好的先列出来。片与片之间放开 shareMu，
//     换文件夹、改名不用等它全部查完。没查完时不判断谁“文件已不在”，同事也先不取列表，见 scanning。
//   - 每查一片之前先看共享文件夹还在不在。改名、移走、拔掉硬盘以后就停止同步和备份，回来了自动恢复。
//     任何地方都不能替用户把它建回来：那样会多出一个空的，看着像批注和文件全没了。

// 测试里换掉
var (
	scanFirst   = 300 * time.Millisecond // 第一片短一些，用户马上看得到东西
	scanBudget  = 2 * time.Second        // 后面的长一些：每查完一片都要把列表整个理一遍
	rescanDelay = 200 * time.Millisecond
	turnWait    = 10 * time.Second
	scanWait    = 3 * time.Second
)

// errShareClosed 是共享文件夹打不开时，批注、图片这些接口的回应。原因和怎么办在页面顶部的提示里。
var (
	errShareClosed  = errors.New("共享文件夹打不开，先按页面顶部的提示处理")
	errShareOpening = errors.New("正在打开共享文件夹，稍等几秒再试")
	errNoShare      = errors.New("共享文件夹不见了，可能被移动、改名，或者移动硬盘没接上。接好或者改回来以后再试")
	errStillScan    = errors.New("正在检查文件，等检查完再改文件名")
	errScanFirst    = errors.New("正在检查你的文件，等检查完再备份，免得把已经有的又存一份") // 这时连哪些是自己的都还不知道
)

func (pj *Project) shareError() string {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.shareErr
}

// opening：程序刚打开，共享文件夹还没打开完。
func (pj *Project) opening() bool {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.store == nil && pj.shareErr == ""
}

// closed 说明共享文件夹现在为什么用不了：还没打开完，或者打不开。
func (pj *Project) closed() error {
	if pj.opening() {
		return errShareOpening
	}
	return errShareClosed
}

// scanning：共享文件夹还没打开完，或者自己的文件还没查完。这时的列表不全：
// 同事先不取，免得把没查到的当成被删了；自动备份先不安排，免得把已经有的再传一遍。
// 查完以后又放进来一批新文件的不算，那是边查边多，原来的都还在。
func (pj *Project) scanning() bool {
	return pj.shareError() == "" && (!pj.scannedOnce() || pj.videos.Now().Unsure)
}

// scannedOnce：打开共享文件夹以后，已经把自己的文件整个查过一遍。
func (pj *Project) scannedOnce() bool {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.store != nil && pj.store == pj.scanned
}

// waitScan 在备份之前等自己的文件查完一遍：刚加入项目、刚打开程序时一般不到一秒，等一下就行；要查很久的直接告诉用户。
func (pj *Project) waitScan() error {
	for end := time.Now().Add(scanWait); !pj.scannedOnce() && pj.shareError() == ""; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			return errScanFirst
		}
	}
	return nil // 打不开的，接下来会说明原因
}

// checkShare 确认共享文件夹还在原来的位置，还是这个项目的（里面有批注记录）。
func (pj *Project) checkShare() error {
	st := pj.getStore()
	if st == nil {
		return errors.New(cmp.Or(pj.shareError(), errShareOpening.Error()))
	}
	if stillThere(st) != nil {
		return errNoShare
	}
	return nil
}

func stillThere(st *store.Store) error {
	fi, err := os.Stat(filepath.Join(st.Dir(), "records"))
	if err == nil && !fi.IsDir() {
		err = fs.ErrNotExist
	}
	return err
}

// ---- 打开 ----

// openShare 打开共享文件夹。先整理成三个子文件夹（见 internal/store/layout.go），move 为真时
// （用户选了一个已有的文件夹并确认过）把原有的东西挪进“分享”，返回要告诉用户的整理结果。
// info 是知道的项目信息（从同事那里来的，或者换文件夹之前的），文件夹里没有、或者更旧时写进去。
// 只是打开，不扫描，调用的地方接着扫。
func (pj *Project) openShare(dir string, move bool, info *store.ProjectInfo) (string, error) {
	pj.shareMu.Lock()
	defer pj.shareMu.Unlock()
	old := pj.config().ShareDir
	if !move && dir != old {
		return "", errors.New("共享文件夹已变更，请重试")
	}
	if dir == "" { // 空的路径会被当成程序所在的文件夹
		return "", fs.ErrNotExist
	}
	// 里面有没有套着别的项目，要整个走一遍，只在添加、更换时看。以后每次打开都走的话，文件多了很慢
	err := pj.app.checkFolder(dir, pj.id, dir != old)
	if err == nil {
		err = readable(dir)
	}
	var layout store.Layout
	if err == nil {
		layout, err = store.PrepareShare(dir, move)
	}
	note := layout.Note()
	if err == nil && dir != old && old != "" {
		var left string
		was := pj.getStore()
		if was != nil {
			defer func() { was.Freeze(pj.getStore() != was) }() // 没换成的话接着用
		}
		left, err = pj.carryOver(old, dir, was)
		note += left
	}
	var st *store.Store
	if err == nil {
		st, err = store.Open(dir, pj.id)
	}
	if err == nil { // 坏掉的记录只修一次。后面就算没打开，下次再试时也不会再说，所以现在就记下
		pj.notice.add(st.Notice())
	}
	if err == nil && info != nil {
		_, err = st.SetInfo(info)
	}
	if err == nil && st.Info() == nil {
		err = pj.newInfo(st)
	}
	var vs *media.Versions
	if err == nil {
		vs, err = media.LoadVersions(filepath.Join(st.Dir(), "versions.json"))
	}
	if err == nil {
		pj.notice.add(vs.Notice())
	}
	var bk *media.Backups
	var src *sources
	if err == nil {
		bk, src, err = pj.loadBackupRecords(st)
	}
	if err != nil {
		// 新文件夹没有就绪时，原来的照常用
		if dir != old || pj.getStore() != nil {
			return "", err
		}
		pj.shut(shareErrorText(dir, err))
		return "", err
	}
	if dir != old {
		if err := pj.editConfig(func(c *ProjectConfig) { c.ShareDir = dir }); err != nil {
			return "", err
		}
		pj.videos.Reset()
	}
	pj.inbox.arrivals(st, pj.app.me().ID) // 已经有的提醒不再弹通知。要在开始同步之前记下，之后到的才算新的
	pj.mu.Lock()
	pj.store, pj.versions, pj.backups, pj.sources, pj.shareErr = st, vs, bk, src, ""
	pj.mu.Unlock()
	pj.noteName(st)
	return note, nil
}

// shut 停止使用共享文件夹，why 是给用户看的原因。
func (pj *Project) shut(why string) {
	pj.mu.Lock()
	pj.store, pj.versions, pj.backups, pj.sources, pj.shareErr = nil, nil, nil, nil, why
	pj.mu.Unlock()
}

// readable 确认能读一个文件夹里有什么。只有里面的某个子文件夹读不了的，不影响打开，扫描时会跳过。
func readable(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Readdirnames(1); errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// carryOver 换共享文件夹时把批注带过去。原来的文件夹本来就打不开（多半是硬盘没接上）时，
// 能带多少带多少，不能因为它就换不了，返回要告诉用户的话。
// was 是正在用的批注库，带到最后时先让它停下，免得刚写的批注落在旧文件夹里。
func (pj *Project) carryOver(old, dir string, was *store.Store) (string, error) {
	lost, err := store.CarryOver(old, dir, func() {
		if was != nil {
			was.Freeze(true)
		}
	})
	note := ""
	if lost {
		note = "原来的名称和版本分组读不出来，没有带过来。"
	}
	if was != nil {
		return note, err
	}
	// 用户自己把整个文件夹挪了地方，再来选新的位置：原来的位置上没有了，但批注就在新的里面
	if err == nil && !store.IsStoreDir(filepath.Join(dir, store.SyncDirName)) {
		_, err = os.Stat(old)
	}
	if err == nil {
		return note, nil
	}
	log.Printf("原来的共享文件夹 %s 打不开，批注没有带过去：%v", old, err)
	return "原来的文件夹打不开，里面的批注没有带过来。同事那里有的，他们在线时会同步回来。", nil
}

// shareErrorText 把打不开共享文件夹的原因说成用户能照着做的话。
func shareErrorText(dir string, err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "共享文件夹 " + dir + " 不见了，可能被移动、改名，或者移动硬盘没接上。接好或者改回来以后会自动恢复；要换个位置的话，在“设置”里重新选择。"
	case runtime.GOOS == "darwin" && errors.Is(err, syscall.EPERM): // 系统的隐私设置拦下的是 EPERM，文件夹自己的权限不够是 EACCES
		return "系统没有允许“局域网审片”访问共享文件夹 " + dir + "。" +
			"请打开“系统设置 → 隐私与安全性 → 文件与文件夹”，找到“局域网审片”，打开对应的文件夹（比如“桌面文件夹”）；列表里没有的话，点下面的“重试”，系统会弹出询问。" +
			"程序更新后可能要重新允许一次。放在桌面、文稿、下载以外的地方，比如个人文件夹下新建一个，就不会被问。"
	case runtime.GOOS == "darwin" && errors.Is(err, fs.ErrPermission):
		return "没有权限读写共享文件夹 " + dir + "。请在访达里选中它，按 ⌘I 打开“显示简介”，在最下面把自己的权限改成“读与写”。改好以后会自动恢复。"
	}
	return "打不开共享文件夹 " + dir + "：" + explain(err).Error()
}

// ---- 扫描 ----

// scanSlice 查一片，最多花 budget 查新文件，返回 true 表示还没查完。
func (pj *Project) scanSlice(budget time.Duration) (more bool) {
	pj.shareMu.Lock()
	defer pj.shareMu.Unlock()
	dir, st := pj.config().ShareDir, pj.getStore()
	if dir == "" || st == nil {
		return false
	}
	var p media.Progress
	err := stillThere(st)
	if err == nil {
		p, err = pj.videos.Scan(dir, budget)
	}
	if err != nil {
		log.Printf("项目「%s」的共享文件夹 %s 不见了：%v", pj.config().Name, dir, err)
		pj.shut(shareErrorText(dir, err))
		return false
	}
	pj.claimBackups()
	pj.regroup(p.Complete())
	if p.Complete() {
		pj.uploaded = nil
		pj.mu.Lock()
		pj.scanned = st
		pj.mu.Unlock()
	}
	pj.noteListing()
	return !p.Complete()
}

// rescan 把共享文件夹查一遍，一片一片来，查完才返回。
func (pj *Project) rescan() {
	budget := min(scanFirst, scanBudget)
	for more := true; more && pj.app.project(pj.id) == pj; budget = scanBudget {
		done := pj.turn()
		more = pj.scanSlice(budget)
		done()
	}
}

// rescanNow 在用户改了文件名之类的以后调用：马上查一片，让列表跟上。一片查不完的，剩下的在后台接着查。
func (pj *Project) rescanNow() {
	if pj.scanSlice(scanBudget) {
		pj.rescanSoon()
	}
}

// rescanSoon 在后台扫描一次。连着备份很多小文件时，还没开始扫的只排一次。
func (pj *Project) rescanSoon() {
	if pj.rescanning.Swap(true) {
		return
	}
	pj.app.dl.bg.Go(func() {
		time.Sleep(rescanDelay)
		pj.rescanning.Store(false)
		pj.rescan()
	})
}

// turn 等轮到自己读硬盘，返回的函数在读完一片时调用。几个项目一起读，机械硬盘来回跑，谁都慢，所以一次一个；
// 用户正在看的那个先来。别的项目卡住了（网络盘没有回应之类的），等一会儿就不等了。
func (pj *Project) turn() (done func()) {
	a := pj.app
	for end := time.Now().Add(turnWait); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if v := a.viewed(); v == nil || v == pj || v.getStore() == nil || !v.scanning() {
			break
		}
	}
	select {
	case a.reading <- struct{}{}:
		return func() { <-a.reading }
	case <-time.After(turnWait):
		return func() {}
	}
}

// ---- 定时要做的 ----

// tick 每 5 秒叫每个项目做一遍该做的事，i 是第几次，第 0 次是程序刚打开时。
// 各做各的：一个项目的硬盘很慢、在等用户回答系统的询问时，别的项目不受影响。
func (pj *Project) tick(i int) {
	if !pj.working.CompareAndSwap(false, true) {
		return // 上一次还没做完
	}
	go func() {
		defer pj.working.Store(false)
		pj.work(i)
	}()
}

func (pj *Project) work(i int) {
	// 打不开时（比如还没允许访问桌面、硬盘没接上）每 15 秒再试，好了不用重启就能恢复
	if pj.getStore() == nil && i%3 == 0 {
		pj.tryOpen()
	}
	if i%12 == 0 {
		pj.members.save()
	}
	pj.rescan()
	pj.noteReturned()
	pj.noteFiles()
	pj.autoBackup()
	// 清理用不着的图片要把图片文件夹整个读一遍，一分钟一次就够了
	if st := pj.getStore(); st != nil && i%12 == 0 {
		st.GC()
	}
}

// tryOpen 打开配置里的共享文件夹：程序刚打开时，或者之前打不开、再试一次。
func (pj *Project) tryOpen() error {
	dir, again := pj.config().ShareDir, pj.shareError() != ""
	_, err := pj.openShare(dir, false, nil)
	if pj.app.dl.newlySaid("打开 "+pj.id, err) {
		log.Printf("打不开项目「%s」的共享文件夹 %s：%v", pj.config().Name, dir, err)
	}
	if err != nil {
		return err
	}
	if again {
		log.Printf("共享文件夹已恢复：%s", dir)
	}
	pj.app.syncAll() // 马上和同事对一遍，不等下一轮
	return nil
}
