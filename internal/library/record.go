// Package library 是资产库的资料：谁在什么时候建了、改了、清理了哪项资产。
//
// 没有服务器，每台电脑都有全部资料。每次改动是一条签过名的记录，只增加、不修改，电脑之间互相补齐。
// 所有电脑把同样的记录按同样的顺序（见 less）重放一遍，得到的结果就一样；没有权限的改动在重放时跳过。
// 图片和音频不在记录里，只记内容的哈希，见 files.go。
package library

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"lanreview/internal/store"
)

const (
	domain      = "lanreview-library-1"
	recordsName = "records.jsonl"
	maxRecord   = 256 << 10 // 一条记录最大多少，200 张图、文件名都很长的造型也放得下
	maxPage     = 8 << 20   // 一次最多给别人这么多
	maxKey      = 200
	clockAhead  = 1 << 20 // 时钟最多比见过的快这么多，防止有人发来极大的数，让大家再也没法往后排
)

// 记录的种类。Key 说明改的是哪一样，同一个 Key 后面的盖掉前面的。
const (
	KindAsset = "asset" // 资产的资料，Key 是资产编号
	KindLook  = "look"  // 一套造型，Key 是造型编号
	KindPick  = "pick"  // 项目选用或移出资产，Key 是 项目标记/资产编号/设备
	KindClean = "clean" // 0.8.8 到 0.8.10 的清理标记，现在不用了，留着才收得下旧记录
	KindPurge = "purge" // 创建人或管理员从资产库里删除，Key 是资产或造型的编号
	KindHold  = "hold"  // 这台电脑存着、或者清理了这项资产的原图，Key 是 资产编号/设备。只存一部分造型时写明没存哪几套
	KindRate  = "rate"  // 0.8.8 的星级打分，现在不用了，留着才收得下别人那里的旧记录。评分见 internal/rating
	KindOld   = "old"   // 旧项目，只有管理员能建、改名、删除，Key 是 old- 开头的项目标记
	KindAsk   = "ask"   // 请别的资产让出名字，Key 是自己的资产编号，见 names.go
	KindScene = "scene" // 场景的资料，内容和 asset 一样。单独一种，0.9.4 和更早的版本不认识，就不会把场景混在角色里显示
)

var kinds = []string{KindAsset, KindLook, KindPick, KindClean, KindPurge, KindHold, KindRate, KindOld, KindAsk, KindScene}

// 一个人最多写多少，免得有人乱塞，把大家的硬盘占满。管理员要批量录入，不限。测试里改小
var (
	authorRecords = 50_000
	authorBytes   = 64 << 20
	totalBytes    = 1 << 30
)

var errFull = errors.New("这个人写的记录太多了")

// ErrSave 是收下的记录没能写进硬盘，之后还要再来取。
var ErrSave = errors.New("资产库的资料没有写进硬盘")

// Record 是一次改动。
type Record struct {
	Kind   string          `json:"kind"`
	Key    string          `json:"key"`
	Clock  int64           `json:"clock"` // 比写的时候见过的都大 1，先后关系以它为准，不靠各台电脑的时间
	Time   int64           `json:"time"`
	Author string          `json:"author"` // 设备 ID
	Name   string          `json:"name"`   // 写的人当时的用户名
	Data   json.RawMessage `json:"data"`
	Sig    string          `json:"sig,omitempty"`

	id   string // 内容的哈希，不传送，收到后自己算
	size int    // 传送时占多大，分页用
}

func (r *Record) payload() ([]byte, error) {
	c := *r
	c.Sig = ""
	return json.Marshal(&c)
}

// seal 算出编号并核对签名。不认识的种类不收：将来加了新的，没更新的电脑等更新以后再从别人那里补齐。
func (r *Record) seal() error {
	if !slices.Contains(kinds, r.Kind) || len(r.Key) > maxKey || len(r.Name) > maxKey {
		return errors.New("记录的种类或编号不对")
	}
	data, err := json.Marshal(r.Data) // 换成统一的写法。对方可能故意写得很省，转写以后大好几倍
	if err != nil {
		return err
	}
	r.Data = data
	b, err := r.payload()
	if err != nil {
		return err
	}
	if len(b) > maxRecord {
		return errors.New("记录太大")
	}
	r.size = len(b)
	if !store.VerifyBytes(r.Author, r.Sig, domain, b) {
		return errors.New("签名不对")
	}
	sum := sha256.Sum256(b)
	r.id = hex.EncodeToString(sum[:16])
	return nil
}

