package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/rating"
	"lanreview/internal/store"
)

// 角色评分。规则和算分见 internal/rating，手机的网页见 rating_phone.go。
//
//   - 出题、收票、算分都在管理员的电脑上，票只存在那里：走资料的同步记录的话，谁投了什么大家都看得到；
//   - 别人的网页问自己电脑上的程序，程序用这台电脑的身份签名，转给管理员的电脑；手机直接连管理员的电脑；
//   - 算好的全库分签上名，像「开放」的说明那样在同事之间转发，只留最新的一份，管理员关机时也看得到。

const (
	rateDomain  = "lanreview-rating-1"
	scoreDomain = "lanreview-scores-1"
	scoreEvery  = 30 * time.Second // 全库分最多隔这么久发一次
	maxRateBody = 256 << 10
)

type rater struct {
	mu     sync.Mutex
	engine *rating.Engine // 只有管理员的电脑上有
	root   string         // 是哪个「资产库」文件夹里的
	seen   libVersion     // 给 engine 的是资料的哪一版

	scoreMu sync.Mutex
	doc     *scoreDoc
	table   *rating.Table // doc 里的
	made    time.Time     // 上次算好发出去的时间

	callMu sync.Mutex
	calls  map[string]time.Time // 用过的随机数，见 fresh
	ahead  atomic.Int64         // 管理员的时间比这台电脑快多少毫秒

	phones *phoneBook
}

// scoreDoc 是管理员签过名的全库分。
type scoreDoc struct {
	At   int64           `json:"at"`
	Data json.RawMessage `json:"data"`
	Sig  string          `json:"sig"`
}

// payload 是签名的内容。存进硬盘时 JSON 会加上缩进，签名和核对都用去掉空白的样子。
func (d *scoreDoc) payload() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%d\n", d.At)
	if json.Compact(&b, d.Data) != nil {
		return nil
	}
	return b.Bytes()
}

// read 核对签名，读出分数。
func (d *scoreDoc) read() (*rating.Table, error) {
	if d == nil || d.At <= 0 || !store.VerifyBytes(libraryAdmin, d.Sig, scoreDomain, d.payload()) {
		return nil, errors.New("分数的签名不对")
	}
	t := &rating.Table{}
	if err := json.Unmarshal(d.Data, t); err != nil {
		return nil, err
	}
	return t, nil
}

func scorePath(files *library.Files) string {
	return filepath.Join(library.MetaDir(files.Root()), "评分", "全库分.json")
}

// votesPath 是投票记录。单独一个文件，只往后加，以后要备份时拷它就行。
func votesPath(files *library.Files) string {
	return filepath.Join(library.MetaDir(files.Root()), "评分", "投票记录.jsonl")
}

// ---- 管理员的电脑：出题、收票 ----

var errRateOff = errors.New("管理员的电脑没有开，开机后就能继续评")

// rateEngine 给出题的东西，图和资料的最新一版对上。不是管理员的电脑返回空。
func (a *App) rateEngine() (*rating.Engine, *library.State, error) {
	lib, files := a.lib.now()
	if !a.isLibraryAdmin() || lib == nil {
		return nil, nil, errNoLibrary
	}
	r := a.rater
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.engine == nil || r.root != files.Root() {
		e, err := rating.Open(votesPath(files))
		if err != nil {
			return nil, nil, fmt.Errorf("投票记录打不开：%w", err)
		}
		r.engine, r.root, r.seen = e, files.Root(), libVersion{}
	}
	boot, n := lib.Version()
	s := lib.State()
	if now := (libVersion{boot, n}); now != r.seen {
		pics, looks := ratedPics(s)
		if err := r.engine.SetPics(pics, looks, time.Now()); err != nil {
			return nil, nil, err
		}
		r.seen = now
	}
	return r.engine, s, nil
}

// canRate：非人不参加评分，清理了的退出评分。
func canRate(x *library.Asset) bool {
	return x.Cleaned == nil && (x.Gender == "男" || x.Gender == "女") && slices.Contains(styles, x.Style)
}

