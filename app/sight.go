package main

import (
	"encoding/json"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"lanreview/internal/library"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 认一张图是单人头像、单人全身、多视图还是拼图，提醒放错图位的。用系统自带的识别，只有 Mac 能认，都在本机算。
//
//	POST /api/library/sight     内容是一张图，返回 {kind}。选图时网页拿缩小过的来问
//	GET  /api/library/check     管理员检查全库，返回认出来的结果；还没认完的在后台接着认，left 是还差几张
//	POST /api/library/check/ok  {id} 这张没放错，以后不再提醒
//
// 只提醒，不拦着：会有看错的时候。该放哪个图位由网页判断，见 lib-sight.js。

// 认出来的是哪一种。认不准的是空的，不提醒。
const (
	sightHead     = "head"     // 单人的头部
	sightHeadTurn = "headTurn" // 几个角度的头部
	sightBody     = "body"     // 单人的全身
	sightBodyTurn = "bodyTurn" // 几个角度的全身
	sightCollage  = "collage"  // 头部和全身拼在一起，上下几排
)

// 数是照 2026-12-31 库里的 99 张图定的，中间都空得很开。脸占图高多少：单人头像 0.28 以上，单人全身 0.1 左右；
// 头部多视图 0.34 以上，全身多视图 0.1 以下，头部和全身拼在一起的在 0.15 到 0.23 之间。
const (
	bigFace  = .2  // 单人：算头像
	tallBody = .6  // 单人：人占图高多少算全身
	turnHead = .3  // 多人：脸有这么大是头部多视图
	turnBody = .13 // 多人：脸只有这么大是全身多视图，两个中间的是拼图
	rowGap   = .02 // 上下错开这么多算两排
)

func kindOfSight(s *platform.Sight) string {
	face, tall := 0., 0.
	for _, b := range s.Faces {
		face = max(face, b.H)
	}
	for _, b := range s.Full {
		tall = max(tall, b.H)
	}
	if len(s.Faces) >= 2 || len(s.Upper) >= 3 {
		switch {
		case twoRows(slices.Concat(s.Faces, s.Upper, s.Full)) || face > turnBody && face < turnHead:
			return sightCollage
		case face >= turnHead:
			return sightHeadTurn
		}
		return sightBodyTurn
	}
	switch {
	case face >= bigFace:
		return sightHead
	case face > 0 && tall > tallBody:
		return sightBody
	}
	return ""
}

// twoRows：有一处整个在另一处的下面。几个角度并排放的，都在同一排。
func twoRows(all []platform.Box) bool {
	for _, a := range all {
		for _, b := range all {
			if a.Y+a.H+rowGap < b.Y {
				return true
			}
		}
	}
	return false
}

// ---- 检查全库 ----

const (
	sightName  = "识别.json"
	sightRules = 1 // 判断的规则改了就加一，重新认一遍
)

// checkSlots 是要检查的图位。氛围图什么场面都有，只看是不是拼图，见 lib-sight.js 的 misfit。
var checkSlots = []string{"headFront", "headTurn", "bodyFront", "bodyTurn", "mood"}

type sightBook struct {
	Rules int               `json:"rules"`
	Kinds map[string]string `json:"kinds"` // 原图的哈希 -> 哪一种，认不准的是空的
	Fine  []string          `json:"fine"`  // 图位/哈希，管理员说没放错的
}

type sights struct {
	mu   sync.Mutex
	book *sightBook
	busy bool
}

func (a *App) sightPath(files *library.Files) string {
	return filepath.Join(library.MetaDir(files.Root()), sightName)
}

func (a *App) sightBookLocked(files *library.Files) *sightBook {
	if a.sights.book == nil {
		b := &sightBook{}
		store.LoadJSON(a.sightPath(files), b) // 没有或者坏了，就重新认
		if b.Rules != sightRules || b.Kinds == nil {
			b.Rules, b.Kinds = sightRules, map[string]string{}
		}
		a.sights.book = b
	}
	return a.sights.book
}

// toCheck 是全库要检查的图：原图的哈希 -> 小图的哈希。非人的认不了。
func toCheck(s *library.State) map[string]string {
	out := map[string]string{}
	for _, x := range s.Shown() {
		if x.Scene || x.Gender == "非人" {
			continue
		}
		for _, l := range s.LooksOf(x.ID) {
			for _, slot := range checkSlots {
				for _, f := range l.Files[slot] {
					out[f.Hash] = f.Thumb
				}
			}
		}
	}
	return out
}

type checkView struct {
	Can   bool              `json:"can"`
	Left  int               `json:"left"`
	Total int               `json:"total"`
	Kinds map[string]string `json:"kinds"`
	Fine  []string          `json:"fine"`
}

func (a *App) checkLibrary() (*checkView, error) {
	if !a.isLibraryAdmin() {
		return nil, errAdmin
	}
	lib, files := a.lib.now()
	if lib == nil {
		return nil, errNoLibrary
	}
	want := toCheck(lib.State())
	a.sights.mu.Lock()
	defer a.sights.mu.Unlock()
	book := a.sightBookLocked(files)
	todo := map[string]string{}
	for hash, thumb := range want {
		if _, ok := book.Kinds[hash]; !ok && files.HasThumb(thumb) {
			todo[hash] = thumb
		}
	}
	if len(todo) > 0 && !a.sights.busy && platform.CanLook {
		a.sights.busy = true
		go a.lookAtAll(files, todo)
	}
	kinds := maps.Clone(book.Kinds)
	maps.DeleteFunc(kinds, func(hash, _ string) bool { _, ok := want[hash]; return !ok })
	return &checkView{platform.CanLook, len(todo), len(want), kinds, append([]string{}, book.Fine...)}, nil
}

// lookAtAll 一张张认，认好的随时能看到，全部认完再存。
func (a *App) lookAtAll(files *library.Files, todo map[string]string) {
	for hash, thumb := range todo {
		kind := ""
		if data, err := os.ReadFile(files.ThumbPath(thumb)); err == nil {
			if s, err := lookAt(data); err == nil {
				kind = kindOfSight(s)
			}
		}
		a.sights.mu.Lock()
		a.sights.book.Kinds[hash] = kind
		a.sights.mu.Unlock()
	}
	a.sights.mu.Lock()
	defer a.sights.mu.Unlock()
	a.sights.busy = false
	if err := store.SaveJSON(a.sightPath(files), a.sights.book); err != nil {
		log.Printf("没能记下认过的图，下次再认：%v", err)
	}
}

var lookAt = platform.Look // 测试里换成假的

func (a *App) sightFine(id string) error {
	if !a.isLibraryAdmin() {
		return errAdmin
	}
	_, files := a.lib.now()
	if files == nil {
		return errNoLibrary
	}
	a.sights.mu.Lock()
	defer a.sights.mu.Unlock()
	book := a.sightBookLocked(files)
	if slices.Contains(book.Fine, id) {
		return nil
	}
	next := *book
	next.Fine = append(slices.Clone(book.Fine), id)
	if err := store.SaveJSON(a.sightPath(files), &next); err != nil {
		return err
	}
	a.sights.book = &next
	return nil
}

func (a *App) sightAPI(api *http.ServeMux) {
	api.HandleFunc("POST /api/library/describe/{kind}", a.apiDescribe) // 见 describe.go
	api.HandleFunc("POST /api/library/sight", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		kind := ""
		if err == nil && platform.CanLook {
			if s, err := lookAt(data); err == nil {
				kind = kindOfSight(s)
			}
		}
		writeJSON(w, map[string]string{"kind": kind}) // 认不出来就不提醒，不报错
	})
	api.HandleFunc("GET /api/library/check", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.checkLibrary()
		if err != nil {
			reply(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("POST /api/library/check/ok", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ID string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&b); err != nil || b.ID == "" || len(b.ID) > 100 {
			http.Error(w, "请求不对，请刷新页面再试", http.StatusBadRequest)
			return
		}
		reply(w, a.sightFine(b.ID))
	})
}
