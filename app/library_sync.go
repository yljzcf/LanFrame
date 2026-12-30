package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/store"
)

// 资产库不要码，局域网里的程序都能同步。记录都签了名，图片按哈希核对，经过谁转手都改不了。
//
//   - 平时每一轮问基本信息时带着版本号，变了才取新增的记录，再补齐缺的小图；
//   - 本机改了东西，马上告诉在线的电脑来取；
//   - 只有一个方向连得通时（见 Peers.mustPush），由连得通的这边把记录、小图和对方要存的原图送过去。

const (
	fromHeader  = "X-LanFrame-Device" // 说明是谁来取的，只用来判断连不连得通
	recordsPage = 2000                // 一次最多给这么多条，太大时会少给，不会超过 bigReply
	maxNeed     = 500                 // 一次最多说缺这么多
	thumbLimit  = 4 << 20
)

// libInfo 是基本信息里资产库的部分。旧版本没有，两边不同步资产库，审片不受影响。
type libInfo struct {
	Boot string `json:"boot"`
	N    int    `json:"n"`
	Need int    `json:"need,omitempty"` // 缺几张图，连得过来的人可以送来
}

// libPeer 是和一台电脑同步到哪了。
type libPeer struct {
	got    libVersion // 从他那里取到第几条
	sent   libVersion // 送给他到第几条，boot 是他的
	sentTo string
	cameAt time.Time            // 他上次来取
	lacks  map[string]time.Time // 他说没有的图，过一阵再问
	seen   bool                 // 他有资产库
	badAt  time.Time
}

type libRecords struct {
	Boot string            `json:"boot"`
	Next int               `json:"next"`
	List []*library.Record `json:"list"`
}

func (l *assetLib) peer(id string) *libPeer {
	p := l.peers[id]
	if p == nil {
		if len(l.peers) >= 2*maxDevices { // 记的只是同步到哪了，清掉的下一轮从头对一遍就行
			clear(l.peers)
		}
		p = &libPeer{lacks: map[string]time.Time{}}
		l.peers[id] = p
	}
	return p
}

func (l *assetLib) with(id string, f func(p *libPeer)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f(l.peer(id))
}

// info 是要告诉别人的版本。
func (l *assetLib) info() *libInfo {
	l.mu.Lock()
	lib, need := l.lib, len(l.need.Thumbs)+len(l.need.Files)
	l.mu.Unlock()
	if lib == nil {
		return nil
	}
	boot, n := lib.Version()
	return &libInfo{Boot: boot, N: n, Need: need}
}

// ---- 去别人那里取 ----

func (a *App) libRequest(ctx context.Context, c *http.Client, method string, p Device, path string, header http.Header, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+p.Addr+path, body)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set(fromHeader, a.me().ID)
	resp, err := c.Do(req)
	if err == nil {
		a.peers.answered(p.ID)
	}
	return resp, err
}

func (a *App) libBytes(ctx context.Context, p Device, path string, limit int64) ([]byte, error) {
	resp, err := a.libRequest(ctx, a.client, http.MethodGet, p, path, nil, nil)
	if err != nil {
		return nil, err
	}
	return readBody(resp, path, limit)
}

// syncLibrary 和一台电脑同步一轮资产库。返回 true 表示还没完，马上再来一轮。
func (a *App) syncLibrary(p Device, info *libInfo) (more bool) {
	l := a.lib
	lib, files := l.now()
	if lib == nil || info == nil {
		return false
	}
	ctx := context.Background()
	begin := time.Now()
	var got libVersion
	l.with(p.ID, func(x *libPeer) { x.seen, got = true, x.got })
	for got.boot != info.Boot || got.n < info.N {
		data, err := a.libBytes(ctx, p, "/peer/library/records?boot="+url.QueryEscape(got.boot)+"&since="+strconv.Itoa(got.n), bigReply)
		var page libRecords
		if err == nil {
			err = json.Unmarshal(data, &page)
		}
		if err != nil {
			return false
		}
		added, err := lib.Merge(page.List)
		if errors.Is(err, library.ErrSave) { // 磁盘满了，腾出空间后要从这里接着取
			a.libComplain(p, err)
			return false
		}
		if err != nil {
			a.libComplain(p, err)
		}
		if added > 0 {
			l.wake()
		}
		last := got
		got = libVersion{page.Boot, page.Next}
		l.with(p.ID, func(x *libPeer) { x.got = got })
		if len(page.List) == 0 || got == last {
			break
		}
	}
	more = a.pullThumbs(ctx, p, lib, files, begin)
	if a.libMustPush(p.ID) {
		more = a.pushLibrary(ctx, p, info, lib, files, begin) || more
	}
	return more
}

