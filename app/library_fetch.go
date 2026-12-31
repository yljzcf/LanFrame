package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"lanreview/internal/library"
)

// 把原图存到本机：
//
//   - 管理员的电脑自动存全部；创建人、上传过造型的人自动存自己参与的那几项；
//   - 其他人只存点过下载的。存完以后创建人又加了图，不自动更新，免得剪辑工程里正用着的文件变了，由他自己点；
//   - 存全了才写一条记录，说明这台电脑上有一份。

const libFetchers = 3 // 同时取几张

// libJob 是一项正在存到本机的资产。
type libJob struct {
	total, got int64
	err        string
}

// keeps 判断这台电脑该不该自动存全一项资产。
func (a *App) keeps(s *library.State, x *library.Asset) bool {
	me := a.me().ID
	return !x.Gone() && !x.Left[me] && (me == libraryAdmin || s.Uploaded(me, x.ID))
}

// needs 返回一张还缺的原图有多大，不缺时是 0。
func (l *assetLib) needs(hash string) int64 {
	l.mu.Lock()
	lib, files, listed := l.lib, l.files, slices.Contains(l.need.Files, hash)
	l.mu.Unlock()
	if !listed {
		return 0
	}
	if _, ok := files.Path(hash); ok {
		return 0
	}
	s, size := lib.State(), int64(0)
	for _, id := range s.Users(hash) { // 有人写错大小的话，以大的为准，内容还会再核对
		for _, f := range s.FilesOf(id) {
			if f.Hash == hash {
				size = max(size, min(f.Size, maxImageFile))
			}
		}
	}
	return size
}

// libraryWork 看一遍资产库，做该做的事。返回 true 表示还没做完，马上接着来。
func (a *App) libraryWork() (more bool) {
	l := a.lib
	l.workMu.Lock()
	defer l.workMu.Unlock()
	lib, files := l.now()
	if lib == nil {
		return false
	}
	boot, n := lib.Version()
	l.mu.Lock()
	asked := slices.Clone(l.asked)
	idle := l.checked == libVersion{boot, n} && len(l.jobs) == 0 && len(l.need.Thumbs) == 0 && !l.waiting && len(l.freed) == 0 && time.Since(l.fullAt) < libRecheck
	l.checked = libVersion{boot, n}
	l.mu.Unlock()
	if idle {
		return false
	}
	s, me := lib.State(), a.me().ID
	if err := files.Rebuild(s); err != nil {
		log.Printf("「资产保存」里的原图没有认完，稍后再试：%v", err)
		return false
	}
	a.tellGroup(s)
	a.takeNames(s)

	var todo []string         // 用户点的在前
	var rest []*library.Asset // 存着、但不用再自动存的
	for _, id := range asked {
		if x := s.Assets[id]; x == nil || x.Gone() {
			l.askDownload(id, false)
		} else {
			todo = append(todo, id)
		}
	}
	for id, x := range s.Assets {
		switch {
		case slices.Contains(asked, id):
		case a.keeps(s, x):
			todo = append(todo, id)
		case files.Folder(id) != "":
			rest = append(rest, x)
		}
	}

	type want struct {
		asset string
		f     library.File
	}
	var wants []want
	need := libNeed{Thumbs: []string{}, Files: []string{}}
	jobs := map[string]*libJob{}
	for _, id := range todo {
		missing := files.Missing(s, id)
		if n := len(missing); n > 0 && (n < len(s.FilesOf(id)) || files.Folder(id) == "") { // 没收全的，先把有的放好；放好了没记下的，也在这时认出来
			if err := files.Place(s, id, a.leaveAlone(s, id), trashPath); err != nil {
				log.Printf("资产「%s」没有存好：%v", s.Assets[id].Name, err)
			}
			missing = files.Missing(s, id)
		}
		if len(missing) == 0 {
			if err := a.settle(s, files, id); err != nil {
				jobs[id] = &libJob{err: explain(err).Error()}
				log.Printf("资产「%s」没有存好：%v", s.Assets[id].Name, err)
			}
			continue
		}
		if h, ok := s.Assets[id].Holders[me]; ok && h.Have != "" && h.Have == s.Digest(id) {
			a.notComplete(id, h.Have) // 以前存全过，现在缺了（换了电脑、误删了）：马上说明，别人才不会以为这里有
		}
		job := &libJob{}
		for _, f := range s.FilesOf(id) {
			job.total += f.Size
		}
		job.got = job.total
		for _, f := range missing {
			job.got -= f.Size
			wants = append(wants, want{id, f})
			if len(need.Files) < maxNeed {
				need.Files = append(need.Files, f.Hash)
			}
		}
		jobs[id] = job
	}
	waiting := false
	for _, x := range rest { // 该存的都放好了再清理，几项资产共用的图才不会先没了
		waiting = a.letGo(s, files, x) || waiting
	}
	a.sweep(s, files, todo)
	for hash := range s.Thumbs() {
		if len(need.Thumbs) < maxNeed && !files.HasThumb(hash) {
			need.Thumbs = append(need.Thumbs, hash)
		}
	}
	l.mu.Lock()
	for id, j := range jobs {
		if old := l.jobs[id]; old != nil && j.err == "" {
			j.err = old.err
		}
	}
	l.jobs, l.need, l.waiting, l.fullAt = jobs, need, waiting, time.Now()
	l.mu.Unlock()
	if len(wants) == 0 {
		return false
	}

	free, ferr := freeSpace(files.Root())
	low := false
	begin, queue := time.Now(), make(chan want)
	var wg sync.WaitGroup
	var mu sync.Mutex
	progress := false
	for range libFetchers {
		wg.Go(func() {
			for w := range queue {
				err := a.fetchOriginal(s, files, w.asset, w.f)
				mu.Lock()
				progress = progress || err == nil
				if errors.Is(err, errBusy) {
					err = nil // 有人正在送来，送完会再看一遍
				}
				mu.Unlock()
				l.mu.Lock()
				if j := l.jobs[w.asset]; j != nil {
					if j.err = ""; err != nil {
						j.err = explain(err).Error()
					}
				}
				l.mu.Unlock()
			}
		})
	}
	for _, w := range wants {
		if time.Since(begin) > roundBudget {
			break
		}
		keep := uint64(autoKeepFree)
		if slices.Contains(asked, w.asset) { // 用户自己点的，留一点余地就行
			keep = 1 << 30
		}
		if ferr == nil && free < keep+uint64(w.f.Size) {
			low = true
			l.mu.Lock()
			if j := l.jobs[w.asset]; j != nil {
				j.err = "磁盘快满了，腾出空间后会接着存"
			}
			l.mu.Unlock()
			continue
		}
		free -= uint64(w.f.Size)
		queue <- w
	}
	close(queue)
	wg.Wait()
	l.mu.Lock()
	l.low = low
	l.mu.Unlock()
	return progress
}