// ratedPics 列出参加评分的图和造型。同一项资产的几套造型沿用同一张头部，只算一张。
func ratedPics(s *library.State) (pics []rating.Pic, looks []rating.Look) {
	list := s.Shown()
	slices.SortFunc(list, func(a, b *library.Asset) int {
		return cmp.Or(cmp.Compare(a.Created, b.Created), cmp.Compare(a.ID, b.ID))
	})
	for _, x := range list {
		if !canRate(x) {
			continue
		}
		at := map[string]int{}
		for _, l := range s.LooksOf(x.ID) {
			if l.Cleaned != nil {
				continue
			}
			look := rating.Look{ID: l.ID, Asset: x.ID, Style: x.Style, Gender: x.Gender}
			add := func(kind, hash string) {
				pool := rating.PoolOf(kind, x.Style, x.Gender)
				id := rating.PicID(pool, hash)
				if i, ok := at[id]; ok {
					pics[i].Owners = append(pics[i].Owners, l.Owner)
					return
				}
				at[id] = len(pics)
				pics = append(pics, rating.Pic{ID: id, Hash: hash, Type: kind, Pool: pool, Asset: x.ID, Owners: []string{x.Owner, l.Owner}})
			}
			for _, f := range l.Files["headFront"] {
				look.Head = f.Hash
				add(rating.Head, f.Hash)
			}
			for _, f := range l.Files["mood"] {
				look.Moods = append(look.Moods, f.Hash)
				add(rating.Mood, f.Hash)
			}
			looks = append(looks, look)
		}
	}
	return pics, looks
}

type ratePic struct {
	ID    string `json:"id"`
	Thumb string `json:"thumb"`
	W     int    `json:"w"`
	H     int    `json:"h"`
}

type rateDuel struct {
	ID string  `json:"id"`
	A  ratePic `json:"a"`
	B  ratePic `json:"b"`
}

type rateBoard struct {
	Duels    []rateDuel `json:"duels"`
	Today    int        `json:"today"`
	Fresh    int        `json:"fresh"`
	MinView  int        `json:"minView"`
	FailSkip int        `json:"failSkip"`
}

type rateVote struct {
	ID     string `json:"id"`
	Choice int    `json:"choice"`
}

type rateResult struct {
	ID string `json:"id"`
	rating.Result
}

type rateReply struct {
	Who     string       `json:"who"`
	Results []rateResult `json:"results"`
	Board   rateBoard    `json:"board"`
}

type rateBody struct {
	Votes []rateVote `json:"votes"` // 按投的先后
	Skip  []string   `json:"skip"`  // 这次使用中加载不出来的图
	ID    string     `json:"id"`
	Pic   string     `json:"pic"`
}

// rateOp 替一个人做一件事，只在管理员的电脑上跑。
func (a *App) rateOp(who, op string, b rateBody) (any, error) {
	e, s, err := a.rateEngine()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	switch op {
	case "next": // 先收票，再补题
		if len(b.Votes) > 50 || len(b.Skip) > 1000 {
			return nil, rating.ErrVote
		}
		if err := e.Join(who, now); err != nil {
			return nil, err
		}
		out := rateReply{Who: a.personName(s, who), Results: []rateResult{}}
		for _, v := range b.Votes {
			res, err := e.Vote(who, v.ID, v.Choice, now)
			if errors.Is(err, rating.ErrVote) { // 不认识的题说清楚，不能让他一直重送
				res, err = rating.Result{Choice: v.Choice, Reason: err.Error()}, nil
			}
			if err != nil {
				return nil, err
			}
			out.Results = append(out.Results, rateResult{v.ID, res})
		}
		board, err := e.Next(who, b.Skip, now)
		if err != nil {
			return nil, err
		}
		out.Board = rateBoard{Duels: []rateDuel{}, Today: board.Today, Fresh: board.Fresh, MinView: board.View, FailSkip: board.Fails}
		for _, d := range board.Duels {
			out.Board.Duels = append(out.Board.Duels, rateDuel{d.ID, picOf(s, d.A), picOf(s, d.B)})
		}
		return out, nil
	case "fail":
		return map[string]bool{"ok": true}, e.Fail(who, b.ID, b.Pic, now)
	case "mine":
		return e.Mine(who), nil
	case "phone":
		base, err := a.phoneURL()
		if err != nil {
			return nil, err
		}
		return a.rater.phones.invite(who, b.ID, base)
	case "phones":
		return a.rater.phones.of(who), nil
	case "unbind":
		return map[string]bool{"ok": true}, a.rater.phones.unbind(who, b.ID)
	}
	return nil, errors.New("不认识的操作，请把程序更新到最新")
}