func (a *App) libComplain(p Device, err error) {
	a.lib.with(p.ID, func(x *libPeer) {
		if time.Since(x.badAt) > rejectRetry {
			x.badAt = time.Now()
			log.Printf("%s 的资产库里有没收下的记录：%v", p.Name, err)
		}
	})
}

func (l *assetLib) lacks(id, hash string) (yes bool) {
	l.with(id, func(x *libPeer) { yes = time.Since(x.lacks[hash]) < rejectRetry })
	return yes
}

func (l *assetLib) noteLack(id, hash string) {
	l.with(id, func(x *libPeer) {
		if len(x.lacks) >= maxStaged {
			clear(x.lacks)
		}
		x.lacks[hash] = time.Now()
	})
}

// pullThumbs 补齐缺的小图，几张一起取。好几台电脑都有时，每张只从一台取。
func (a *App) pullThumbs(ctx context.Context, p Device, lib *library.Library, files *library.Files, begin time.Time) (more bool) {
	todo := make(chan string)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for hash := range todo {
				done, _ := a.lib.flights.begin("thumb/" + hash)
				if done == nil {
					continue
				}
				data, err := a.libBytes(ctx, p, "/peer/library/thumb/"+hash, thumbLimit)
				var no *replyError
				if err == nil {
					err = files.PutThumb(hash, data)
				} else if !errors.As(err, &no) {
					done()
					continue // 连不上，下一轮再试
				}
				if err != nil {
					a.lib.noteLack(p.ID, hash)
				}
				done()
			}
		})
	}
	for hash := range lib.State().Thumbs() {
		if files.HasThumb(hash) || a.lib.lacks(p.ID, hash) {
			continue
		}
		if more = time.Since(begin) > roundBudget; more {
			break
		}
		todo <- hash
	}
	close(todo)
	wg.Wait()
	return more
}

// ---- 告诉别人、送过去 ----

func (a *App) libNews() {
	if !a.live.Load() || !a.lib.telling.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(newsDelay, func() {
		a.lib.telling.Store(false)
		for _, p := range a.peers.Snapshot() {
			var has bool
			a.lib.with(p.ID, func(x *libPeer) { has = x.seen })
			switch {
			case !p.Online || !has:
			case a.libMustPush(p.ID):
				a.syncNow(p.ID)
			default:
				go a.libPoke(p)
			}
		}
	})
}

func (a *App) libPoke(p Device) {
	ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
	defer cancel()
	if resp, err := a.libRequest(ctx, a.client, http.MethodPost, p, "/peer/library/poke", nil, nil); err == nil {
		resp.Body.Close()
	}
}

// libMustPush：对方在线了一阵，却没有来取过，多半是他连不过来。
func (a *App) libMustPush(id string) (must bool) {
	a.peers.update(id, func(p *Device) { must = time.Since(p.since) >= pushWait })
	if must {
		a.lib.with(id, func(x *libPeer) { must = time.Since(x.cameAt) >= onlineTimeout })
	}
	return must
}

