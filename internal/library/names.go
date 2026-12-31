package library

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"lanreview/internal/store"
)

// 资产的编码和名字。
//
//   - 编码是四位字母加数字，不分大小写，写在资产页的链接里。由资产编号算出来，编号本来就是随机的，
//     所以不用在资料里另外记，旧版本的程序改过资料也不会丢；
//   - 名字全库不能重复，清理了的不占名字。想用的名字已经有人用时，可以请对方让出来：自己的先叫「名字-1」，
//     对方改了名，再自动去掉后缀。一个名字最多一个「-1」，有了就不能再请，免得越堆越多。

const (
	codeKinds  = 36 * 36 * 36 * 36
	WaitSuffix = "-1"
)

// codeOf 是编号的第 n 个候选编码。
func codeOf(id string, n int) string {
	sum := sha256.Sum256([]byte("code/" + strconv.Itoa(n) + "/" + id))
	s := strings.ToUpper(strconv.FormatUint(binary.BigEndian.Uint64(sum[:8])%codeKinds, 36))
	return strings.Repeat("0", 4-len(s)) + s
}

// takeCode 给新资产一个没人用过的编码。彻底清理了的也占着，旧链接不会打开成别人的。
func (s *State) takeCode(id string) string {
	for n := 0; ; n++ {
		if c := codeOf(id, n); s.codes[c] == "" {
			s.codes[c] = id
			return c
		}
	}
}

// NewAssetID 抽一个编码没人用过的编号。
func (s *State) NewAssetID(author string) string {
	for {
		if id := NewAssetID(author); s.codes[codeOf(id, 0)] == "" {
			return id
		}
	}
}

// NameKey 用来比较两个名字是不是一样：不分大小写，多余的空格不算。
func NameKey(name string) string { return strings.ToLower(strings.Join(strings.Fields(name), " ")) }

// AskData：请 Target 这项资产让出 Want 这个名字。Key 是自己的资产编号。No 是对方不让。
type AskData struct {
	Want   string `json:"want"`
	Target string `json:"target"`
	No     bool   `json:"no,omitempty"`
}

type Ask struct {
	Asset, Target, Want string
	By                  string
	At                  int64
	Refused             bool
}

func (s *State) applyAsk(r *Record) (what, target string) {
	var d AskData
	a := s.Assets[r.Key]
	if a == nil || a.Purged || json.Unmarshal(r.Data, &d) != nil {
		return "", ""
	}
	if d.No {
		q := s.Asks[r.Key]
		if q == nil || q.Refused || q.Target != d.Target || NameKey(q.Want) != NameKey(d.Want) || !s.CanEdit(r.Author, s.Assets[q.Target].Owner) {
			return "", ""
		}
		q.Refused = true
		return "不让出名字", s.Assets[q.Target].Name
	}
	d.Want = store.CleanName(d.Want, maxName)
	t := s.Assets[d.Target]
	// 对方这时可能已经改名了，只是申请的人还没同步到，照样收下：名字空着，马上就能换过来
	if t == nil || t == a || d.Want == "" || !s.CanEdit(r.Author, a.Owner) || NameKey(a.Name) != NameKey(d.Want+WaitSuffix) {
		return "", ""
	}
	s.Asks[r.Key] = &Ask{Asset: r.Key, Target: d.Target, Want: d.Want, By: r.Author, At: r.Time}
	return "请对方让出名字", t.Name
}

// 请人让出名字，到哪一步了。
const (
	AskWait    = "wait"    // 等对方
	AskFree    = "free"    // 腾出来了，马上换过来
	AskGiven   = "given"   // 换好了
	AskRefused = "refused" // 对方不让
	AskOver    = ""        // 不算数了：自己又改了名，或者资产清理了
)

func (s *State) AskState(q *Ask) string {
	a := s.Assets[q.Asset]
	switch key := NameKey(a.Name); {
	case a.Gone() || a.Cleaned != nil:
		return AskOver
	case key == NameKey(q.Want):
		return AskGiven
	case key != NameKey(q.Want+WaitSuffix):
		return AskOver
	case q.Refused:
		return AskRefused
	}
	switch h := s.NameHolder(q.Want, q.Asset); {
	case h == nil:
		return AskFree
	case h.ID == q.Target:
		return AskWait
	}
	return AskOver // 断网时别人先用上了
}

// NameHolder 是用着这个名字的资产，不算 self。断网时可能起重，这时先用上的算数。
func (s *State) NameHolder(name, self string) (holder *Asset) {
	key := NameKey(name)
	for _, a := range s.Assets {
		if a.ID != self && a.Cleaned == nil && !a.Gone() && NameKey(a.Name) == key && (holder == nil || earlier(a, holder)) {
			holder = a
		}
	}
	return holder
}

// NameKept：刚腾出来，留给正在等的那项，别人不能用。
func (s *State) NameKept(name, self string) bool {
	key := NameKey(name)
	for _, q := range s.Asks {
		if q.Asset != self && NameKey(q.Want) == key && s.AskState(q) == AskFree {
			return true
		}
	}
	return false
}

// CanAsk：能不能请对方让出这个名字。
func (s *State) CanAsk(name, self string) bool {
	if q := s.Asks[self]; q != nil && q.Refused && NameKey(q.Want) == NameKey(name) { // 对方说过不让了，不能反复问
		return false
	}
	return !strings.HasSuffix(name, WaitSuffix) && s.NameHolder(name+WaitSuffix, self) == nil
}

// Clashes 是和别的资产重名、又是后用上的那些，要换名字。清理过又恢复的，从恢复时算起。
func (s *State) Clashes() []*Asset {
	first := map[string]*Asset{}
	var out []*Asset
	for _, a := range s.byAge() {
		if a.Cleaned != nil {
			continue
		}
		if key := NameKey(a.Name); first[key] == nil {
			first[key] = a
		} else {
			out = append(out, a)
		}
	}
	return out
}

func (s *State) byAge() []*Asset {
	list := s.Shown()
	slices.SortFunc(list, func(a, b *Asset) int {
		if earlier(a, b) {
			return -1
		}
		return 1
	})
	return list
}

func earlier(a, b *Asset) bool { return a.named < b.named }
