package main

import (
	"net/http"
	"slices"
	"strings"
	"sync"
)

// notice 是要告诉用户、看过就可以收起来的话，比如记录坏了、已经用上一份恢复。
// 只记在内存里：修好只发生一次，之后一切照常，不看也不耽误用。
type notice struct {
	mu    sync.Mutex
	lines []string
}

func (n *notice) add(s string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if s != "" && !slices.Contains(n.lines, s) {
		n.lines = append(n.lines, s)
	}
}

func (n *notice) text() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return strings.Join(n.lines, "\n")
}

func (n *notice) clear() {
	n.mu.Lock()
	n.lines = nil
	n.mu.Unlock()
}

func (a *App) apiNoticeOK(w http.ResponseWriter, r *http.Request) {
	a.notice.clear()
	reply(w, nil)
}

func (pj *Project) apiNoticeOK(w http.ResponseWriter, r *http.Request) {
	pj.notice.clear()
	reply(w, nil)
}
