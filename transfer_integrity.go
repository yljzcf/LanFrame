package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lanreview/internal/media"
)

// 完整性检查只用于备份，播放、列目录和扫描仍然不需要通读大文件。
const verifyHeader = "X-LanFrame-Checksum"

func fileDigest(ctx context.Context, f *os.File) (string, error) {
	before, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	after, err := f.Stat()
	if err != nil {
		return "", err
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return "", errors.New("校验时文件发生了变化")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func localDigest(ctx context.Context, p string) (string, error) {
	st, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("请检查文件类型")
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return fileDigest(ctx, f)
}

// 文件与校验使用同一套项目和路径检查。单独请求校验值，避免长视频拖慢首帧或触发下载的首包超时。
func serveChecksum(w http.ResponseWriter, r *http.Request, f *os.File) bool {
	w.Header().Set(verifyHeader, "sha256")
	if !strings.HasPrefix(r.URL.Path, "/peer/check/") {
		return false
	}
	sum, err := fileDigest(r.Context(), f)
	if err != nil {
		http.Error(w, "源文件暂时无法校验", http.StatusConflict)
		return true
	}
	w.Header().Set("Content-Type", "text/plain")
	fmt.Fprint(w, sum)
	return true
}

func (pj *Project) remoteDigest(ctx context.Context, id, addr, target string) (string, error) {
	client := &http.Client{Transport: pj.app.client.Transport, Timeout: 30 * time.Minute}
	resp, err := pj.peerDo(ctx, client, id, addr, strings.Replace(target, "/peer/", "/peer/check/", 1), nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, 65))
	if e != nil || resp.StatusCode != http.StatusOK || len(data) != 64 {
		return "", errors.New("无法校验对方的文件，请稍后重试")
	}
	return string(data), nil
}

// 同名、等长只说明可能重复。只有证实内容相同才复用，复用的文件不属于新任务。
func (pj *Project) existingCopy(ctx context.Context, p Peer, candidates []string, f fileEntry) string {
	var remote string
	for _, local := range candidates {
		if st, err := os.Lstat(local); err != nil || !st.Mode().IsRegular() || st.Size() != f.Size {
			continue
		}
		if remote == "" {
			var err error
			remote, err = pj.remoteDigest(ctx, p.ID, p.Addr, "/peer/file?path="+url.QueryEscape(f.Path))
			if err != nil {
				return ""
			}
		}
		if sum, err := localDigest(ctx, local); err == nil && sum == remote {
			return local
		}
	}
	return ""
}

func (pj *Project) verifyDownload(ctx context.Context, f *dlFile, id, addr, target string, size, mtime int64, modern bool) error {
	part := f.partPath()
	sum, err := localDigest(ctx, part)
	if err != nil {
		return errLocal{err}
	}
	restart := func() error {
		if err := os.Remove(part); err != nil {
			return errLocal{err}
		}
		f.got.Store(0)
		return errors.New("内容校验不一致，已丢弃临时文件，将从头备份")
	}
	if modern {
		expected, err := pj.remoteDigest(ctx, id, addr, target)
		if err != nil {
			return err
		}
		if sum != expected {
			return restart()
		}
	}
	if fp, ok := strings.CutPrefix(target, "/peer/video/"); ok {
		actual, err := media.Fingerprint(part, size)
		if err != nil {
			return errLocal{err}
		}
		if actual != fp {
			return restart()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	d := pj.app.dl
	d.mu.Lock()
	f.Digest = sum
	d.mu.Unlock()
	return pj.finishFile(id, f, part, size, mtime)
}

// 下载记录可能早于 0.7.4，或文件已被外部程序替换。无法证明仍是本次创建的文件时只允许清除记录。
func checkBeforeTrash(p, sum string) error {
	if _, err := os.Lstat(p); os.IsNotExist(err) {
		return nil
	}
	if sum != "" {
		if got, err := localDigest(context.Background(), p); err == nil && sum == got {
			return nil
		}
	}
	return fmt.Errorf("“%s”已改动或缺少校验记录，未移动文件。可点“清除所有项目的已结束记录”，或在文件夹中手动处理", filepath.Base(p))
}
