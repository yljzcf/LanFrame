package rating

import (
	"testing"
	"time"
)

func TestStats(t *testing.T) {
	e := started(t, 10, 1, "甲")
	n := 0
	voted := map[string]map[string]bool{} // 哪天有哪些人投过。出题是随机的，后面几天图不够，不是每个人都有题
	note := func(who string, now time.Time) {
		day := now.In(beijing).Format("2006-01-02")
		if voted[day] == nil {
			voted[day] = map[string]bool{}
		}
		if who == "戊" { // 后面合并到丁
			who = "丁"
		}
		voted[day][who] = true
	}
	for day := range 12 {
		now := noon.AddDate(0, 0, day)
		for _, who := range people[1:] {
			for range 12 {
				b, err := e.Next(who, nil, now)
				must(t, err)
				if len(b.Duels) == 0 {
					break
				}
				e.vote(t, e.duels[b.Duels[0].ID], n%3, now)
				n++
				note(who, now)
			}
		}
	}
	end := noon.AddDate(0, 0, 11)
	d := e.give(t, "乙", headOf(0), headOf(1), end)
	e.vote(t, d, 1, end) // 今天多半评过了
	note("乙", end)
	must(t, e.Merge("戊", "丁", end))
	s := e.Stats(end)
	if s.Valid+s.Invalid != n+1 || len(s.Days) != len(voted) || s.Days[0].Day != "2027-01-12" {
		t.Fatalf("%d %d %d %+v", s.Valid, s.Invalid, n, s.Days)
	}
	for _, x := range s.Days {
		if x.People != len(voted[x.Day]) {
			t.Errorf("%s：%d 人，应该是 %d 人", x.Day, x.People, len(voted[x.Day]))
		}
	}
	if len(s.Pools) != 2 || !s.Pools[0].Open || s.Pools[0].Chars != 10 || s.Pools[0].Testing+s.Pools[0].Trial+s.Pools[0].Formal != 10 || s.Pools[0].None <= .2 || s.Pools[0].None >= .5 {
		t.Errorf("%+v", s.Pools)
	}
	if len(s.Pics) != 20 || s.Grow <= 0 {
		t.Errorf("%d %f", len(s.Pics), s.Grow)
	}
	for _, x := range s.Pics {
		if (x.Status == Formal) != (x.Need == 0) || x.Quiet && x.Status == Formal || (x.Score > 0) != (x.Status != Testing) {
			t.Errorf("%+v", x)
		}
	}
	var ding *PersonStat
	for i := range s.People {
		if s.People[i].ID == "戊" {
			t.Error("合并以后不再单独列")
		}
		if s.People[i].ID == "丁" {
			ding = &s.People[i]
		}
	}
	if ding == nil || len(ding.Same) != 1 || ding.Total != ding.Picked["写实/女"][0]+ding.Picked["写实/女"][1]+ding.Picked["写实/女"][2] || ding.Coverage <= 0 || ding.Coverage > 1 {
		t.Errorf("%+v", ding)
	}
	if v := e.Votes(5); len(v) != 5 || v[0].Seq <= v[1].Seq || len(e.Votes(0)) != n+1 {
		t.Error("投票记录从新到旧")
	}
	if s.People[len(s.People)-1].ID != "甲" || s.People[len(s.People)-1].Left[headIn] != 0 {
		t.Errorf("甲都是自己的，没有能评的：%+v", s.People[len(s.People)-1])
	}
}