// less 是重放的顺序，所有电脑都一样。
func less(a, b *Record) int {
	switch {
	case a.Clock != b.Clock:
		return cmpInt(a.Clock, b.Clock)
	case a.Time != b.Time:
		return cmpInt(a.Time, b.Time)
	}
	return strings.Compare(a.id, b.id)
}

func cmpInt(a, b int64) int {
	if a < b {
		return -1
	}
	return 1
}

// Library 是这台电脑上的资产库资料。
type Library struct {
	path  string
	admin string // 管理员的设备 ID
	boot  string // 每次打开都不同，对方拿着旧的序号来问时，知道要从头给

	mu    sync.Mutex
	recs  []*Record // 按收到的顺序，序号就是下标
	known map[string]bool
	clock int64
	state *State // 重放的结果，有新记录时作废
	torn  bool   // 文件末尾可能有半行，下次先换行再写
	used  map[string]*quota
	total int
}

type quota struct{ n, bytes int }

// Open 读出资料，还没有时是空的。写到一半断电留下的半行、坏掉的行跳过，能从别人那里补回来。
func Open(dir, admin string) (*Library, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	l := &Library{path: filepath.Join(dir, recordsName), admin: admin, boot: store.RandomHex(8), known: map[string]bool{}, used: map[string]*quota{}}
	data, err := os.ReadFile(l.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err // 读不出来不能当成空的，不然会接着往后写
	}
	var recs []*Record
	bad := 0
	for line := range bytes.SplitSeq(data, []byte("\n")) { // 断电后可能有一大段是 0，按坏行跳过
		if len(line) == 0 {
			continue
		}
		r := &Record{}
		if len(line) > maxRecord*4 || json.Unmarshal(line, r) != nil {
			bad++
			continue
		}
		recs = append(recs, r)
	}
	for i, err := range sealAll(recs) {
		if err != nil {
			bad++
			continue
		}
		l.keep(recs[i])
	}
	if bad > 0 {
		log.Printf("资产库资料里有 %d 行读不懂，跳过，会从其他电脑补齐", bad)
	}
	// 最后一行没写完时，下次先换行再写，免得接在它后面一起坏掉
	l.torn = len(data) > 0 && data[len(data)-1] != '\n'
	return l, nil
}

// sealAll 核对一批记录。签名一条约 0.1 毫秒，分给几个核一起算。
func sealAll(recs []*Record) []error {
	errs := make([]error, len(recs))
	n := min(runtime.NumCPU(), len(recs))
	var wg sync.WaitGroup
	for w := range n {
		wg.Go(func() {
			for i := w; i < len(recs); i += n {
				errs[i] = recs[i].seal()
			}
		})
	}
	wg.Wait()
	return errs
}

func (l *Library) quota(author string) *quota {
	q := l.used[author]
	if q == nil {
		q = &quota{}
		l.used[author] = q
	}
	return q
}

func (l *Library) keep(r *Record) bool {
	if l.known[r.id] {
		return false
	}
	l.known[r.id] = true
	l.recs = append(l.recs, r)
	q := l.quota(r.Author)
	q.n, q.bytes, l.total = q.n+1, q.bytes+r.size, l.total+r.size
	l.clock = max(l.clock, r.Clock)
	l.state = nil
	return true
}