// picOf 找出一张图的小图和尺寸。
func picOf(s *library.State, id string) ratePic {
	hash := id[strings.LastIndex(id, "/")+1:]
	for _, asset := range s.Users(hash) {
		for _, f := range s.FilesOf(asset) {
			if f.Hash == hash {
				return ratePic{id, f.Thumb, f.W, f.H}
			}
		}
	}
	return ratePic{ID: id}
}

// ---- 别人的电脑：转给管理员的电脑 ----

// rateCall 是签了名的请求。带着时间和随机数，管理员只认一次：局域网里是明文，截到的人不能拿去再用。
type rateCall struct {
	From  string          `json:"from"`
	At    int64           `json:"at"`
	Nonce string          `json:"nonce"`
	Body  json.RawMessage `json:"body"`
	Sig   string          `json:"sig"`
}

func (c *rateCall) payload(op string) []byte {
	return fmt.Appendf(nil, "%s\n%s\n%d\n%s\n%s", libraryAdmin, op, c.At, c.Nonce, c.Body)
}

const (
	callLife   = 5 * time.Minute   // 两台电脑的时间可以差这么多
	timeHeader = "X-LanFrame-Time" // 差得太多时，管理员告诉对方现在几点，对方照着再来一次
)

// fresh 记下用过的随机数，用过的不认。
func (r *rater) fresh(c *rateCall, now time.Time) bool {
	r.callMu.Lock()
	defer r.callMu.Unlock()
	for k, at := range r.calls {
		if now.Sub(at) > 2*callLife {
			delete(r.calls, k)
		}
	}
	key := c.From + "/" + c.Nonce
	if _, used := r.calls[key]; used || len(c.Nonce) < 16 {
		return false
	}
	if r.calls == nil {
		r.calls = map[string]time.Time{}
	}
	r.calls[key] = now
	return true
}

func (a *App) apiRate(w http.ResponseWriter, r *http.Request) {
	op := r.PathValue("op")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRateBody))
	if err != nil {
		reply(w, err)
		return
	}
	if len(body) == 0 {
		body = []byte("{}")
	}
	if a.isLibraryAdmin() {
		if op != "phone" {
			a.answerRate(w, a.me().ID, op, body)
		} else if in, err := a.ownPhone(); err != nil {
			reply(w, err)
		} else {
			writeJSON(w, in)
		}
		return
	}
	var admin *Device
	for _, d := range a.peers.Snapshot() {
		if d.ID == libraryAdmin && d.Online {
			admin = &d
		}
	}
	if admin == nil {
		httpErr(w, errRateOff, http.StatusServiceUnavailable)
		return
	}
	var small bytes.Buffer
	if json.Compact(&small, body) != nil {
		reply(w, rating.ErrVote)
		return
	}
	var invite *phoneInvite
	if op == "phone" { // 码在这里生成，管理员只拿到哈希，中间的人截了也扫不了
		invite = newInvite()
		small.Reset()
		fmt.Fprintf(&small, `{"id":%q}`, hashOf(invite.code))
	}
	resp, err := a.callAdmin(r.Context(), *admin, op, small.Bytes())
	if err == nil && resp.StatusCode == http.StatusConflict && resp.Header.Get(timeHeader) != "" { // 两边的时间差太多，对准了再来
		if at, e := strconv.ParseInt(resp.Header.Get(timeHeader), 10, 64); e == nil {
			resp.Body.Close()
			a.rater.ahead.Store(at - time.Now().UnixMilli())
			resp, err = a.callAdmin(r.Context(), *admin, op, small.Bytes())
		}
	}
	if err != nil {
		httpErr(w, errRateOff, http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, bigReply))
	switch {
	case err != nil:
		httpErr(w, errRateOff, http.StatusServiceUnavailable)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		httpErr(w, errors.New("管理员的电脑还没有更新到能评分的版本"), http.StatusServiceUnavailable)
	case invite != nil && resp.StatusCode == http.StatusOK:
		if err := invite.fill(out); err != nil {
			reply(w, err)
			return
		}
		writeJSON(w, invite)
	default:
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		w.Write(out)
	}
}

