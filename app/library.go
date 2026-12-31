package main

import (
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/store"
)

// 资产库：资料和小图每台电脑都有，原图存在上传人、管理员和点过下载的人的电脑上。
// 资料怎么记见 internal/library，电脑之间同步见 library_sync.go，取原图见 library_fetch.go，给网页的接口见 library_api.go。

// libraryAdmin 是管理员的设备 ID，默认存着全部原图。测试实例用 -ldflags 换成自己的。
var libraryAdmin = "6K7YX1ZXJu_7V1BWcV0oQOvvGHTb0N_q69KDKU2ekpA"

// assetLib 是这台电脑上的资产库。
type assetLib struct {
	telling atomic.Bool   // 有新东西，马上要告诉别的电脑
	kick    chan struct{} // 有事要做，不等下一轮，见 libraryLoop
	flights flights       // 正在收的原图和小图
	workMu  sync.Mutex    // libraryWork 一次只跑一个

	mu      sync.Mutex
	lib     *library.Library // 还没打开、打不开时是空的
	files   *library.Files
	err     string                  // 打不开的原因
	peers   map[string]*libPeer     // 设备 ID -> 和他同步到哪了
	jobs    map[string]*libJob      // 资产编号 -> 正在存到本机的
	asked   []string                // 用户点了下载、还没存完的，先点的在前。存在硬盘上，重启以后接着来
	need    libNeed                 // 这台电脑缺什么，给连不过来的同事看，见 pushLibrary
	checked libVersion              // 上次 libraryWork 看过的版本
	fullAt  time.Time               // 上次整个看一遍的时间
	waiting bool                    // 有清理了、还不能删的，要接着看管理员收全没有
	freed   map[string]time.Time    // 名字腾出来了、还没换过来的资产 -> 什么时候发现的，见 takeNames
	low     bool                    // 磁盘快满了，自动存的先停下
	staged  map[string]library.File // 刚上传、还没有提交的
}

type libVersion struct {
	boot string
	n    int
}

// libNeed 是缺的小图和原图的哈希。
type libNeed struct {
	Thumbs []string `json:"thumbs"`
	Files  []string `json:"files"`
}

const askedName = "正在下载.json"

func newAssetLib() *assetLib {
	return &assetLib{kick: make(chan struct{}, 1), peers: map[string]*libPeer{}, jobs: map[string]*libJob{}, staged: map[string]library.File{}}
}

// 上锁的先后：资料（Library）自己有锁，提交时会回头来看 staged。所以拿着 mu 的时候不能再去叫 Library 的方法，会互相等死。

func (l *assetLib) now() (*library.Library, *library.Files) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lib, l.files
}

// wake 让后台马上看一遍有没有事要做。
func (l *assetLib) wake() {
	l.mu.Lock()
	l.checked = libVersion{}
	l.mu.Unlock()
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

var errNoLibrary = errors.New("资产库还没有准备好，请稍后再试")

// openLibrary 打开 root 这个「资产库」文件夹。create 是第一次建；不是第一次却找不到，就是被挪走了或者硬盘没接上，
// 不能悄悄建一个空的。
func (a *App) openLibrary(root string, create bool) error {
	if !create {
		if _, err := os.Stat(library.MetaDir(root)); errors.Is(err, fs.ErrNotExist) {
			return errors.New("找不到「资产库」文件夹：" + root + "。可能被移动、改名，或者移动硬盘没接上，放回原处就能恢复")
		} else if err != nil {
			return err
		}
	}
	files, err := library.OpenFiles(root)
	if err != nil {
		return err
	}
	lib, err := library.Open(library.MetaDir(root), libraryAdmin)
	if err != nil {
		return err
	}
	var asked []string
	store.LoadJSON(filepath.Join(library.MetaDir(root), askedName), &asked) // 读不出来就当没有，用户可以再点一次
	l := a.lib
	l.mu.Lock()
	l.lib, l.files, l.err, l.asked, l.peers = lib, files, "", asked, map[string]*libPeer{}
	l.mu.Unlock()
	a.loadScores(files)
	l.wake()
	a.syncAll()
	return nil
}

// tryLibrary 打开配置里的资产库。打不开的隔一会儿再试。
func (a *App) tryLibrary() {
	root := a.config().LibraryDir
	if lib, files := a.lib.now(); root == "" || (lib != nil && files.Root() == root) {
		return
	}
	if err := a.openLibrary(root, false); err != nil {
		a.lib.mu.Lock()
		if msg := explain(err).Error(); a.lib.err != msg {
			log.Printf("资产库打不开：%v", err)
			a.lib.err = msg
		}
		a.lib.mu.Unlock()
	}
}

// libCommit 用本人的身份改资产库，改完告诉别的电脑。
func (a *App) libCommit(check func(s *library.State) ([]library.Change, error)) error {
	lib, _ := a.lib.now()
	if lib == nil {
		return errNoLibrary
	}
	nick := a.config().Nickname
	if nick == "" {
		return errors.New("请先填写用户名")
	}
	if err := lib.Commit(a.me(), nick, check); err != nil {
		return err
	}
	a.lib.wake()
	a.libNews()
	return nil
}

func (a *App) isLibraryAdmin() bool { return a.me().ID == libraryAdmin }

// askDownload 记下（on）或者去掉用户要存到本机的资产。
func (l *assetLib) askDownload(id string, on bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.files == nil {
		return errNoLibrary
	}
	next := slices.DeleteFunc(slices.Clone(l.asked), func(x string) bool { return x == id })
	if on {
		next = append(next, id)
	}
	if slices.Equal(next, l.asked) {
		return nil
	}
	if err := store.SaveJSON(filepath.Join(library.MetaDir(l.files.Root()), askedName), next); err != nil {
		return err
	}
	l.asked = next
	return nil
}

func (l *assetLib) isAsked(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Contains(l.asked, id)
}

const libRecheck = 10 * time.Minute // 没有新东西时，隔这么久也整个看一遍：用户可能在访达里删掉了原图

// libraryLoop 照看资产库：打开它，取该存的原图，清掉该清的。
func (a *App) libraryLoop() {
	for {
		a.tryLibrary()
		if !a.libraryWork() {
			select {
			case <-a.lib.kick:
			case <-time.After(10 * time.Second):
			}
		}
	}
}

// cacheForever：地址里就是内容的哈希，永远不会变，浏览器可以一直留着。
func cacheForever(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}
