package rating

import (
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	syncFile = func(*os.File) error { return nil }
	os.Exit(m.Run())
}

// 模拟 6 个人每天评，看排名和造出来的真实水平有多接近。稿子写的是第 40 天约 0.95。
func TestAccuracy(t *testing.T) {
	const chars, days = 30, 40
	sum, runs := 0.0, 4
	for seed := range runs {
		r := rand.New(rand.NewPCG(uint64(seed), 1))
		e := engine(t)
		who := append(slices.Clone(people), "己")
		for _, p := range who {
			must(t, e.Join(p, noon))
		}
		pics, looks := cast(chars, 0, who...)
		must(t, e.SetPics(pics, looks, noon))
		truth := map[string]float64{}
		taste := map[string]map[string]float64{}
		for _, x := range pics {
			truth[x.ID] = r.NormFloat64() * .8
		}
		for _, p := range who {
			taste[p] = map[string]float64{}
			for _, x := range pics {
				taste[p][x.ID] = truth[x.ID] + r.NormFloat64()*.5
			}
		}
		for day := range days {
			now := noon.AddDate(0, 0, day)
			for i, p := range who {
				if r.Float64() > .7 {
					continue
				}
				for range 30 {
					b, err := e.Next(p, nil, now)
					must(t, err)
					if len(b.Duels) == 0 {
						break
					}
					d := b.Duels[0]
					u, v, none := math.Exp(taste[p][d.A]), math.Exp(taste[p][d.B]), math.Exp(-1+.3*float64(i))
					x, c := r.Float64()*(u+v+none), 0
					if x < u {
						c = 1
					} else if x < u+v {
						c = 2
					}
					if _, err := e.Vote(p, d.ID, c, now); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		tb := e.Table()
		if len(tb.Pics) != chars {
			t.Fatalf("第 %d 天只有 %d 张上榜", days, len(tb.Pics))
		}
		sum += spearman(pics, func(id string) float64 { return tb.Pics[id].Score }, func(id string) float64 { return truth[id] })
	}
	if got := sum / float64(runs); got < .88 {
		t.Errorf("相关度只有 %.2f", got)
	} else {
		t.Logf("相关度 %.2f", got)
	}
}

func spearman(pics []Pic, x, y func(string) float64) float64 {
	rank := func(f func(string) float64) map[string]int {
		ids := make([]string, len(pics))
		for i, p := range pics {
			ids[i] = p.ID
		}
		slices.SortFunc(ids, func(a, b string) int {
			if f(a) < f(b) {
				return -1
			}
			return 1
		})
		out := map[string]int{}
		for i, id := range ids {
			out[id] = i
		}
		return out
	}
	a, b, d, n := rank(x), rank(y), 0.0, float64(len(pics))
	for id := range a {
		d += float64((a[id] - b[id]) * (a[id] - b[id]))
	}
	return 1 - 6*d/(n*(n*n-1))
}

// 图很多时领题、交票也要快。
func TestManyPics(t *testing.T) {
	e := engine(t)
	for _, p := range people {
		must(t, e.Join(p, noon))
	}
	pics, looks := cast(1500, 4, people...)
	must(t, e.SetPics(pics, looks, noon))
	begin := time.Now()
	const n = 60
	for i := range n {
		b, err := e.Next("甲", nil, noon)
		must(t, err)
		if _, err := e.Vote("甲", b.Duels[0].ID, i%3, noon); err != nil {
			t.Fatal(err)
		}
		e.Table()
	}
	if each := time.Since(begin) / n; each > 150*time.Millisecond {
		t.Errorf("7500 张图，每对要 %v", each)
	} else {
		t.Logf("7500 张图，每对 %v", each)
	}
}