// settle：原图齐了，按名字放好，再写一条记录说这台电脑上有一份。
func (a *App) settle(s *library.State, files *library.Files, id string) error {
	me, digest := a.me().ID, s.Digest(id)
	if h, ok := s.Assets[id].Holders[me]; ok && h.Have == digest && files.Folder(id) != "" {
		return a.lib.askDownload(id, false)
	}
	if err := files.Place(s, id, a.leaveAlone(s, id), trashPath); err != nil {
		return err
	}
	err := a.libCommit(func(now *library.State) ([]library.Change, error) {
		x := now.Assets[id]
		if now.Digest(id) != digest || x.Gone() || x.Left[me] && !s.Assets[id].Left[me] { // 刚又改了，或者刚被用户清理了，下一轮再看
			return nil, nil
		}
		return []library.Change{{Kind: library.KindHold, Key: library.HoldKey(id, me), Data: library.HoldData{On: true, Have: digest}}}, nil
	})
	if err != nil {
		return err
	}
	return a.lib.askDownload(id, false)
}

// leaveAlone 是用不着了也不能动的图：管理员彻底清理了一套造型，别人电脑上已经存着的留着，由他自己管。
func (a *App) leaveAlone(s *library.State, id string) map[string]bool {
	if a.isLibraryAdmin() {
		return nil
	}
	return s.Dropped(id)
}

// notComplete 说明本机这份不全了。have 是以前说的那一版。
func (a *App) notComplete(id, have string) {
	me := a.me().ID
	err := a.libCommit(func(now *library.State) ([]library.Change, error) {
		if x := now.Assets[id]; x == nil || x.Gone() || x.Holders[me].Have != have {
			return nil, nil
		}
		return []library.Change{{Kind: library.KindHold, Key: library.HoldKey(id, me), Data: library.HoldData{On: true}}}, nil
	})
	if err != nil {
		log.Printf("没能说明本机缺原图：%v", err)
	}
}

// sweep 清掉暂存里没用的。管理员还没收全的、刚上传还没提交的都要留着，哪怕是很久以前的。
func (a *App) sweep(s *library.State, files *library.Files, todo []string) {
	keep := map[string]bool{}
	for id, x := range s.Assets {
		if !x.Gone() && (!s.Safe(id) || slices.Contains(todo, id)) {
			for _, f := range s.FilesOf(id) {
				keep[f.Hash] = true
			}
		}
	}
	thumbs := s.Thumbs()
	a.lib.mu.Lock()
	for hash, f := range a.lib.staged {
		keep[hash], thumbs[f.Thumb] = true, true
	}
	a.lib.mu.Unlock()
	files.Sweep(keep)
	files.SweepThumbs(thumbs)
}