// write 接在文件末尾写。没写成（磁盘满了）时退回原来的长度，不留下半行。
func (l *Library) write(b []byte) error {
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if l.torn {
		b = append([]byte("\n"), b...)
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if err != nil {
		if f.Truncate(end) != nil {
			l.torn = true
		}
		return err
	}
	l.torn = false
	return nil
}

// Change 是要写的一样改动。
type Change struct {
	Kind, Key string
	Data      any
	At        int64 // 什么时候的事，搬旧数据时用；不写就是现在
}

// Commit 用这台电脑的身份写几样改动，一起写进硬盘，要么都成要么都不成。
// check 在锁里拿到最新的结果，决定改什么；它返回的错误原样交给用户。
func (l *Library) Commit(me *store.Identity, name string, check func(s *State) ([]Change, error)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	changes, err := check(l.current())
	if err != nil || len(changes) == 0 {
		return err
	}
	var out bytes.Buffer
	var recs []*Record
	now := time.Now().UnixMilli()
	for i, c := range changes {
		data, err := json.Marshal(c.Data)
		if err != nil {
			return err
		}
		r := &Record{Kind: c.Kind, Key: c.Key, Clock: l.clock + 1 + int64(i), Time: cmp.Or(c.At, now), Author: me.ID, Name: name, Data: data}
		b, err := r.payload()
		if err != nil {
			return err
		}
		r.Sig = me.SignBytes(domain, b)
		if err := r.seal(); err != nil {
			return err
		}
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		out.Write(append(line, '\n'))
		recs = append(recs, r)
	}
	if err := l.write(out.Bytes()); err != nil {
		return fmt.Errorf("资产库的资料没有写进硬盘：%w", err)
	}
	for _, r := range recs {
		l.keep(r)
	}
	return nil
}

// Merge 收下别人发来的记录，返回新增了几条。签名不对、时钟离谱的不收。写不进硬盘时返回 ErrSave，一条都不算收下。
func (l *Library) Merge(recs []*Record) (added int, err error) {
	recs = slices.DeleteFunc(recs, func(r *Record) bool { return r == nil })
	errs := sealAll(recs)
	l.mu.Lock()
	defer l.mu.Unlock()
	var out bytes.Buffer
	var fresh []*Record
	seen := map[string]bool{}
	adding := map[string]*quota{}
	size := 0
	for i, r := range recs {
		if errs[i] != nil {
			err = errs[i]
			continue
		}
		if l.known[r.id] || seen[r.id] {
			continue
		}
		if r.Clock <= 0 || r.Clock > l.clock+clockAhead {
			err = errors.New("记录的时钟不对")
			continue
		}
		q, more := l.quota(r.Author), adding[r.Author]
		if more == nil {
			more = &quota{}
			adding[r.Author] = more
		}
		if r.Author != l.admin && (q.n+more.n >= authorRecords || q.bytes+more.bytes+r.size > authorBytes || l.total+size+r.size > totalBytes) {
			err = errFull
			continue
		}
		line, e := json.Marshal(r)
		if e != nil {
			err = e
			continue
		}
		more.n, more.bytes, size = more.n+1, more.bytes+r.size, size+r.size
		out.Write(append(line, '\n'))
		seen[r.id] = true
		fresh = append(fresh, r)
	}
	if len(fresh) == 0 {
		return 0, err
	}
	if e := l.write(out.Bytes()); e != nil {
		return 0, fmt.Errorf("%w：%w", ErrSave, e)
	}
	for _, r := range fresh {
		l.keep(r)
	}
	return len(fresh), err
}

// Version 是现在的版本：boot 和记录条数都没变，就没有新东西。
func (l *Library) Version() (boot string, n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.boot, len(l.recs)
}

// Since 返回第 n 条以后的记录，最多 limit 条，加起来太大时少给一些，剩下的接着来取。boot 对不上时从头给。
func (l *Library) Since(boot string, n, limit int) (string, int, []*Record) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if boot != l.boot || n < 0 || n > len(l.recs) {
		n = 0
	}
	end, size := n, 0
	for end < len(l.recs) && end-n < limit && size < maxPage {
		size += l.recs[end].size
		end++
	}
	return l.boot, end, slices.Clone(l.recs[n:end])
}

// State 是重放以后的结果。拿到的只能看，不能改。
func (l *Library) State() *State {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current()
}

func (l *Library) current() *State {
	if l.state == nil {
		l.state = replay(l.recs, l.admin)
	}
	return l.state
}

// Admin 是管理员的设备 ID。
func (l *Library) Admin() string { return l.admin }
