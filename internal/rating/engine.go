// Package rating 是角色评分：两张图选一张，算出每张图的分数。规则是用户的《角色吸引力评分机制｜连续评分版 V3》，
// 放进资产库时改了几处，见 MOREnMO 的 docs/评分计划.md。
//
// 只在管理员的电脑上跑。手机和电脑都到这里领题、交票，规则只有一份。
// 发题、投票、改参数都是只往后加的一行（见 journal.go），重新打开时照样重放一遍，就回到原来的样子。
package rating

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"time"
)

const (
	Head = "head" // 人像：头部正视图
	Mood = "mood" // 氛围图
	Body = "body" // 全身：全身多视图
)

// 按北京时间换日。
var beijing = time.FixedZone("CST", 8*3600)

func dayOf(ms int64) int { return int((ms + 8*3600_000) / 86400_000) }

// Pic 是一张能参加评分的图。换了类型、画风或性别就是另一张：换池要重新评，换回来接着用原来的。
type Pic struct {
	ID     string   // 见 PicID
	Hash   string   // 原文件的哈希，按它认图，改文件名不影响
	Type   string   // Head、Mood、Body
	Pool   string   // 类型/画风/性别
	Asset  string   // 角色
	Owners []string // 创建人、上传人，不评自己的
}

func PoolOf(kind, style, gender string) string { return kind + "/" + style + "/" + gender }
func PicID(pool, hash string) string           { return pool + "/" + hash }

// Look 是一套造型用到的图，算人像分、氛围分和全身分用。
type Look struct {
	ID, Asset, Style, Gender string
	Head, Body               string   // 图的哈希，没有时是空的
	Moods                    []string // 图的哈希
}

// Duel 是一对题。
type Duel struct {
	ID     string `json:"id"`
	Person string `json:"person"` // 领题的那台电脑，不换成合并以后的人，分开时才归得回去
	A      string `json:"a"`      // 上面那张
	B      string `json:"b"`
	At     int64  `json:"at"`
	Rules  int    `json:"rules"` // 发题时是第几版参数
}

const (
	pending = ""
	voted   = "vote"
	voided  = "void"
)

type duel struct {
	Duel
	state  string
	by     string // 交票的那台电脑
	choice int
	valid  bool
	reason string
	first  int64 // 首次收到的时间
	seq    int
}

type tally struct {
	s    float64
	n    int
	last int64
}

type pairKey struct{ a, b string }

func pairOf(a, b string) pairKey {
	if a > b {
		a, b = b, a
	}
	return pairKey{a, b}
}

type person struct {
	scores  map[string]*tally // 图 -> 内部分
	day     int               // 下面两样是哪一天的
	today   map[string]int    // 图 -> 今天评了几次
	count   int               // 今天的有效票
	pairs   map[string]map[string]int64
	recent  [][2]string // 最近出现过的角色，旧的在前
	pending []*duel
	votes   int
	picked  [3]int // 都不喜欢、选上、选下
	last    int64
}

func newPerson() *person {
	return &person{scores: map[string]*tally{}, today: map[string]int{}, pairs: map[string]map[string]int64{}}
}

type rules struct {
	Params
	By string
	At int64
}

type Engine struct {
	mu     sync.Mutex
	log    *journal
	rules  []rules
	alias  map[string]string // 同一个人的另一台电脑 -> 主要的那台
	joined map[string]int64  // 打开过评分页的人
	open   map[string]int64  // 开始出题的池
	people map[string]*person
	duels  map[string]*duel
	order  []*duel // 按结算的先后
	total  map[string]int
	chars  map[string]int // 类型/角色 -> 场次
	fails  map[string]int
	born   map[string]int64 // 图 -> 上架的时间
	grown  map[string]int64 // 图 -> 第一次转正式的时间
	seq    int

	ready  bool // 已经知道资产库里有哪些图
	pics   map[string]*Pic
	pools  map[string][]*Pic
	looks  []Look
	formed map[string]bool // 现在是正式的图，抽题用；有新票时作废
	table  *Table
	rand   *rand.Rand
}

