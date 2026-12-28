package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"sync"

	"lanreview/internal/store"
)

// sources 记着“备份”里每个文件夹放的是谁的文件：设备 ID -> 文件夹名。
// 第一次备份时用对方当时的用户名，他以后改名也还存进原来的文件夹，不会整个重传一份；
// 两个人重名时，后来的那个叫“小王（3F9A）”，两个人的文件不会混在一起。
// 存在批注文件夹的 sources.json 里，和 backups.json 一样只有本机用，不参与同步。
type sources struct {
	path string

	mu sync.Mutex
	m  map[string]string
}

// loadSources 读记录。文件和上一份都坏了时返回空的和 store.ErrDamaged，可以接着用；读不出来时只返回错误。
func loadSources(path string) (*sources, error) {
	s := &sources{path: path}
	err := store.LoadSafe(path, func(data []byte) error {
		s.m = nil
		return json.Unmarshal(data, &s.m)
	})
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		err = nil
	case errors.Is(err, store.ErrDamaged):
		s.m = nil
	default:
		return nil, err
	}
	if s.m == nil {
		s.m = map[string]string{}
	}
	return s, err
}

// folder 是这位同事的文件存进“备份”里的哪个文件夹。还没有时按 name 起一个，记下来以后一直用它。
func (s *sources) folder(id, name string) (string, error) {
	if s == nil {
		return "", errNoShare // 准备备份的时候，共享文件夹打不开了
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if dir := s.m[id]; dir != "" {
		return safeName(dir), nil
	}
	used := map[string]bool{}
	for _, dir := range s.m {
		used[strings.ToLower(dir)] = true // Win 和 Mac 的磁盘默认都不分大小写
	}
	code := store.DeviceCode(id)
	dir := safeName(name)
	for _, c := range []string{code[:4], code} {
		if !used[strings.ToLower(dir)] {
			break
		}
		dir = safeName(name) + "（" + c + "）"
	}
	s.m[id] = dir
	if err := saveJSON(s.path, s.m); err != nil {
		delete(s.m, id)
		return "", err
	}
	return dir, nil
}

// owners 反过来：文件夹名 -> 设备 ID。同事从这台电脑的“备份”里转手时，靠它知道本来是谁的。
func (s *sources) owners() map[string]string {
	out := map[string]string{}
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, dir := range s.m {
		out[safeName(dir)] = id
	}
	return out
}

func (pj *Project) getSources() *sources {
	pj.mu.Lock()
	defer pj.mu.Unlock()
	return pj.sources
}
