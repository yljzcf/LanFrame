package rating

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// 给管理员看的统计。

type DayStat struct {
	Day     string `json:"day"`
	People  int    `json:"people"`
	Valid   int    `json:"valid"`
	Invalid int    `json:"invalid"`
}

type PoolStat struct {
	Pool    string  `json:"pool"`
	Open    bool    `json:"open"`
	Chars   int     `json:"chars"`
	Pics    int     `json:"pics"`
	Testing int     `json:"testing"`
	Trial   int     `json:"trial"`
	Formal  int     `json:"formal"`
	Mean    float64 `json:"mean"` // 平均每张评了几场
	None    float64 `json:"none"` // “都不喜欢”占比
}

type ByPerson struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
	N     int     `json:"n"`
}

type PicStat struct {
	ID     string     `json:"id"`
	Hash   string     `json:"hash"`
	Pool   string     `json:"pool"`
	Asset  string     `json:"asset"`
	Status Status     `json:"status"`
	Score  float64    `json:"score"` // 没上榜是 0
	Total  int        `json:"total"`
	Ready  int        `json:"ready"` // 几个人评满了正式要的场数
	Need   int        `json:"need"`  // 离正式还差几场，按评得最多的几个人算
	Rivals int        `json:"rivals"`
	Born   int64      `json:"born"`
	People []ByPerson `json:"people"`
	Quiet  bool       `json:"quiet"` // 最近 7 天没人评，还没正式
}

type PersonStat struct {
	ID       string            `json:"id"`
	Same     []string          `json:"same"` // 算在他名下的别的电脑
	Today    int               `json:"today"`
	Total    int               `json:"total"`
	Picked   map[string][3]int `json:"picked"` // 画风/性别 -> 都不喜欢、选上、选下
	Last     int64             `json:"last"`
	Coverage float64           `json:"coverage"` // 能评的图里评过的占比
	Left     map[string]int    `json:"left"`     // 池 -> 今天还能出几对
}

type VoteRow struct {
	Seq    int    `json:"seq"`
	ID     string `json:"id"`
	At     int64  `json:"at"`
	Issued int64  `json:"issued"`
	Rules  int    `json:"rules"`
	Person string `json:"person"`
	Device string `json:"device"` // 实际是哪台电脑交的，合并过的和 Person 不同
	A      string `json:"a"`
	B      string `json:"b"`
	Choice int    `json:"choice"`
	Valid  bool   `json:"valid"`
	Reason string `json:"reason"`
	Void   bool   `json:"void"` // 没投，题就作废了
}

type RulesRow struct {
	Params
	By string `json:"by"`
	At int64  `json:"at"`
}

type Stats struct {
	Params  Params         `json:"params"`
	History []RulesRow     `json:"history"` // 从旧到新，第一条是初始值
	Valid   int            `json:"valid"`
	Invalid int            `json:"invalid"`
	Days    []DayStat      `json:"days"` // 最近 30 天有人评的日子，从新到旧
	Pools   []PoolStat     `json:"pools"`
	Pics    []PicStat      `json:"pics"`
	People  []PersonStat   `json:"people"`
	Reasons map[string]int `json:"reasons"` // 没计分的原因
	Fails   map[string]int `json:"fails"`   // 加载失败的图
	Grow    float64        `json:"grow"`    // 上架到第一次转正式平均几天，还没有时是 0
}