// letGo 处理本机存着、不用再自动存的资产。返回 true 表示想清理、还不能删，要接着看。
func (a *App) letGo(s *library.State, files *library.Files, x *library.Asset) (waiting bool) {
	me := a.me().ID
	h, holds := x.Holders[me]
	var err error
	switch {
	case x.Purged && !a.isLibraryAdmin(): // 彻底清理不动别人已经存着的文件，从此由他自己管
		err = files.Forget(s, x.ID)
	case x.Purged || x.Gone() || x.Left[me] && a.isLibraryAdmin():
		err = files.Drop(s, x.ID, trashPath)
	case x.Left[me] && !s.Safe(x.ID): // 管理员那里还没有收全，先留着
		return true
	case x.Left[me] && s.Uploaded(me, x.ID) && !a.adminHas(s.FilesOf(x.ID)): // 上传人的再当场核实一次
		return true
	case x.Left[me]:
		err = files.Drop(s, x.ID, trashPath)
	case holds && h.Have == s.Digest(x.ID) && len(files.Missing(s, x.ID)) > 0: // 点过下载的，自己在访达里删了
		a.notComplete(x.ID, h.Have)
	}
	if err != nil {
		log.Printf("清理本机的「%s」没有成功：%v", x.Name, err)
	}
	return false
}

// adminHas 当场问管理员的电脑，这些原图是不是都好好地存着。不在线、问不到都算没有。
func (a *App) adminHas(list []library.File) bool {
	for _, d := range a.peers.Snapshot() {
		if d.ID != libraryAdmin || !d.Online {
			continue
		}
		var hashes []string
		for _, f := range list {
			hashes = append(hashes, f.Hash)
		}
		body, err := json.Marshal(hashes)
		if err != nil {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
		defer cancel()
		resp, err := a.libRequest(ctx, a.client, http.MethodPost, d, "/peer/library/has", nil, bytes.NewReader(body))
		if err != nil {
			return false
		}
		data, err := readBody(resp, "/peer/library/has", bigReply)
		var got struct{ Missing []string }
		return err == nil && json.Unmarshal(data, &got) == nil && got.Missing != nil && len(got.Missing) == 0
	}
	return false
}

// sources 是可能有这项资产原图的在线电脑，最可能有的在前。
func (a *App) sources(s *library.State, id string) []Device {
	x, digest := s.Assets[id], s.Digest(id)
	rank := func(d Device) int {
		h, holds := x.Holders[d.ID]
		switch {
		case holds && h.Have == digest:
			return 0
		case d.ID == libraryAdmin:
			return 1
		case s.Uploaded(d.ID, id):
			return 2
		case holds:
			return 3
		}
		return 9
	}
	list := slices.DeleteFunc(a.peers.Snapshot(), func(d Device) bool { return !d.Online || rank(d) == 9 })
	slices.SortStableFunc(list, func(x, y Device) int { return rank(x) - rank(y) })
	return list
}

// errBusy：同一张图别处正在取，或者有人正在送来。
var errBusy = errors.New("正在取这张图")

var errNoSource = errors.New("存着原图的电脑都不在线，等它们上线后会自动接着存")

// fetchOriginal 从有的人那里取一张原图，一个不行换下一个。
func (a *App) fetchOriginal(s *library.State, files *library.Files, asset string, f library.File) error {
	done, _ := a.lib.flights.begin("file/" + f.Hash)
	if done == nil {
		return errBusy
	}
	defer done()
	if _, ok := files.Path(f.Hash); ok {
		return nil
	}
	err := errNoSource
	for _, d := range a.sources(s, asset) {
		if a.lib.lacks(d.ID, f.Hash) {
			continue
		}
		if err = a.fetchFrom(d, files, asset, f); err == nil {
			return nil
		}
		var no *replyError
		if errors.As(err, &no) {
			a.lib.noteLack(d.ID, f.Hash)
			err = errNoSource
		}
	}
	return err
}

func (a *App) fetchFrom(d Device, files *library.Files, asset string, f library.File) error {
	part := files.PartPath(f.Hash)
	var off int64
	if st, err := os.Stat(part); err == nil && st.Size() < f.Size {
		off = st.Size()
	}
	ctx, alive, stop := a.patient(context.Background(), d.ID)
	defer stop()
	header := http.Header{}
	if off > 0 {
		header.Set("Range", fmt.Sprintf("bytes=%d-", off))
	}
	path := "/peer/library/file/" + f.Hash
	resp, err := a.libRequest(ctx, a.stream, http.MethodGet, d, path, header, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		off = 0
	case http.StatusPartialContent:
		if err := rangeStart(resp, off, f.Size); err != nil {
			os.Remove(part)
			return err
		}
	default:
		return &replyError{path, resp.StatusCode}
	}
	out, err := openPart(part, off)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(counted{watched{resp.Body, alive}, a.lib, asset}, f.Size-off+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err // 断点留着，下次接着取
	}
	if err := files.PutPart(f.Hash); err != nil {
		log.Printf("%s 给的原图不能用：%v", d.Name, err)
		return &replyError{path, resp.StatusCode} // 过一阵再问他，先找别人
	}
	return nil
}

// counted 边收边记进度，给网页看。
type counted struct {
	io.Reader
	l     *assetLib
	asset string
}

func (c counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	if n > 0 {
		c.l.mu.Lock()
		if j := c.l.jobs[c.asset]; j != nil {
			j.got += int64(n)
		}
		c.l.mu.Unlock()
	}
	return n, err
}