func (e *Engine) reset() {
	e.people, e.total, e.chars, e.formed, e.table = map[string]*person{}, map[string]int{}, map[string]int{}, nil, nil
	e.grown = map[string]int64{}
}

// Open 读出以前的发题和投票。
func Open(path string) (*Engine, error) {
	e := &Engine{
		rules: []rules{{Params: Defaults()}}, alias: map[string]string{}, joined: map[string]int64{}, open: map[string]int64{},
		duels: map[string]*duel{}, fails: map[string]int{}, born: map[string]int64{}, pics: map[string]*Pic{}, pools: map[string][]*Pic{},
		rand: rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
	}
	e.reset()
	log, events, err := openJournal(path)
	if err != nil {
		return nil, err
	}
	e.log = log
	for _, ev := range events {
		e.apply(ev)
	}
	return e, nil
}

// record 先写进硬盘，再改内存里的。
func (e *Engine) record(events ...event) error {
	if err := e.log.write(events); err != nil {
		return fmt.Errorf("评分没有写进硬盘：%w", err)
	}
	for _, ev := range events {
		e.apply(ev)
	}
	return nil
}

func (e *Engine) canon(id string) string {
	for range 10 {
		to := e.alias[id]
		if to == "" {
			break
		}
		id = to
	}
	return id
}

func (e *Engine) person(id string) *person {
	id = e.canon(id)
	p := e.people[id]
	if p == nil {
		p = newPerson()
		e.people[id] = p
	}
	return p
}

func (e *Engine) now() rules { return e.rules[len(e.rules)-1] }
func (e *Engine) rulesAt(n int) rules {
	if n < 0 || n >= len(e.rules) {
		n = len(e.rules) - 1
	}
	return e.rules[n]
}

// apply 重放一行。写之前都核对过了，这里不再判断能不能。
func (e *Engine) apply(ev event) {
	switch ev.Kind {
	case evDuel:
		if ev.Duel == nil || e.duels[ev.Duel.ID] != nil {
			return
		}
		d := &duel{Duel: *ev.Duel}
		e.duels[d.ID] = d
		p := e.person(d.Person)
		p.pending = append(p.pending, d)
	case evVote:
		d := e.duels[ev.ID]
		if d == nil || d.state != pending {
			return
		}
		e.seq++
		d.state, d.by, d.choice, d.valid, d.reason, d.first, d.seq = voted, cmp.Or(ev.By, d.Person), ev.Choice, ev.Valid, ev.Reason, ev.At, e.seq
		e.settle(d)
	case evVoid:
		d := e.duels[ev.ID]
		if d == nil || d.state != pending {
			return
		}
		e.seq++
		d.state, d.reason, d.first, d.seq = voided, ev.Reason, ev.At, e.seq
		e.settle(d)
	case evFail:
		e.fails[ev.ID]++
	case evJoin:
		if e.joined[ev.ID] == 0 {
			e.joined[ev.ID] = ev.At
		}
	case evPics:
		for _, id := range ev.IDs {
			if e.born[id] == 0 {
				e.born[id] = ev.At
			}
		}
	case evOpen:
		e.open[ev.ID] = ev.At
	case evRules:
		if ev.Params != nil {
			old := e.now()
			e.rules = append(e.rules, rules{*ev.Params, ev.By, ev.At})
			if old.Decay != ev.Params.Decay || old.Floor != ev.Params.Floor {
				e.recount()
			}
			e.formed, e.table = nil, nil
		}
	case evMerge:
		if ev.To == "" {
			delete(e.alias, ev.ID)
		} else {
			e.alias[ev.ID] = ev.To
		}
		e.recount()
	}
}