// pushLibrary 把对方缺的送过去。他的记录这边都取过了，条数一样就是一样。
func (a *App) pushLibrary(ctx context.Context, p Device, info *libInfo, lib *library.Library, files *library.Files, begin time.Time) (more bool) {
	var sent libVersion
	a.lib.with(p.ID, func(x *libPeer) {
		if x.sentTo == info.Boot {
			sent = x.sent
		}
	})
	for _, n := lib.Version(); info.N < n; {
		boot, next, list := lib.Since(sent.boot, sent.n, recordsPage)
		if len(list) == 0 {
			break
		}
		body, err := json.Marshal(list)
		if err != nil {
			return false
		}
		if a.libPost(ctx, p, "/peer/library/records", bytes.NewReader(body)) != nil {
			return false
		}
		sent = libVersion{boot, next}
		a.lib.with(p.ID, func(x *libPeer) { x.sent, x.sentTo = sent, info.Boot })
	}
	if info.Need == 0 {
		return false
	}
	data, err := a.libBytes(ctx, p, "/peer/library/need", bigReply)
	var need libNeed
	if err != nil || json.Unmarshal(data, &need) != nil {
		return false
	}
	send := func(kind, hash, path string) bool {
		in, err := os.Open(path)
		if err != nil {
			return true
		}
		defer in.Close()
		ctx, alive, stop := a.patient(ctx, p.ID)
		defer stop()
		var no *replyError
		err = a.libPost(ctx, p, "/peer/library/"+kind+"/"+hash, watched{in, alive})
		return err == nil || errors.As(err, &no)
	}
	for _, hash := range need.Thumbs {
		if time.Since(begin) > roundBudget {
			return true
		}
		if files.HasThumb(hash) && !send("thumb", hash, files.ThumbPath(hash)) {
			return false
		}
	}
	for _, hash := range need.Files {
		if time.Since(begin) > roundBudget {
			return true
		}
		if path, ok := files.Path(hash); ok && !send("file", hash, path) {
			return false
		}
	}
	return false
}

func (a *App) libPost(ctx context.Context, p Device, path string, body io.Reader) error {
	// 先问对方要不要，他不要的（刚从别处拿到了）就不用白传一遍
	resp, err := a.libRequest(ctx, a.stream, http.MethodPost, p, path, http.Header{"Expect": {"100-continue"}}, body)
	if err != nil {
		return err
	}
	_, err = readBody(resp, path, smallReply)
	return err
}

// ---- 给别人的接口 ----

// forLibrary 是资产库给其他电脑的接口。
func (a *App) forLibrary(h func(lib *library.Library, files *library.Files, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id := r.Header.Get(fromHeader); store.ValidDeviceID(id) && id != a.me().ID {
			a.lib.with(id, func(x *libPeer) { x.cameAt = time.Now() })
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			a.findBack(id, host)
		}
		lib, files := a.lib.now()
		if lib == nil {
			http.Error(w, errNoLibrary.Error(), http.StatusServiceUnavailable)
			return
		}
		h(lib, files, w, r)
	}
}

