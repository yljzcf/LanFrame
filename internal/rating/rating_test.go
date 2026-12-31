package rating

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s：算出 %.4f，稿子写的是 %.4f", what, got, want)
	}
}

// 稿子里的例 1 到例 5。
func TestExamples(t *testing.T) {
	p := Defaults()
	for _, x := range []struct {
		a, b   float64
		na     int
		choice int
		wa, wb float64
	}{
		{0, 0, 0, 1, .67, -.33}, {0, 0, 0, 2, -.33, .67}, {0, 0, 0, 0, -.33, -.33},
		{1, 0, 5, 1, 1.21, -.21}, {1, 0, 5, 2, .71, .79}, {1, 0, 5, 0, .71, -.21},
	} {
		a, b := Update(p, x.a, x.b, x.na, 0, x.choice)
		near(t, fmt.Sprintf("例 1、2 选 %d", x.choice), a, x.wa, .005)
		near(t, fmt.Sprintf("例 1、2 选 %d", x.choice), b, x.wb, .005)
	}
	if a, _ := Update(p, 0, 0, 1000, 0, 1); math.Abs(a-.05*2/3) > 1e-9 {
		t.Error("更新系数不低于 5%：", a)
	}
	for r, want := range map[float64]float64{.5: 6.22, 0: 5, -.5: 3.78} {
		near(t, "例 3", Shown(r), want, .005)
	}
	near(t, "例 4", Shown(Combine([]float64{-.5, .2, .6, 3}, 1)), 6.05, .005)
	near(t, "例 4 不限幅", Shown(Combine([]float64{-.5, .2, .6, 3}, 100)), 6.95, .005)

	e := engine(t)
	pics := map[string]Cell{}
	look := Look{ID: "l", Style: "写实", Gender: "女"}
	for i, s := range []float64{6, 5.2, 4.4, 4.8} {
		h := fmt.Sprint(i)
		look.Moods = append(look.Moods, h)
		pics[PicID("mood/写实/女", h)] = Cell{Score: s, Status: Trial}
	}
	e.looks = []Look{look}
	near(t, "例 5", e.boards(pics).Looks["l"].Mood.Score, 5.1, 1e-9)
	delete(pics, "mood/写实/女/2")
	near(t, "例 5 删一张", e.boards(pics).Looks["l"].Mood.Score, 5.33, .005)
}

