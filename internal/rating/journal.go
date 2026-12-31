package rating

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

// 评分的记录文件，一行一件事，只往后加，不改、不删。

const (
	evDuel  = "duel"  // 发题
	evVote  = "vote"  // 收票，有效无效都记
	evVoid  = "void"  // 题作废
	evFail  = "fail"  // 图片加载不出来
	evJoin  = "join"  // 有人第一次打开评分页
	evOpen  = "open"  // 一个池开始出题
	evRules = "rules" // 改参数
	evMerge = "merge" // 两台电脑算成一个人
	evPics  = "pics"  // 新上架的图
)

type event struct {
	Kind   string   `json:"kind"`
	At     int64    `json:"at,omitempty"`
	ID     string   `json:"id,omitempty"` // 题、图、人或池
	Duel   *Duel    `json:"duel,omitempty"`
	Choice int      `json:"choice,omitempty"`
	Valid  bool     `json:"valid,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Params *Params  `json:"params,omitempty"`
	By     string   `json:"by,omitempty"`
	To     string   `json:"to,omitempty"`
	IDs    []string `json:"ids,omitempty"`
}

var syncFile = (*os.File).Sync // 测试里换掉，不然几千票要等很久

type journal struct {
	path string
	torn bool // 文件末尾可能有半行，下次先换行再写
}

func openJournal(path string) (*journal, []event, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err // 读不出来不能当成空的，不然会接着往后写
	}
	var out []event
	bad := 0
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev event
		if json.Unmarshal(line, &ev) != nil {
			bad++
			continue
		}
		out = append(out, ev)
	}
	if bad > 0 {
		log.Printf("评分记录里有 %d 行读不懂，跳过", bad)
	}
	return &journal{path: path, torn: len(data) > 0 && data[len(data)-1] != '\n'}, out, nil
}

// write 接在文件末尾写。没写成（磁盘满了）时退回原来的长度，不留下半行。
func (j *journal) write(events []event) error {
	var b bytes.Buffer
	if j.torn {
		b.WriteByte('\n')
	}
	for _, ev := range events {
		line, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		b.Write(append(line, '\n'))
	}
	f, err := os.OpenFile(j.path, os.O_WRONLY|os.O_CREATE, 0o600) // 里面有每个人投了什么，只有自己能读
	if err != nil {
		return err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err = f.Write(b.Bytes()); err == nil {
		err = syncFile(f)
	}
	if err != nil {
		if f.Truncate(end) != nil {
			j.torn = true
		}
		return err
	}
	j.torn = false
	return nil
}