// settle 记下一题的结果：离开未结算的，有效票更新分数。
func (e *Engine) settle(d *duel) {
	p := e.person(d.Person)
	p.pending = slices.DeleteFunc(p.pending, func(x *duel) bool { return x == d })
	e.order = append(e.order, d)
	if d.state == voted {
		e.count(e.person(d.by), d)
	}
}

// count 把一张有效票算进去。
func (e *Engine) count(p *person, d *duel) {
	e.table, e.formed = nil, nil
	p.last = max(p.last, d.first)
	if !d.valid {
		return
	}
	a, b := p.tally(d.A), p.tally(d.B)
	r := e.now()
	a.s, b.s = Update(r.Params, a.s, b.s, a.n, b.n, d.choice)
	if day := dayOf(d.first); day != p.day { // 时钟快过又调回来时，也按收到的那天算
		p.day, p.count, p.today = day, 0, map[string]int{}
	}
	for _, x := range []struct {
		id string
		t  *tally
	}{{d.A, a}, {d.B, b}} {
		x.t.n++
		x.t.last = d.first
		e.total[x.id]++
		if dayOf(d.first) == p.day {
			p.today[x.id]++
		}
	}
	if dayOf(d.first) == p.day {
		p.count++
	}
	for _, id := range []string{d.A, d.B} {
		if e.grown[id] == 0 && e.status(id) == Formal {
			e.grown[id] = d.first
		}
	}
	p.pair(d.A, d.B, d.first)
	p.votes++
	p.picked[d.choice]++
}

func (p *person) tally(id string) *tally {
	t := p.scores[id]
	if t == nil {
		t = &tally{}
		p.scores[id] = t
	}
	return t
}

func (p *person) n(id string) int {
	if t := p.scores[id]; t != nil {
		return t.n
	}
	return 0
}

func (p *person) pair(a, b string, at int64) {
	for _, k := range [][2]string{{a, b}, {b, a}} {
		if p.pairs[k[0]] == nil {
			p.pairs[k[0]] = map[string]int64{}
		}
		p.pairs[k[0]][k[1]] = max(p.pairs[k[0]][k[1]], at)
	}
}

// recount 换了计分参数、把两台电脑算成一个人以后，按处理的先后重算全部有效票。原来有没有效不变。
func (e *Engine) recount() {
	e.reset()
	for _, d := range e.order {
		if d.state == voted {
			e.count(e.person(d.by), d)
		}
	}
	for _, d := range slices.SortedFunc(maps.Values(e.duels), func(x, y *duel) int { return cmp.Or(cmp.Compare(x.At, y.At), cmp.Compare(x.ID, y.ID)) }) {
		if d.state == pending {
			p := e.person(d.Person)
			p.pending = append(p.pending, d)
		}
	}
	e.remember()
}

// remember 重新数出每人最近出现过的角色、每个角色的场次：换了图、改了归属以后，角色对应的图会变。
func (e *Engine) remember() {
	e.chars = map[string]int{}
	for _, p := range e.people {
		p.recent = nil
	}
	for _, d := range e.order {
		if d.state == voted && d.valid {
			e.appeared(e.person(d.by), d)
		}
	}
}

func (e *Engine) appeared(p *person, d *duel) {
	var at [2]string
	for i, id := range []string{d.A, d.B} {
		if x := e.pics[id]; x != nil {
			at[i] = x.Asset
			e.chars[x.Type+"/"+x.Asset]++
		}
	}
	p.recent = append(p.recent, at)
	if len(p.recent) > 50 {
		p.recent = p.recent[1:]
	}
}

