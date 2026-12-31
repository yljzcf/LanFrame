package rating

import (
	"errors"
	"fmt"
)

// Params 是管理员能改的参数，初始值是用户的《连续评分版 V3》里定的。
// 前七个只影响之后发的题；后面的一改，就用新参数把全部有效票重算一遍。
type Params struct {
	MinView   int     `json:"minView"`   // 每对最少看多久才能选，毫秒
	PairGap   int     `json:"pairGap"`   // 同一对隔几天才能再出
	PerDay    int     `json:"perDay"`    // 每人每天最多评同一张图几次
	FailSkip  int     `json:"failSkip"`  // 图片连续加载失败几次就换题
	Recent    int     `json:"recent"`    // 避开最近几对出现过的角色
	HeadShare int     `json:"headShare"` // 人像题占百分之几
	BodyShare int     `json:"bodyShare"` // 全身题占百分之几，剩下的是氛围题
	Decay     float64 `json:"decay"`     // 更新系数 w = max(Floor%, Decay/(Decay+n))
	Floor     float64 `json:"floor"`     // 百分之几
	Clamp     float64 `json:"clamp"`     // 汇总时离中位数最多多远
	ProvN     int     `json:"provN"`     // 暂定：几个人
	ProvM     int     `json:"provM"`     // 各评满几场，也是计入个人榜和全库分的门槛
	FormN     int     `json:"formN"`     // 正式：几个人
	FormM     int     `json:"formM"`     // 各评满几场
}

func Defaults() Params {
	return Params{MinView: 1000, PairGap: 30, PerDay: 1, FailSkip: 3, Recent: 5, HeadShare: 40, BodyShare: 30, Decay: 5, Floor: 5, Clamp: 1, ProvN: 3, ProvM: 3, FormN: 3, FormM: 5}
}

// 开始出题要的条件：至少这么多人，各有这么多个能评的角色。原来是 4 个人、6 个角色，2026-12-31 用户放低了，先让大家用起来。
// 出题早不等于出分早：上榜要 3 个人各评满 3 场，同一对 30 天只出一次，所以一个池里每人能评的角色有 4 个以上才上得了榜，
// 有 6 个以上才转得了正式，见 Params。
const (
	openVoters = 2
	openChars  = 3
)

func (p Params) Check() error {
	whole := func(name string, v, lo, hi int) error {
		if v < lo || v > hi {
			return fmt.Errorf("%s要在 %d 到 %d 之间", name, lo, hi)
		}
		return nil
	}
	real := func(name string, v, lo, hi float64) error {
		if !(v >= lo && v <= hi) {
			return fmt.Errorf("%s要在 %g 到 %g 之间", name, lo, hi)
		}
		return nil
	}
	err := errors.Join(
		whole("最短观看时间", p.MinView, 0, 10_000), whole("同一对的间隔", p.PairGap, 1, 3650), whole("每图每天的次数", p.PerDay, 1, 100),
		whole("加载失败换题", p.FailSkip, 1, 20), whole("避开最近的对数", p.Recent, 0, 50), whole("人像题占比", p.HeadShare, 0, 100), whole("全身题占比", p.BodyShare, 0, 100),
		real("衰减参数", p.Decay, 0.1, 1000), real("更新系数下限", p.Floor, 0, 100), real("限幅范围", p.Clamp, 0.01, 100),
		whole("暂定的人数", p.ProvN, 1, 1000), whole("暂定的场数", p.ProvM, 1, 1000), whole("正式的人数", p.FormN, 1, 1000), whole("正式的场数", p.FormM, 1, 1000))
	if err == nil && p.HeadShare+p.BodyShare > 100 {
		err = errors.New("人像题和全身题加起来不能超过 100%")
	}
	if err == nil && (p.FormN < p.ProvN || p.FormM < p.ProvM) {
		err = errors.New("正式的人数和场数不能比暂定的低")
	}
	return err
}