func (a *App) libraryRoutes(peer *http.ServeMux) {
	peer.HandleFunc("POST /peer/library/poke", a.forLibrary(func(_ *library.Library, _ *library.Files, w http.ResponseWriter, r *http.Request) {
		a.syncNow(r.Header.Get(fromHeader))
		reply(w, nil)
	}))
	peer.HandleFunc("GET /peer/library/records", a.forLibrary(func(lib *library.Library, _ *library.Files, w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.Atoi(r.URL.Query().Get("since"))
		boot, next, list := lib.Since(r.URL.Query().Get("boot"), since, recordsPage)
		data, err := json.Marshal(libRecords{boot, next, list})
		if err != nil {
			httpErr(w, err, http.StatusInternalServerError)
			return
		}
		writeList(w, r, data)
	}))
	peer.HandleFunc("POST /peer/library/records", a.forLibrary(func(lib *library.Library, _ *library.Files, w http.ResponseWriter, r *http.Request) {
		var list []*library.Record
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bigReply)).Decode(&list); err != nil {
			httpErr(w, err, http.StatusBadRequest)
			return
		}
		added, err := lib.Merge(list)
		if added > 0 {
			a.lib.wake()
		}
		if errors.Is(err, library.ErrSave) {
			httpErr(w, err, http.StatusInsufficientStorage)
			return
		}
		if err != nil { // 有的不能收，再送也一样，不用让他重来
			log.Printf("送来的资产库记录有没收下的：%v", err)
		}
		reply(w, nil)
	}))
	peer.HandleFunc("GET /peer/library/need", a.forLibrary(func(_ *library.Library, _ *library.Files, w http.ResponseWriter, r *http.Request) {
		a.lib.mu.Lock()
		need := a.lib.need
		a.lib.mu.Unlock()
		writeJSON(w, need)
	}))
	// 上传人删自己那份之前，当场问管理员：这几张真的在不在
	peer.HandleFunc("POST /peer/library/has", a.forLibrary(func(_ *library.Library, files *library.Files, w http.ResponseWriter, r *http.Request) {
		var hashes []string
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&hashes); err != nil {
			httpErr(w, err, http.StatusBadRequest)
			return
		}
		missing := []string{}
		for _, h := range hashes {
			if !files.Kept(h) {
				missing = append(missing, h)
			}
		}
		writeJSON(w, map[string][]string{"missing": missing})
	}))
	peer.HandleFunc("GET /peer/library/thumb/{hash}", a.forLibrary(func(_ *library.Library, files *library.Files, w http.ResponseWriter, r *http.Request) {
		serveThumb(files, w, r)
	}))
	peer.HandleFunc("GET /peer/library/file/{hash}", a.forLibrary(func(_ *library.Library, files *library.Files, w http.ResponseWriter, r *http.Request) {
		path, ok := files.Path(r.PathValue("hash"))
		if !ok {
			http.Error(w, "这台电脑上没有这个文件", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		serveOriginal(w, r, path)
	}))
	peer.HandleFunc("POST /peer/library/thumb/{hash}", a.forLibrary(a.takeThumb))
	peer.HandleFunc("POST /peer/library/file/{hash}", a.forLibrary(a.takeFile))
}

func serveThumb(files *library.Files, w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	if !files.HasThumb(hash) {
		http.Error(w, "这台电脑上还没有这张小图", http.StatusNotFound)
		return
	}
	cacheForever(w)
	w.Header().Set("Content-Type", "image/jpeg")
	serveOriginal(w, r, files.ThumbPath(hash))
}

func serveOriginal(w http.ResponseWriter, r *http.Request, path string) {
	in, err := os.Open(path)
	if err != nil {
		httpErr(w, err, http.StatusNotFound)
		return
	}
	defer in.Close()
	http.ServeContent(w, r, "", time.Time{}, in)
}

// takeThumb、takeFile 收下连得过来的人送来的图，只收自己缺的。
func (a *App) takeThumb(lib *library.Library, files *library.Files, w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	done, _ := a.lib.flights.begin("thumb/" + hash)
	if done == nil || files.HasThumb(hash) || !lib.State().Thumbs()[hash] {
		if done != nil {
			done()
		}
		http.Error(w, "不需要", http.StatusConflict)
		return
	}
	defer done()
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, thumbLimit))
	if err == nil {
		err = files.PutThumb(hash, data)
	}
	reply(w, err)
}

func (a *App) takeFile(_ *library.Library, files *library.Files, w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	size := a.lib.needs(hash)
	done, _ := a.lib.flights.begin("file/" + hash)
	if done == nil || size == 0 {
		if done != nil {
			done()
		}
		http.Error(w, "不需要", http.StatusConflict)
		return
	}
	defer done()
	out, err := os.Create(files.PartPath(hash))
	if err == nil {
		_, err = io.Copy(out, impatient{http.MaxBytesReader(w, r.Body, size), http.NewResponseController(w)})
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil {
		err = files.PutPart(hash)
	}
	if err == nil {
		a.lib.wake()
	}
	reply(w, err)
}

// impatient 收别人送来的东西时，这么久没有一点进展就断开，不然占着这张图，也没法从别处取。
type impatient struct {
	io.Reader
	c *http.ResponseController
}

func (r impatient) Read(b []byte) (int, error) {
	r.c.SetReadDeadline(time.Now().Add(idleTimeout))
	return r.Reader.Read(b)
}

// rangeStart 核对续传的回应是不是从 off 接着的。
func rangeStart(resp *http.Response, off, size int64) error {
	var start, end, total int64
	if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil || start != off || total != size {
		return errors.New("续传的位置对不上，要从头再传一次")
	}
	return nil
}

// libName 是一台电脑在资产库里的用户名。
func libName(s *library.State, id string) string {
	if n := strings.TrimSpace(s.Names[id]); n != "" {
		return n
	}
	return store.DeviceCode(id)
}
