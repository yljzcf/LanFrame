package rating

import (
	"cmp"
	"math"
	"slices"
)

// Update 是一票之后两张图的新内部分。na、nb 是这个人以前评过几次，choice：0 都不喜欢，1 选 a，2 选 b。
func Update(p Params, a, b float64, na, nb, choice int) (float64, float64) {
	ea, eb := math.Exp(a), math.Exp(b)
	d := 1 + ea + eb
	w := func(n int) float64 { return max(p.Floor/100, p.Decay/(p.Decay+float64(n))) }
	y := func(c int) float64 {
		if choice == c {
			return 1
		}
		return 0
	}
	return a + w(na)*(y(1)-ea/d), b + w(nb)*(y(2)-eb/d)
}

// Shown 换成 10 分制，5 是本池平均。
func Shown(v float64) float64 { return 10 / (1 + math.Exp(-v)) }

// Combine 是几个人的相对分汇总：离中位数超过 clamp 的拉回来，再平均。
func Combine(r []float64, clamp float64) float64 {
	q := slices.Sorted(slices.Values(r))
	k := len(q)
	mid := q[k/2]
	if k%2 == 0 {
		mid = (q[k/2-1] + q[k/2]) / 2
	}
	sum := 0.0
	for _, v := range q {
		sum += min(mid+clamp, max(mid-clamp, v))
	}
	return sum / float64(k)
}

type Status string

const (
	Testing Status = ""   // 评测中，还不上榜
	Trial   Status = "暂定" // 分数还不够稳
	Formal  Status = "正式"
)

func (e *Engine) status(pic string) Status {
	r := e.now()
	prov, form := 0, 0
	for _, p := range e.people {
		n := p.n(pic)
		if n >= r.ProvM {
			prov++
		}
		if n >= r.FormM {
			form++
		}
	}
	switch {
	case form >= r.FormN:
		return Formal
	case prov >= r.ProvN:
		return Trial
	}
	return Testing
}

// Cell 是榜上的一格：分数、状态、名次。
type Cell struct {
	Score  float64 `json:"score"`
	Status Status  `json:"status"`
	Rank   int     `json:"rank"`
	Of     int     `json:"of"`
}

type LookCells struct {
	Head *Cell `json:"head,omitempty"`
	Mood *Cell `json:"mood,omitempty"`
	Body *Cell `json:"body,omitempty"`
}

// Table 是给所有人看的分数。只有上榜的；没有的就是评测中，或者不参加。
type Table struct {
	Pics  map[string]Cell      `json:"pics"`  // 图的编号 -> 分数，氛围图没有单张的名次
	Looks map[string]LookCells `json:"looks"` // 造型 -> 人像、氛围、全身
}

// Table 算出全库的分数。算好的留着，有新票、换了图才重算。
func (e *Engine) Table() *Table {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.scores()
}

func (e *Engine) scores() *Table {
	if e.table != nil {
		return e.table
	}
	rel := map[string][]float64{}
	for _, p := range e.people {
		for id, v := range e.relative(p) {
			rel[id] = append(rel[id], v)
		}
	}
	r := e.now()
	pics := map[string]Cell{}
	for id, list := range rel {
		if len(list) >= r.ProvN {
			pics[id] = Cell{Score: Shown(Combine(list, r.Clamp)), Status: e.status(id)}
		}
	}
	e.table = e.boards(pics)
	return e.table
}

// relative 是一个人对每张图的相对分：比他自己在本池的平均高多少。只算仍在库、他评满门槛的。
func (e *Engine) relative(p *person) map[string]float64 {
	r := e.now()
	sum, n := map[string]float64{}, map[string]float64{}
	for id, t := range p.scores {
		if x := e.pics[id]; x != nil && t.n >= r.ProvM {
			sum[x.Pool] += t.s
			n[x.Pool]++
		}
	}
	out := map[string]float64{}
	for id, t := range p.scores {
		if x := e.pics[id]; x != nil && t.n >= r.ProvM {
			out[id] = t.s - sum[x.Pool]/n[x.Pool]
		}
	}
	return out
}

// boards 从每张图的分数排出三类榜。人像榜、全身榜一张图占一个名次，几套造型用同一张也只算一个；氛围榜一套造型占一个。
func (e *Engine) boards(pics map[string]Cell) *Table {
	t := &Table{Pics: pics, Looks: map[string]LookCells{}}
	type row struct {
		id    string
		score float64
	}
	ranked := map[string][]row{}
	for id := range pics {
		if x := e.pics[id]; x != nil && x.Type != Mood {
			ranked[x.Pool] = append(ranked[x.Pool], row{id, pics[id].Score})
		}
	}
	mood := map[string]*Cell{}
	for _, l := range e.looks {
		pool, sum, n := PoolOf(Mood, l.Style, l.Gender), 0.0, 0.0
		status := Trial
		seen := map[string]bool{}
		for _, hash := range l.Moods {
			c, ok := pics[PicID(pool, hash)]
			if !ok || seen[hash] {
				continue
			}
			seen[hash] = true
			sum, n = sum+c.Score, n+1
			if c.Status == Formal {
				status = Formal
			}
		}
		if n > 0 {
			mood[l.ID] = &Cell{Score: sum / n, Status: status}
			ranked[pool] = append(ranked[pool], row{l.ID, sum / n})
		}
	}
	for _, rows := range ranked {
		slices.SortFunc(rows, func(a, b row) int { return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.id, b.id)) })
		for i, x := range rows {
			if c := mood[x.id]; c != nil {
				c.Rank, c.Of = i+1, len(rows)
			} else {
				c := pics[x.id]
				c.Rank, c.Of = i+1, len(rows)
				pics[x.id] = c
			}
		}
	}
	for _, l := range e.looks {
		cells := LookCells{Mood: mood[l.ID]}
		if c, ok := pics[PicID(PoolOf(Head, l.Style, l.Gender), l.Head)]; ok && l.Head != "" {
			cells.Head = &c
		}
		if c, ok := pics[PicID(PoolOf(Body, l.Style, l.Gender), l.Body)]; ok && l.Body != "" {
			cells.Body = &c
		}
		if cells != (LookCells{}) {
			t.Looks[l.ID] = cells
		}
	}
	return t
}

// Mine 是一个人自己的榜：他评满门槛的图，按他自己的分数排。
func (e *Engine) Mine(id string) *Table {
	e.mu.Lock()
	defer e.mu.Unlock()
	pics := map[string]Cell{}
	p := e.people[e.canon(id)]
	if p == nil {
		return e.boards(pics)
	}
	for id, v := range e.relative(p) {
		pics[id] = Cell{Score: Shown(v), Status: Formal}
	}
	return e.boards(pics)
}