func (e *Engine) Stats(now time.Time) *Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	today, r := dayOf(now.UnixMilli()), e.now()
	s := &Stats{Params: r.Params, Reasons: map[string]int{}, Fails: maps.Clone(e.fails), Days: []DayStat{}, Pools: []PoolStat{}, Pics: []PicStat{}, People: []PersonStat{}}
	for _, x := range e.rules {
		s.History = append(s.History, RulesRow{x.Params, x.By, x.At})
	}
	days, voters := map[int]*DayStat{}, map[int]map[string]bool{}
	none, votes := map[string]int{}, map[string]int{}
	picked := map[string]map[string][3]int{}
	last := map[string]int64{}
	for _, d := range e.order {
		if d.state != voted || !d.valid {
			s.Reasons[d.reason]++
		}
		if d.state != voted {
			continue
		}
		day, who := dayOf(d.first), e.canon(d.by)
		if days[day] == nil {
			days[day], voters[day] = &DayStat{Day: time.UnixMilli(d.first).In(beijing).Format("2006-01-02")}, map[string]bool{}
		}
		voters[day][who] = true
		if !d.valid {
			s.Invalid++
			days[day].Invalid++
			continue
		}
		s.Valid++
		days[day].Valid++
		last[d.A], last[d.B] = d.first, d.first
		pool := d.A[:strings.LastIndex(d.A, "/")]
		votes[pool]++
		if d.choice == 0 {
			none[pool]++
		}
		if picked[who] == nil {
			picked[who] = map[string][3]int{}
		}
		_, kind, _ := strings.Cut(pool, "/") // 画风/性别
		n := picked[who][kind]
		n[d.choice]++
		picked[who][kind] = n
	}
	for _, day := range slices.Backward(slices.Sorted(maps.Keys(days))) {
		if days[day].People = len(voters[day]); day > today-30 {
			s.Days = append(s.Days, *days[day])
		}
	}

	t := e.scores()
	rel := map[string]map[string]float64{}
	for id, p := range e.people {
		rel[id] = e.relative(p)
	}
	grow, grown := 0.0, 0.0
	for _, pool := range slices.Sorted(maps.Keys(e.pools)) {
		ps := PoolStat{Pool: pool, Open: e.open[pool] != 0, Pics: len(e.pools[pool])}
		chars := map[string]bool{}
		for _, x := range e.pools[pool] {
			chars[x.Asset] = true
		}
		ps.Chars = len(chars)
		for _, x := range e.pools[pool] {
			c := t.Pics[x.ID]
			row := PicStat{ID: x.ID, Hash: x.Hash, Pool: pool, Asset: x.Asset, Status: e.status(x.ID), Score: c.Score, Total: e.total[x.ID], Rivals: ps.Chars - 1, Born: e.born[x.ID], People: []ByPerson{}}
			for id, p := range e.people {
				if n := p.n(x.ID); n > 0 {
					b := ByPerson{ID: id, N: n}
					if v, ok := rel[id][x.ID]; ok {
						b.Score = Shown(v)
					}
					if n >= r.FormM {
						row.Ready++
					}
					row.People = append(row.People, b)
				}
			}
			slices.SortFunc(row.People, func(a, b ByPerson) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.ID, b.ID)) })
			for i := range r.FormN {
				n := 0
				if i < len(row.People) {
					n = row.People[i].N
				}
				row.Need += max(0, r.FormM-n)
			}
			row.Quiet = row.Status != Formal && ps.Open && today-dayOf(max(last[x.ID], e.born[x.ID])) >= 7
			switch row.Status {
			case Formal:
				ps.Formal++
			case Trial:
				ps.Trial++
			default:
				ps.Testing++
			}
			ps.Mean += float64(row.Total) / float64(ps.Pics)
			if at := e.grown[x.ID]; at > 0 && e.born[x.ID] > 0 {
				grow, grown = grow+float64(at-e.born[x.ID])/86400_000, grown+1
			}
			s.Pics = append(s.Pics, row)
		}
		if votes[pool] > 0 {
			ps.None = float64(none[pool]) / float64(votes[pool])
		}
		s.Pools = append(s.Pools, ps)
	}
	if grown > 0 {
		s.Grow = grow / grown
	}

	who := map[string]bool{}
	for id := range e.joined {
		who[e.canon(id)] = true
	}
	for id, p := range e.people {
		who[id] = who[id] || p.votes > 0
	}
	for id := range who {
		if !who[id] {
			continue
		}
		p := e.person(id)
		row := PersonStat{ID: id, Same: []string{}, Total: p.votes, Last: p.last, Picked: picked[id], Left: map[string]int{}}
		for x := range e.alias {
			if e.canon(x) == id {
				row.Same = append(row.Same, x)
			}
		}
		slices.Sort(row.Same)
		if row.Picked == nil {
			row.Picked = map[string][3]int{}
		}
		if p.day == today {
			row.Today = p.count
		}
		can, did := 0, 0
		for _, x := range e.pics {
			if !e.owns(id, x) {
				can++
				if p.n(x.ID) > 0 {
					did++
				}
			}
		}
		if can > 0 {
			row.Coverage = float64(did) / float64(can)
		}
		c := e.choices(id, p, nil, nil, now)
		for _, x := range c.pics {
			row.Left[x.Pool] += c.rivals(x)
		}
		for pool := range row.Left {
			row.Left[pool] /= 2 // 每一对从两边各数了一次
		}
		s.People = append(s.People, row)
	}
	slices.SortFunc(s.People, func(a, b PersonStat) int { return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.ID, b.ID)) })
	return s
}

// Votes 是全部结算了的题，从新到旧，最多 limit 条，0 是全部。
func (e *Engine) Votes(limit int) []VoteRow {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []VoteRow{}
	for _, d := range slices.Backward(e.order) {
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, VoteRow{Seq: d.seq, ID: d.ID, At: d.first, Issued: d.At, Rules: d.Rules, Person: e.canon(cmp.Or(d.by, d.Person)), Device: cmp.Or(d.by, d.Person), A: d.A, B: d.B, Choice: d.choice, Valid: d.valid, Reason: d.reason, Void: d.state == voided})
	}
	return out
}