func engine(t *testing.T) *Engine {
	t.Helper()
	e, err := Open(filepath.Join(t.TempDir(), "评分", "votes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// cast 造 n 个女性写实角色，每个一张人像、moods 张氛围图，创建人轮流是 owners。
func cast(n, moods int, owners ...string) (pics []Pic, looks []Look) {
	for i := range n {
		o := "没人"
		if len(owners) > 0 {
			o = owners[i%len(owners)]
		}
		id := fmt.Sprintf("角色%02d", i)
		l := Look{ID: "造型" + id, Asset: id, Style: "写实", Gender: "女", Head: "头" + id}
		add := func(kind, hash string) {
			pool := PoolOf(kind, "写实", "女")
			pics = append(pics, Pic{ID: PicID(pool, hash), Hash: hash, Type: kind, Pool: pool, Asset: id, Owners: []string{o}})
		}
		add(Head, l.Head)
		for k := range moods {
			h := fmt.Sprintf("氛围%s-%d", id, k)
			l.Moods = append(l.Moods, h)
			add(Mood, h)
		}
		looks = append(looks, l)
	}
	return
}

var (
	people = []string{"甲", "乙", "丙", "丁", "戊"}
	noon   = time.Date(2027, 1, 1, 12, 0, 0, 0, beijing)
	headIn = PoolOf(Head, "写实", "女")
	moodIn = PoolOf(Mood, "写实", "女")
)

func started(t *testing.T, n, moods int, owners ...string) *Engine {
	t.Helper()
	e := engine(t)
	pics, looks := cast(n, moods, owners...)
	for _, p := range people {
		must(t, e.Join(p, noon))
	}
	must(t, e.SetPics(pics, looks, noon))
	return e
}

// 开放条件：至少 2 个人各有 3 个能评的角色；开了就不关。
func TestOpening(t *testing.T) {
	e := engine(t)
	pics, looks := cast(6, 1)
	must(t, e.SetPics(pics, looks, noon))
	board := func(id string) Board {
		t.Helper()
		b, err := e.Next(id, nil, noon)
		must(t, err)
		return b
	}
	for i, p := range people[:openVoters] {
		if b := board("甲"); len(b.Duels) != 0 {
			t.Fatalf("才 %d 个人来过，不该出题", i)
		}
		must(t, e.Join(p, noon))
	}
	if b := board("甲"); len(b.Duels) != 2 || b.Fresh != 12 || b.View != 1000 {
		t.Fatalf("%+v", b)
	}
	// 5 个角色由两个人平均创建：有一个人能评的不够 3 个
	e = engine(t)
	pics, looks = cast(5, 0, people[:2]...)
	for _, p := range people[:2] {
		must(t, e.Join(p, noon))
	}
	must(t, e.SetPics(pics, looks, noon))
	if len(e.open) != 0 {
		t.Error("每人能评的不够")
	}
	pics, looks = cast(6, 0, people[:2]...)
	must(t, e.SetPics(pics, looks, noon))
	if e.open[headIn] == 0 || e.open[moodIn] != 0 {
		t.Error("每人能评 3 个就开放，各池各算：", e.open)
	}
	pics, looks = cast(2, 0)
	must(t, e.SetPics(pics, looks, noon))
	if b := board("戊"); len(b.Duels) == 0 {
		t.Error("开了就不再关")
	}
}

// 每一对都合规矩：同池、不同角色、不是自己的、当天不重复、30 天内不重复、两对没有相同的图。
func TestDraws(t *testing.T) {
	e := started(t, 12, 2, people...)
	type seen struct{ day int }
	pairs, daily := map[string]map[pairKey]int{}, map[string]int{}
	kinds := map[string]int{}
	repeats, total := 0, 0
	for day := range 45 {
		now := noon.AddDate(0, 0, day)
		for _, who := range people {
			var last [2]string
			for {
				b, err := e.Next(who, nil, now)
				must(t, err)
				if len(b.Duels) == 0 {
					break
				}
				if len(b.Duels) == 2 {
					all := map[string]bool{}
					for _, d := range b.Duels {
						all[d.A], all[d.B] = true, true
					}
					if len(all) != 4 {
						t.Fatal("两对里有相同的图")
					}
				}
				d := b.Duels[0]
				x, y := e.pics[d.A], e.pics[d.B]
				if x.Pool != y.Pool || x.Asset == y.Asset || slices.Contains(x.Owners, who) || slices.Contains(y.Owners, who) {
					t.Fatalf("%+v %+v", x, y)
				}
				if total++; x.Asset == last[0] || x.Asset == last[1] || y.Asset == last[0] || y.Asset == last[1] {
					repeats++
				}
				last = [2]string{x.Asset, y.Asset}
				for _, id := range []string{d.A, d.B} {
					k := fmt.Sprint(who, day, id)
					if daily[k]++; daily[k] > 1 {
						t.Fatal("同一天评了两次", k)
					}
				}
				if pairs[who] == nil {
					pairs[who] = map[pairKey]int{}
				}
				if was, ok := pairs[who][pairOf(d.A, d.B)]; ok && day-was < 30 {
					t.Fatalf("才隔 %d 天", day-was)
				}
				pairs[who][pairOf(d.A, d.B)] = day
				kinds[x.Type]++
				r, err := e.Vote(who, d.ID, total%3, now)
				must(t, err)
				if !r.Valid {
					t.Fatal(r.Reason)
				}
			}
		}
	}
	if kinds[Head] == 0 || kinds[Mood] == 0 || total < 500 {
		t.Errorf("%v %d", kinds, total)
	}
	if share := float64(repeats) / float64(total); share > .08 {
		t.Errorf("同一个角色接连出现的比例 %.0f%%", share*100)
	}
	tb := e.Table()
	if len(tb.Pics) != 36 || len(tb.Looks) != 12 {
		t.Fatalf("%d %d", len(tb.Pics), len(tb.Looks))
	}
	ranks := map[int]bool{}
	for _, l := range tb.Looks {
		if l.Head == nil || l.Mood == nil || l.Head.Of != 12 || l.Head.Status != Formal {
			t.Fatalf("%+v", l)
		}
		ranks[l.Head.Rank] = true
	}
	if len(ranks) != 12 || !ranks[1] || !ranks[12] {
		t.Error("名次应该是 1 到 12", ranks)
	}
}

// give 让 who 投一对指定的图，不经过抽题。
func (e *Engine) give(t *testing.T, who, a, b string, at time.Time) *duel {
	t.Helper()
	d := &Duel{ID: newID(), Person: who, A: a, B: b, At: at.UnixMilli(), Rules: len(e.rules) - 1}
	must(t, e.record(event{Kind: evDuel, Duel: d}))
	return e.duels[d.ID]
}

func headOf(i int) string { return PicID(headIn, fmt.Sprintf("头角色%02d", i)) }

func (e *Engine) vote(t *testing.T, d *duel, choice int, at time.Time) Result {
	t.Helper()
	r, err := e.Vote(d.Person, d.ID, choice, at)
	must(t, err)
	return r
}

// 只认第一次；换设备、重试、跨日。
func TestFirstVoteCounts(t *testing.T) {
	e := started(t, 12, 0)
	d := e.give(t, "甲", headOf(0), headOf(1), noon)
	night := time.Date(2027, 1, 1, 23, 59, 0, 0, beijing)
	next := night.Add(2 * time.Minute) // 断网投的，过了零点才送到
	if r := e.vote(t, d, 1, next); !r.Valid || r.Choice != 1 {
		t.Fatalf("%+v", r)
	}
	if r := e.vote(t, d, 1, next.AddDate(0, 0, 5)); !r.Valid || e.person("甲").votes != 1 {
		t.Error("重试返回原来的结果，不重复算")
	}
	if r := e.vote(t, d, 2, next); r.Choice != 1 || e.person("甲").votes != 1 {
		t.Error("另一台设备投了别的，按第一次的算")
	}
	b, _ := e.Next("甲", nil, night)
	if b.Today != 0 {
		t.Error("算在收到的那天")
	}
	if b, _ = e.Next("甲", nil, next); b.Today != 1 {
		t.Error("算在收到的那天", b.Today)
	}
	if _, err := e.Vote("乙", d.ID, 1, next); err == nil {
		t.Error("不能替别人投")
	}
	if _, err := e.Vote("甲", d.ID, 3, next); err == nil {
		t.Error("选项不对")
	}
	// 同一天同一张图；30 天的边界：1 月 2 日投的，2 月 1 日零点起可以再投
	if r := e.vote(t, e.give(t, "甲", headOf(1), headOf(2), next), 1, next); r.Valid || r.Reason != whyDaily {
		t.Errorf("%+v", r)
	}
	edge := time.Date(2027, 2, 1, 0, 0, 0, 0, beijing)
	if r := e.vote(t, e.give(t, "甲", headOf(1), headOf(0), next), 1, edge.Add(-time.Second)); r.Valid || r.Reason != whyAgain {
		t.Errorf("换了上下还是同一对：%+v", r)
	}
	if r := e.vote(t, e.give(t, "甲", headOf(1), headOf(0), next), 1, edge); !r.Valid {
		t.Errorf("满 30 天了：%+v", r)
	}
}

// 参数改了：发出去的题按原来的规则复核；计分参数改了全部重算；重新打开以后一样。
func TestParamsAndReplay(t *testing.T) {
	e := started(t, 12, 0)
	e.vote(t, e.give(t, "甲", headOf(0), headOf(1), noon), 1, noon)
	at := noon.AddDate(0, 0, 35)
	old := e.give(t, "甲", headOf(0), headOf(1), at)
	p := Defaults()
	p.PairGap = 60
	must(t, e.SetParams(p, "莫", at))
	if r := e.vote(t, old, 1, at); !r.Valid {
		t.Errorf("发题时是 30 天：%+v", r)
	}
	if r := e.vote(t, e.give(t, "甲", headOf(0), headOf(1), at), 1, at.AddDate(0, 0, 35)); r.Valid {
		t.Error("新发的按 60 天")
	}
	for i := range 40 {
		day := at.AddDate(0, 0, 100+i)
		b, err := e.Next("乙", nil, day)
		must(t, err)
		for _, d := range b.Duels {
			e.vote(t, e.duels[d.ID], i%3, day)
		}
	}
	was := e.person("乙").scores[headOf(3)].s
	p.Decay = 20
	must(t, e.SetParams(p, "莫", at))
	if e.person("乙").scores[headOf(3)].s == was {
		t.Error("改了衰减参数要重算")
	}
	for _, bad := range []func(p *Params){func(p *Params) { p.FormN = 2 }, func(p *Params) { p.FormM = 2 }, func(p *Params) { p.HeadShare = 101 }, func(p *Params) { p.PerDay = 0 }, func(p *Params) { p.Decay = math.NaN() }} {
		q := Defaults()
		if bad(&q); e.SetParams(q, "莫", at) == nil {
			t.Errorf("%+v 不该通过", q)
		}
	}

	again, err := Open(e.log.path)
	must(t, err)
	pics, looks := cast(12, 0)
	must(t, again.SetPics(pics, looks, at))
	if fmt.Sprint(again.Table(), again.now(), again.open) != fmt.Sprint(e.Table(), e.now(), e.open) {
		t.Error("重新打开以后不一样")
	}
	for _, who := range people {
		x, y := e.person(who), again.person(who)
		if len(x.pending) != len(y.pending) || fmt.Sprint(x.recent) != fmt.Sprint(y.recent) || x.votes != y.votes {
			t.Errorf("%s 不一样：%d %d", who, len(x.pending), len(y.pending))
		}
		for id, v := range x.scores {
			if y.scores[id] == nil || math.Abs(v.s-y.scores[id].s) > 1e-12 || v.n != y.scores[id].n {
				t.Error(who, id)
			}
		}
	}
}

// 换图、删图、换池、分配创建人。
func TestPicChanges(t *testing.T) {
	e := started(t, 12, 0)
	pics, looks := cast(12, 0)
	d := e.give(t, "甲", headOf(0), headOf(1), noon)
	must(t, e.SetPics(pics[1:], looks[1:], noon))
	if r := e.vote(t, d, 1, noon); r.Valid || r.Reason != whyChanged || e.person("甲").votes != 0 {
		t.Errorf("断网时图没了，补传的不算：%+v", r)
	}
	must(t, e.SetPics(pics, looks, noon))
	if r := e.vote(t, d, 1, noon); r.Valid {
		t.Error("图恢复了，作废的题也不再生效")
	}
	for i := range 5 {
		e.vote(t, e.give(t, "甲", headOf(0), headOf(2+i), noon), 1, noon.AddDate(0, 0, i))
	}
	was := e.person("甲").scores[headOf(0)].n
	// 删掉以后，同一个原文件传到同一个池的另一个角色下：沿用原来的历史，当天评过的也不能再评
	moved := slices.Clone(pics)
	moved[0].Asset, moved[0].Owners = "新角色", []string{"乙"}
	must(t, e.SetPics(moved, looks, noon))
	if e.person("甲").n(headOf(0)) != was || was != 5 {
		t.Error("同一个原文件沿用历史", was)
	}
	day := noon.AddDate(0, 0, 4)
	if r := e.vote(t, e.give(t, "甲", headOf(0), headOf(9), day), 1, day); r.Reason != whyDaily {
		t.Errorf("%+v", r)
	}
	// 换了性别就是新图；换回来接着用
	other := slices.Clone(pics)
	other[0].Pool = PoolOf(Head, "写实", "男")
	other[0].ID = PicID(other[0].Pool, other[0].Hash)
	must(t, e.SetPics(other, looks, noon))
	if e.person("甲").n(other[0].ID) != 0 {
		t.Error("换池从头开始")
	}
	must(t, e.SetPics(pics, looks, noon))
	if e.person("甲").n(headOf(0)) != 5 {
		t.Error("换回来接着用")
	}
	// 分配成自己的：未结算的题作废，以后抽不到
	mine := e.give(t, "丙", headOf(3), headOf(4), noon)
	own := slices.Clone(pics)
	own[3].Owners = []string{"丙"}
	must(t, e.SetPics(own, looks, noon))
	if r := e.vote(t, mine, 1, noon); r.Reason != whyOwn {
		t.Errorf("%+v", r)
	}
	// 乙补传了一张：乙评不到这张，别的照样能评
	own[5].Owners = []string{"丙", "乙"}
	must(t, e.SetPics(own, looks, noon))
	for i := range 60 {
		b, _ := e.Next("乙", nil, noon.AddDate(0, 0, 60+i))
		for _, d := range b.Duels {
			if d.A == headOf(5) || d.B == headOf(5) {
				t.Fatal("抽到自己传的了")
			}
			e.vote(t, e.duels[d.ID], 0, noon.AddDate(0, 0, 60+i))
		}
	}
	// 几套造型沿用同一个头部：一个分数、一个名次
	same := append(slices.Clone(looks), Look{ID: "另一套", Asset: "角色06", Style: "写实", Gender: "女", Head: "头角色06"})
	must(t, e.SetPics(pics, same, noon))
	e.people["丙"] = e.people["乙"]
	e.people["丁"] = e.people["乙"]
	e.table = nil
	tb := e.Table()
	a, b := tb.Looks["造型角色06"].Head, tb.Looks["另一套"].Head
	if a == nil || b == nil || *a != *b || a.Of != len(tb.Pics) {
		t.Errorf("%+v %+v", a, b)
	}
}

// 全选都不喜欢的人，相对分都接近 0，几乎不影响排名。
func TestAllDislike(t *testing.T) {
	e := started(t, 12, 0)
	for day := range 30 {
		for {
			b, _ := e.Next("甲", nil, noon.AddDate(0, 0, day))
			if len(b.Duels) == 0 {
				break
			}
			e.vote(t, e.duels[b.Duels[0].ID], 0, noon.AddDate(0, 0, day))
		}
	}
	for id, v := range e.relative(e.person("甲")) {
		if math.Abs(v) > .25 {
			t.Errorf("%s 的相对分 %.2f", id, v)
		}
	}
}

// 两台电脑算成一个人：票合在一起，自己另一台上传的也不评；可以再分开。
func TestMerge(t *testing.T) {
	e := started(t, 12, 0, "甲")
	b, _ := e.Next("乙", nil, noon)
	for _, d := range b.Duels {
		e.vote(t, e.duels[d.ID], 1, noon)
	}
	b, _ = e.Next("乙", nil, noon)
	must(t, e.Merge("乙", "甲", noon))
	if b, _ := e.Next("甲", nil, noon); len(b.Duels) != 0 || b.Today != 2 {
		t.Errorf("都是自己的：%+v", b)
	}
	if e.Merge("甲", "乙", noon) == nil || e.Merge("甲", "丙", noon) == nil {
		t.Error("名下有别的电脑时不能再并给别人")
	}
	must(t, e.Merge("乙", "", noon))
	if e.person("甲").votes != 0 || e.person("乙").votes != 2 {
		t.Error("分开以后各归各的")
	}
	if b, _ := e.Next("乙", nil, noon); len(b.Duels) != 2 {
		t.Error("分开以后又能评")
	}
}

// 图片加载不出来：作废换题，这次使用中不再出现，重新进来可以再试。
func TestFail(t *testing.T) {
	e := started(t, 8, 0)
	b, _ := e.Next("甲", nil, noon)
	bad := b.Duels[0].A
	must(t, e.Fail("甲", b.Duels[0].ID, bad, noon))
	if e.Fail("甲", b.Duels[1].ID, bad, noon) == nil {
		t.Error("不是这道题里的图")
	}
	for range 10 {
		b, _ = e.Next("甲", []string{bad}, noon)
		if len(b.Duels) == 0 {
			break
		}
		if b.Duels[0].A == bad || b.Duels[0].B == bad {
			t.Fatal("不该再出现")
		}
		e.vote(t, e.duels[b.Duels[0].ID], 0, noon)
	}
	if b, _ := e.Next("甲", nil, noon); b.Today == 0 || e.fails[bad] != 1 || e.person("甲").n(bad) != 0 {
		t.Error("作废的不算场次")
	}
}

// 最后半行没写完、中间有坏行时照样能打开。
func TestTornJournal(t *testing.T) {
	e := started(t, 12, 0)
	d := e.give(t, "甲", headOf(0), headOf(1), noon)
	f, _ := os.OpenFile(e.log.path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"kind":"vote","id":"` + d.ID[:3])
	f.Close()
	again, err := Open(e.log.path)
	must(t, err)
	pics, looks := cast(12, 0)
	must(t, again.SetPics(pics, looks, noon))
	if r := again.vote(t, again.duels[d.ID], 1, noon); !r.Valid {
		t.Fatal(r)
	}
	last, err := Open(e.log.path)
	must(t, err)
	if last.person("甲").votes != 1 {
		t.Error("接在半行后面写坏了")
	}
	b, _ := os.ReadFile(e.log.path)
	if n := strings.Count(string(b), "\n"); n < 5 {
		t.Error(n)
	}
	st, _ := os.Stat(e.log.path)
	if st.Mode().Perm() != 0o600 {
		t.Error("只有自己能读：", st.Mode())
	}
}

// 写不进硬盘：题不发，票不算，内存里也不能先改。
func TestDiskFull(t *testing.T) {
	e := started(t, 12, 0)
	d := e.give(t, "甲", headOf(0), headOf(1), noon)
	good := e.log.path
	e.log.path = filepath.Join(t.TempDir(), "没有这个文件夹", "x")
	if _, err := e.Vote("甲", d.ID, 1, noon); err == nil || e.person("甲").votes != 0 || d.state != pending {
		t.Error("没写进去就不能算")
	}
	if _, err := e.Next("乙", nil, noon); err == nil {
		t.Error("题也不能发")
	}
	e.log.path = good
	if r := e.vote(t, d, 1, noon); !r.Valid {
		t.Error(r)
	}
}

// 误合并期间评的票，分开以后各归各的。
func TestSplitKeepsVotes(t *testing.T) {
	e := started(t, 12, 0)
	must(t, e.Merge("乙", "甲", noon))
	for i, who := range []string{"乙", "乙", "甲"} {
		b, err := e.Next(who, nil, noon)
		must(t, err)
		if _, err := e.Vote(who, b.Duels[0].ID, 1+i%2, noon); err != nil {
			t.Fatal(err)
		}
	}
	if e.person("甲").votes != 3 {
		t.Fatal(e.person("甲").votes)
	}
	must(t, e.Merge("乙", "", noon))
	if e.person("甲").votes != 1 || e.person("乙").votes != 2 {
		t.Errorf("甲 %d，乙 %d", e.person("甲").votes, e.person("乙").votes)
	}
	if v := e.Votes(0); v[0].Device != "甲" || v[1].Device != "乙" || v[1].Person != "乙" {
		t.Errorf("%+v", v)
	}
	again, err := Open(e.log.path)
	must(t, err)
	if again.person("甲").votes != 1 || again.person("乙").votes != 2 {
		t.Error("重新打开以后也一样")
	}
}

// 时钟快过又调回来：每天一次的限制照样有效，今日已评也数得对。
func TestClockBack(t *testing.T) {
	e := started(t, 12, 0)
	ahead := noon.AddDate(0, 0, 40)
	e.vote(t, e.give(t, "甲", headOf(0), headOf(1), ahead), 1, ahead)
	if r := e.vote(t, e.give(t, "甲", headOf(2), headOf(3), noon), 1, noon); !r.Valid {
		t.Fatal(r)
	}
	if r := e.vote(t, e.give(t, "甲", headOf(2), headOf(4), noon), 1, noon); r.Reason != whyDaily {
		t.Errorf("%+v", r)
	}
	if b, _ := e.Next("甲", nil, noon); b.Today != 1 {
		t.Error(b.Today)
	}
}

// 全身图和人像一样，一张图占一个名次；出题按占比分，哪一类还没有题时，其他两类之间的比例不变。
func TestBody(t *testing.T) {
	e := engine(t)
	for _, p := range people {
		must(t, e.Join(p, noon))
	}
	pics, looks := cast(12, 1, "没人")
	in := PoolOf(Body, "写实", "女")
	for i := range looks {
		looks[i].Body = "身" + looks[i].Asset
		pics = append(pics, Pic{ID: PicID(in, looks[i].Body), Hash: looks[i].Body, Type: Body, Pool: in, Asset: looks[i].Asset, Owners: []string{"没人"}})
	}
	again := looks[3]
	again.ID, again.Head, again.Moods = "另一套", "", nil // 同一项资产的另一套，用同一张全身图
	must(t, e.SetPics(pics, append(looks, again), noon))
	if e.open[in] == 0 {
		t.Fatal("人和角色都够了，要开始出题")
	}
	share := func(p Params) map[string]int {
		got := map[string]int{}
		for range 20000 {
			k := e.kinds(p)
			if len(k) != 3 || k[0] == k[1] || k[1] == k[2] || k[0] == k[2] {
				t.Fatalf("每类都要试一次：%v", k)
			}
			got[k[0]]++
			if k[0] == Body { // 没有全身题时轮到谁
				got["补"+k[1]]++
			}
		}
		return got
	}
	near := func(what string, got, want int) {
		t.Helper()
		if math.Abs(float64(got-want)) > 500 {
			t.Errorf("%s：%d，应该约 %d", what, got, want)
		}
	}
	g := share(Defaults())
	near("人像", g[Head], 8000)
	near("全身", g[Body], 6000)
	near("氛围", g[Mood], 6000)
	near("没有全身题时的人像", g["补"+Head], 6000*4/7)
	p := Defaults()
	p.HeadShare, p.BodyShare = 100, 0
	near("只出人像", share(p)[Head], 20000)
	p.BodyShare = 1
	if p.Check() == nil {
		t.Error("加起来不能超过 100%")
	}
	for day := range 8 {
		now := noon.AddDate(0, 0, day)
		for _, who := range people {
			for n := range 30 {
				b, err := e.Next(who, nil, now)
				must(t, err)
				if len(b.Duels) == 0 {
					break
				}
				e.vote(t, e.duels[b.Duels[0].ID], n%3, now)
			}
		}
	}
	tb := e.Table()
	a, b := tb.Looks["造型角色03"].Body, tb.Looks["另一套"].Body
	if a == nil || b == nil || *a != *b || a.Of != 12 || tb.Looks["另一套"].Head != nil {
		t.Errorf("%+v %+v", a, b)
	}
	seen := map[int]bool{}
	for _, l := range looks {
		if c := tb.Looks[l.ID].Body; c != nil {
			seen[c.Rank] = true
		}
	}
	if len(seen) != 12 {
		t.Errorf("一张图一个名次：%v", seen)
	}
}