// SetPics 换上资产库现在的图。涉及的图换了、删了，未结算的题作废。
func (e *Engine) SetPics(pics []Pic, looks []Look, now time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ready = true
	e.pics, e.pools, e.looks, e.table, e.formed = map[string]*Pic{}, map[string][]*Pic{}, slices.Clone(looks), nil, nil
	for _, x := range pics {
		if old := e.pics[x.ID]; old != nil { // 断网时两个人传了同一张图，算先来的那项，两边的人都不评
			old.Owners = append(old.Owners, x.Owners...)
			continue
		}
		x.Owners = slices.Clone(x.Owners)
		e.pics[x.ID] = &x
		e.pools[x.Pool] = append(e.pools[x.Pool], &x)
	}
	e.remember()
	var out []event
	var fresh []string
	for id := range e.pics {
		if e.born[id] == 0 {
			fresh = append(fresh, id)
		}
	}
	slices.Sort(fresh)
	for part := range slices.Chunk(fresh, 200) {
		out = append(out, event{Kind: evPics, IDs: part, At: now.UnixMilli()})
	}
	for _, p := range e.people {
		for _, d := range p.pending {
			if why := e.broken(d); why != "" {
				out = append(out, event{Kind: evVoid, ID: d.ID, Reason: why, At: now.UnixMilli()})
			}
		}
	}
	out = append(out, e.toOpen(now)...)
	if len(out) == 0 {
		return nil
	}
	return e.record(out...)
}

const (
	whyChanged = "图片已经换掉或清理了"
	whyOwn     = "这是你自己的资产"
	whyDaily   = "这张图今天已经评过了"
	whyAgain   = "这两张图最近比过了"
)

// broken 说明一道未结算的题为什么不能用了，能用时是空的。
func (e *Engine) broken(d *duel) string {
	a, b := e.pics[d.A], e.pics[d.B]
	switch {
	case a == nil || b == nil || a.Asset == b.Asset:
		return whyChanged
	case e.owns(d.Person, a) || e.owns(d.Person, b):
		return whyOwn
	}
	return ""
}

func (e *Engine) owns(id string, x *Pic) bool {
	id = e.canon(id)
	return slices.ContainsFunc(x.Owners, func(o string) bool { return e.canon(o) == id })
}

