package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"sync"

	"lanreview/internal/media"
	"lanreview/internal/store"
)

// fpSet 是用户对一些文件做过的决定（不再自动备份、不用恢复、备份要留着）、打开过哪些文件，按指纹记，
// 存在配置目录的 projects/项目标记/ 里，只在本机用。
type fpSet struct {
	path string
	what string // 日志和提示里的叫法

	mu     sync.Mutex
	m      map[string]bool
	broken bool // 读不出来：不知道用户决定过什么，先不替他做事，也不往回写

	saveMu sync.Mutex // 写文件一次一个
}

func loadFPSet(path, what string) *fpSet {
	s := &fpSet{path: path, what: what, m: map[string]bool{}, broken: true}
	if !s.ready() {
		log.Printf("%s（%s）读不出来，过一会儿再读", what, path)
	}
	return s
}

// ready 判断记录读出来了没有，上次没读出来的再读一次。
func (s *fpSet) ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.broken {
		return true
	}
	var m map[string]bool
	err := store.LoadSafe(s.path, func(data []byte) error {
		m = nil
		return json.Unmarshal(data, &m)
	})
	switch {
	case errors.Is(err, store.ErrDamaged):
		log.Printf("%s坏了，从空的开始", s.what)
		m = nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false
	}
	if m == nil {
		m = map[string]bool{}
	}
	s.m, s.broken = m, false
	return true
}

func (s *fpSet) has(fp string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[fp]
}

// add 记下几个文件，不是指纹的不记。
func (s *fpSet) add(fps ...string) error {
	return s.change(func(m map[string]bool) {
		for _, fp := range fps {
			if media.ValidFP(fp) {
				m[fp] = true
			}
		}
	})
}

func (s *fpSet) change(edit func(m map[string]bool)) error {
	if !s.ready() {
		return errors.New(s.what + "暂时读不出来，请过几秒再试")
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	edit(s.m)
	m := maps.Clone(s.m)
	s.mu.Unlock()
	err := saveJSON(s.path, m) // 等硬盘时不占着锁，安排传输、网页轮询都要看
	if err != nil {
		log.Printf("保存%s失败：%v", s.what, err)
	}
	return err
}