func (a *App) callAdmin(ctx context.Context, admin Device, op string, body []byte) (*http.Response, error) {
	call := rateCall{From: a.me().ID, At: time.Now().UnixMilli() + a.rater.ahead.Load(), Nonce: store.RandomHex(16), Body: body}
	call.Sig = a.me().SignBytes(rateDomain, call.payload(op))
	data, err := json.Marshal(call)
	if err != nil {
		return nil, err
	}
	return a.libRequest(ctx, a.client, http.MethodPost, admin, "/peer/rating/"+op, http.Header{"Content-Type": {"application/json"}}, bytes.NewReader(data))
}

// ownPhone 是管理员给自己绑手机。
func (a *App) ownPhone() (*phoneInvite, error) {
	at, err := a.phoneURL()
	if err != nil {
		return nil, err
	}
	in := newInvite()
	base, err := a.rater.phones.invite(a.me().ID, hashOf(in.code), at)
	if err != nil {
		return nil, err
	}
	in.phoneBase = *base
	return in, in.draw()
}

// answerRate 在管理员的电脑上回答。还没准备好的回 503，网页会过一会儿再试，票先留着。
func (a *App) answerRate(w http.ResponseWriter, who, op string, body []byte) {
	var b rateBody
	if json.Unmarshal(body, &b) != nil {
		reply(w, rating.ErrVote)
		return
	}
	out, err := a.rateOp(who, op, b)
	switch {
	case errors.Is(err, errNoLibrary):
		httpErr(w, err, http.StatusServiceUnavailable)
	case err != nil:
		reply(w, err)
	default:
		writeJSON(w, out)
	}
}

func (a *App) ratingRoutes(peer *http.ServeMux) {
	peer.HandleFunc("POST /peer/rating/{op}", func(w http.ResponseWriter, r *http.Request) {
		if !a.isLibraryAdmin() {
			httpErr(w, errAdmin, http.StatusForbidden)
			return
		}
		var c rateCall
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*maxRateBody)).Decode(&c); err != nil {
			httpErr(w, rating.ErrVote, http.StatusBadRequest)
			return
		}
		op := r.PathValue("op")
		if !store.ValidDeviceID(c.From) || !store.VerifyBytes(c.From, c.Sig, rateDomain, c.payload(op)) {
			httpErr(w, errors.New("签名不对"), http.StatusForbidden)
			return
		}
		now := time.Now()
		if gap := now.Sub(time.UnixMilli(c.At)); gap > callLife || gap < -callLife {
			w.Header().Set(timeHeader, strconv.FormatInt(now.UnixMilli(), 10))
			httpErr(w, errors.New("两台电脑的时间差得太多"), http.StatusConflict)
			return
		}
		if !a.rater.fresh(&c, now) {
			httpErr(w, errors.New("这个请求已经用过了"), http.StatusForbidden)
			return
		}
		a.answerRate(w, c.From, op, c.Body)
	})
	peer.HandleFunc("GET /peer/scores", func(w http.ResponseWriter, r *http.Request) {
		doc, _ := a.scoreDoc()
		if doc == nil {
			http.Error(w, "还没有分数", http.StatusNotFound)
			return
		}
		data, err := json.Marshal(doc)
		if err != nil {
			httpErr(w, err, http.StatusInternalServerError)
			return
		}
		writeList(w, r, data)
	})
	peer.HandleFunc("POST /peer/scores", func(w http.ResponseWriter, r *http.Request) { // 连得过来的人送来的
		var doc scoreDoc
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bigReply)).Decode(&doc)
		if err == nil {
			err = a.takeScores(&doc)
		}
		reply(w, err)
	})
}

// ---- 全库分 ----

func (a *App) scoreDoc() (*scoreDoc, *rating.Table) {
	r := a.rater
	r.scoreMu.Lock()
	defer r.scoreMu.Unlock()
	return r.doc, r.table
}

// scoresAt 是手上全库分的时间，跟着基本信息告诉别人。
func (a *App) scoresAt() int64 {
	if doc, _ := a.scoreDoc(); doc != nil {
		return doc.At
	}
	return 0
}

func saveScores(files *library.Files, doc *scoreDoc) error {
	path := scorePath(files)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return store.SaveJSON(path, doc)
}

// loadScores 读出上次存的全库分。
func (a *App) loadScores(files *library.Files) {
	r := a.rater
	r.scoreMu.Lock()
	defer r.scoreMu.Unlock()
	r.doc, r.table, r.made = nil, nil, time.Time{}
	var doc scoreDoc
	if store.LoadJSON(scorePath(files), &doc) != nil {
		return
	}
	if t, err := doc.read(); err == nil {
		r.doc, r.table = &doc, t
	}
}