// toOpen 是刚达到条件、可以开始出题的池。开了就不再关。
func (e *Engine) toOpen(now time.Time) (out []event) {
	voters := map[string]bool{}
	for id := range e.joined {
		voters[e.canon(id)] = true
	}
	for pool, pics := range e.pools {
		if e.open[pool] != 0 {
			continue
		}
		ready := 0
		for id := range voters {
			if e.canRate(id, pics) >= openChars {
				ready++
			}
		}
		if ready >= openVoters {
			out = append(out, event{Kind: evOpen, ID: pool, At: now.UnixMilli()})
		}
	}
	slices.SortFunc(out, func(a, b event) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// canRate 是一个人在这些图里能评几个角色。
func (e *Engine) canRate(id string, pics []*Pic) int {
	chars := map[string]bool{}
	for _, x := range pics {
		if !e.owns(id, x) {
			chars[x.Asset] = true
		}
	}
	return len(chars)
}

// Join 记下有人打开了评分页。
func (e *Engine) Join(id string, now time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.joined[id] != 0 {
		return nil
	}
	if err := e.record(event{Kind: evJoin, ID: id, At: now.UnixMilli()}); err != nil {
		return err
	}
	if out := e.toOpen(now); len(out) > 0 {
		return e.record(out...)
	}
	return nil
}

// ---- 发题 ----

// Board 是评分页要显示的：未结算的题（最多两对，不够就补）、今天评了几对、还有几张新图。
type Board struct {
	Duels []Duel `json:"duels"`
	Today int    `json:"today"`
	Fresh int    `json:"fresh"`
	View  int    `json:"minView"`
	Fails int    `json:"failSkip"`
}

const ahead = 2 // 一次最多领几对：当前的和预载的

// Next 领题。skip 是这次使用中加载不出来的图。
func (e *Engine) Next(id string, skip []string, now time.Time) (Board, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.ready {
		return Board{}, errStarting
	}
	device := id
	id = e.canon(id)
	p := e.person(id)
	for len(p.pending) < ahead {
		d := e.draw(id, p, skip, now)
		if d == nil {
			break
		}
		d.Person = device
		if err := e.record(event{Kind: evDuel, Duel: d}); err != nil {
			return Board{}, err
		}
	}
	return e.board(id, p, skip, now), nil
}

func (e *Engine) board(id string, p *person, skip []string, now time.Time) Board {
	b := Board{Duels: []Duel{}, View: e.now().MinView, Fails: e.now().FailSkip}
	if p.day == dayOf(now.UnixMilli()) {
		b.Today = p.count
	}
	for _, d := range p.pending {
		b.Duels = append(b.Duels, d.Duel)
	}
	// 数新图时连正在看的两对也算，投完才少
	c := e.choices(id, p, skip, nil, now)
	for _, x := range c.pics {
		if e.level(p, x) < 3 && c.rivals(x) > 0 {
			b.Fresh++
		}
	}
	for _, d := range p.pending {
		for _, pic := range []string{d.A, d.B} {
			if x := e.pics[pic]; x != nil && e.level(p, x) < 3 && !c.has(pic) {
				b.Fresh++
			}
		}
	}
	return b
}

// level 是一张图对这个人的优先级：1 还没正式、他没评满；2 已经正式、他还没到计入的场数；3 其他。
func (e *Engine) level(p *person, x *Pic) int {
	if e.formed == nil {
		e.formed = map[string]bool{}
		for id := range e.pics {
			if e.status(id) == Formal {
				e.formed[id] = true
			}
		}
	}
	r, n := e.now(), p.n(x.ID)
	switch {
	case !e.formed[x.ID] && n < r.FormM:
		return 1
	case e.formed[x.ID] && n < r.ProvM:
		return 2
	}
	return 3
}

// choices 是一个人现在能评的图。
type choices struct {
	pics   []*Pic
	inPool map[string]int
	inChar map[pairKey]int // 池、角色 -> 几张
	ids    map[string]*Pic
	pairs  map[string]map[string]int64
	since  int // 这一天之后比过的不能再比
}

func (c *choices) has(id string) bool { return c.ids[id] != nil }

// blocked：这一对隔得还不够久。
func (c *choices) blocked(a, b string) bool {
	at, ok := c.pairs[a][b]
	return ok && dayOf(at) > c.since
}

// rivals 是一张图现在有几个能用的对手。
func (c *choices) rivals(x *Pic) int {
	n := c.inPool[x.Pool] - c.inChar[pairKey{x.Pool, x.Asset}]
	for id := range c.pairs[x.ID] {
		if y := c.ids[id]; y != nil && y.Pool == x.Pool && y.Asset != x.Asset && c.blocked(x.ID, id) {
			n--
		}
	}
	return n
}

func (e *Engine) choices(id string, p *person, skip []string, avoid map[string]bool, now time.Time) *choices {
	r, today := e.now(), dayOf(now.UnixMilli())
	c := &choices{inPool: map[string]int{}, inChar: map[pairKey]int{}, ids: map[string]*Pic{}, pairs: p.pairs, since: today - r.PairGap}
	busy := map[string]bool{}
	for _, d := range p.pending {
		busy[d.A], busy[d.B] = true, true
	}
	for _, x := range skip {
		busy[x] = true
	}
	for pool, pics := range e.pools {
		if e.open[pool] == 0 {
			continue
		}
		for _, x := range pics {
			if busy[x.ID] || avoid[x.Asset] || p.day == today && p.today[x.ID] >= r.PerDay || e.owns(id, x) {
				continue
			}
			c.pics = append(c.pics, x)
			c.ids[x.ID] = x
			c.inPool[pool]++
			c.inChar[pairKey{pool, x.Asset}]++
		}
	}
	slices.SortFunc(c.pics, func(a, b *Pic) int { return cmp.Compare(a.ID, b.ID) }) // map 的顺序不固定，排好再打乱才公平
	return c
}

// draw 抽一对。没有题时返回空。
func (e *Engine) draw(id string, p *person, skip []string, now time.Time) *Duel {
	r := e.now()
	seen := slices.Clone(p.recent)
	for _, d := range p.pending {
		var at [2]string
		for i, x := range []string{d.A, d.B} {
			if pic := e.pics[x]; pic != nil {
				at[i] = pic.Asset
			}
		}
		seen = append(seen, at)
	}
	// 避开最近几对出现过的角色。没有别的题时一对一对地放宽，不一下子全放开，免得同一个角色接连出现
	for keep := min(r.Recent, len(seen)); keep >= 0; keep-- {
		avoid := map[string]bool{}
		for _, x := range seen[len(seen)-keep:] {
			avoid[x[0]], avoid[x[1]] = true, true
		}
		c := e.choices(id, p, skip, avoid, now)
		for _, kind := range e.kinds(r.Params) {
			if a, b := e.match(p, c, kind); a != nil {
				if e.rand.IntN(2) == 0 { // 上下位置随机
					a, b = b, a
				}
				return &Duel{ID: newID(), Person: id, A: a.ID, B: b.ID, At: now.UnixMilli(), Rules: len(e.rules) - 1}
			}
		}
	}
	return nil
}

// kinds 按占比随机定下先试哪一类，没有题时再试哪一类。后面两类之间也按占比，这样全身图还没开始时，人像和氛围不会偏。
func (e *Engine) kinds(p Params) []string {
	left := []string{Head, Body, Mood}
	share := map[string]int{Head: p.HeadShare, Body: p.BodyShare, Mood: 100 - p.HeadShare - p.BodyShare}
	var out []string
	for len(left) > 1 {
		total := 0
		for _, k := range left {
			total += share[k]
		}
		i := 0
		if total > 0 {
			for x := e.rand.IntN(total); x >= share[left[i]]; i++ {
				x -= share[left[i]]
			}
		}
		out = append(out, left[i])
		left = slices.Delete(left, i, i+1)
	}
	return append(out, left...)
}

// match 先选首图，再在同池的其他角色里选对手。
func (e *Engine) match(p *person, c *choices, kind string) (first, other *Pic) {
	e.rand.Shuffle(len(c.pics), func(i, j int) { c.pics[i], c.pics[j] = c.pics[j], c.pics[i] }) // 都一样时随机
	var best [5]int
	for _, x := range c.pics {
		if x.Type != kind {
			continue
		}
		n := c.rivals(x)
		if n == 0 {
			continue
		}
		// 优先级、能用的对手数、本人的场次、这个角色在这一类的场次、这张图的场次，少的在前
		k := [5]int{e.level(p, x), n, p.n(x.ID), e.chars[x.Type+"/"+x.Asset], e.total[x.ID]}
		if first == nil || slices.Compare(k[:], best[:]) < 0 {
			first, best = x, k
		}
	}
	if first == nil {
		return nil, nil
	}
	// 其他角色各出一张场次最少的，再随机选一张
	each := map[string]*Pic{}
	var order []string
	for _, x := range c.pics {
		if x.Pool != first.Pool || x.Asset == first.Asset || c.blocked(first.ID, x.ID) {
			continue
		}
		if old := each[x.Asset]; old == nil {
			order = append(order, x.Asset)
			each[x.Asset] = x
		} else if e.total[x.ID] < e.total[old.ID] {
			each[x.Asset] = x
		}
	}
	return first, each[order[e.rand.IntN(len(order))]]
}

// ---- 收票 ----

// Result 是一票的结果。Valid 是计了分；没计分时 Reason 说明原因。
type Result struct {
	Valid  bool   `json:"valid"`
	Choice int    `json:"choice"` // 实际按哪个算的，和交来的不同说明另一台设备先交了
	Reason string `json:"reason"`
}

var (
	ErrVote     = errors.New("这道题不对，请刷新页面")
	errStarting = errors.New("评分还没准备好，请稍后再试")
)

// Vote 收一张票。choice：0 都不喜欢，1 上面那张，2 下面那张。同一题只认第一次。
func (e *Engine) Vote(id, duelID string, choice int, now time.Time) (Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.ready {
		return Result{}, errStarting
	}
	d := e.duels[duelID]
	if d == nil || e.canon(d.Person) != e.canon(id) || choice < 0 || choice > 2 {
		return Result{}, ErrVote
	}
	if d.state == pending {
		why := e.refuse(d, now)
		if err := e.record(event{Kind: evVote, ID: d.ID, By: id, Choice: choice, Valid: why == "", Reason: why, At: now.UnixMilli()}); err != nil {
			return Result{}, err
		}
		if d.valid {
			e.appeared(e.person(d.by), d)
		}
	}
	if d.state == voided {
		return Result{Choice: choice, Reason: d.reason}, nil
	}
	return Result{Valid: d.valid, Choice: d.choice, Reason: d.reason}, nil
}

// refuse 按发题时的规则复核，返回不能计分的原因。
func (e *Engine) refuse(d *duel, now time.Time) string {
	if why := e.broken(d); why != "" {
		return why
	}
	p, r, today := e.person(d.Person), e.rulesAt(d.Rules), dayOf(now.UnixMilli())
	if p.day == today && (p.today[d.A] >= r.PerDay || p.today[d.B] >= r.PerDay) {
		return whyDaily
	}
	if at, ok := p.pairs[d.A][d.B]; ok && today-dayOf(at) < r.PairGap {
		return whyAgain
	}
	return ""
}

// Fail：图片一直加载不出来，作废这道题，记下是哪张。
func (e *Engine) Fail(id, duelID, pic string, now time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := e.duels[duelID]
	if d == nil || e.canon(d.Person) != e.canon(id) || pic != d.A && pic != d.B {
		return ErrVote
	}
	if d.state != pending {
		return nil
	}
	at := now.UnixMilli()
	return e.record(event{Kind: evFail, ID: pic, At: at}, event{Kind: evVoid, ID: d.ID, Reason: "图片加载不出来", At: at})
}

// SetParams 换一套参数。
func (e *Engine) SetParams(p Params, by string, now time.Time) error {
	if err := p.Check(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.now().Params == p {
		return nil
	}
	return e.record(event{Kind: evRules, Params: &p, By: by, At: now.UnixMilli()})
}

// Merge 把 id 这台电脑算到 to 这个人名下，to 是空的时分开。
func (e *Engine) Merge(id, to string, now time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if to != "" {
		to = e.canon(to)
		if e.canon(id) == to {
			return errors.New("已经是同一个人了")
		}
		for x := range e.alias {
			if e.canon(x) == id {
				return errors.New("已经有别的电脑算在这台名下，先把它分开")
			}
		}
	} else if e.alias[id] == "" {
		return nil
	}
	if err := e.record(event{Kind: evMerge, ID: id, To: to, At: now.UnixMilli()}); err != nil {
		return err
	}
	var out []event // 合成一个人以后，未结算的题可能变成自己的资产，也可能多于两对
	p := e.person(id)
	for i, d := range p.pending {
		if why := e.broken(d); why != "" || i >= ahead {
			out = append(out, event{Kind: evVoid, ID: d.ID, Reason: cmp.Or(why, "两台电脑合成了一个人"), At: now.UnixMilli()})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return e.record(out...)
}

// Canon 是一台电脑算在谁名下。
func (e *Engine) Canon(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.canon(id)
}

func newID() string {
	return strconv.FormatUint(rand.Uint64(), 36) + strconv.FormatUint(rand.Uint64(), 36)
}