// takeScores 收下比手上新的全库分。
func (a *App) takeScores(doc *scoreDoc) error {
	_, files := a.lib.now()
	if files == nil || a.isLibraryAdmin() || doc.At <= a.scoresAt() {
		return nil
	}
	t, err := doc.read()
	if err != nil {
		return err
	}
	r := a.rater
	r.scoreMu.Lock()
	defer r.scoreMu.Unlock()
	if r.doc != nil && doc.At <= r.doc.At {
		return nil
	}
	if err := saveScores(files, doc); err != nil {
		return err
	}
	r.doc, r.table = doc, t
	return nil
}

// syncScores 和一台电脑对一下全库分，谁的新就用谁的。
func (a *App) syncScores(p Device, at int64) {
	mine := a.scoresAt()
	switch {
	case at > mine && !a.isLibraryAdmin():
		data, err := a.libBytes(context.Background(), p, "/peer/scores", bigReply)
		var doc scoreDoc
		if err == nil {
			err = json.Unmarshal(data, &doc)
		}
		if err == nil {
			err = a.takeScores(&doc)
		}
		if err != nil {
			a.libComplain(p, err)
		}
	case at < mine && a.libMustPush(p.ID): // 他连不过来，送过去
		doc, _ := a.scoreDoc()
		if data, err := json.Marshal(doc); err == nil {
			a.libPost(context.Background(), p, "/peer/scores", bytes.NewReader(data))
		}
	}
}

// publishScores 在管理员的电脑上，分数变了就签一份新的给大家。
func (a *App) publishScores(now time.Time) {
	r := a.rater
	r.scoreMu.Lock()
	soon := now.Sub(r.made) < scoreEvery
	r.scoreMu.Unlock()
	if !a.isLibraryAdmin() || soon {
		return
	}
	e, _, err := a.rateEngine()
	if err != nil {
		if !errors.Is(err, errNoLibrary) {
			log.Printf("评分用不了：%v", err)
		}
		return
	}
	t := e.Table()
	data, err := json.Marshal(t)
	if err != nil {
		return
	}
	_, files := a.lib.now()
	r.scoreMu.Lock()
	defer r.scoreMu.Unlock()
	r.made = now
	if r.doc != nil && bytes.Equal(r.doc.Data, data) || r.doc == nil && len(t.Pics) == 0 || files == nil {
		return
	}
	doc := &scoreDoc{At: now.UnixMilli(), Data: data}
	if r.doc != nil {
		doc.At = max(doc.At, r.doc.At+1)
	}
	doc.Sig = a.me().SignBytes(scoreDomain, doc.payload())
	if err := saveScores(files, doc); err != nil {
		log.Printf("全库分没有存好：%v", err)
		return
	}
	r.doc, r.table = doc, t
}

// scores 是现在的全库分。管理员自己看的是当场算的，别人看收到的。
func (a *App) scores() *rating.Table {
	if a.isLibraryAdmin() {
		if e, _, err := a.rateEngine(); err == nil {
			return e.Table()
		}
	}
	_, t := a.scoreDoc()
	return t
}

// picScore 是一张图的分数，悬停时显示。
type picScore struct {
	Score  float64       `json:"score"`
	Status rating.Status `json:"status"`
}

// fillScores 给一套造型填上人像分、氛围分和每张图的分数。
func (v *lookView) fillScores(t *rating.Table, x *library.Asset, k *library.Look) {
	v.Rated = canRate(x) && k.Cleaned == nil
	v.Scores = map[string]picScore{}
	if t == nil || !v.Rated {
		return
	}
	for slot, kind := range map[string]string{"headFront": rating.Head, "mood": rating.Mood} {
		for _, f := range k.Files[slot] {
			if s, ok := t.Pics[rating.PicID(rating.PoolOf(kind, x.Style, x.Gender), f.Hash)]; ok {
				v.Scores[slot+"/"+f.Hash] = picScore{s.Score, s.Status}
				if c := t.Looks[k.ID]; kind == rating.Head { // 刚换过图、分数还没更新时，不能写着旧图的分
					v.Head = c.Head
				} else {
					v.Mood = c.Mood
				}
			}
		}
	}
}
