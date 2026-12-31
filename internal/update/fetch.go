package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strings"
	"syscall"
)

// MaxSize 是安装包大小的上限，防止有人用一个没完没了的文件把硬盘塞满。
const MaxSize = 200 << 20

const repo = "yljzcf/LanFrame"

// releasesURL 是 GitHub Release 的地址。环境变量 LANFRAME_UPDATE_BASE 可以换成别的地址，只给开发测试用。
func releasesURL() string {
	if b := os.Getenv("LANFRAME_UPDATE_BASE"); b != "" {
		return strings.TrimRight(b, "/")
	}
	return "https://github.com/" + repo + "/releases"
}

// LatestURL 是最新版本的更新清单。用 Release 的下载地址而不是 GitHub API，没有访问次数限制。
func LatestURL() string { return releasesURL() + "/latest/download/update.json" }

// AllURL 列出最近的几个版本，包括标着“预发布”的。LatestURL 查不到预发布的，所以大家收不到。
// 用发布页的订阅地址，不用 GitHub API：API 按网络出口限次数，走代理时常常已经被别人用完了，会回 403。
func AllURL() string {
	if b := os.Getenv("LANFRAME_UPDATE_BASE"); b != "" {
		return strings.TrimRight(b, "/") + "/releases.atom"
	}
	return releasesURL() + ".atom"
}

// Newest 从 AllURL 的回应里找出最新的版本，没有时是空的。
func Newest(data []byte) string {
	var feed struct {
		Entries []struct {
			ID string `xml:"id"` // tag:github.com,2008:Repository/编号/v0.8.10
		} `xml:"entry"`
	}
	if xml.Unmarshal(data, &feed) != nil {
		return ""
	}
	newest := ""
	for _, e := range feed.Entries {
		if v := strings.TrimPrefix(path.Base(e.ID), "v"); Valid(v) && (newest == "" || Newer(v, newest)) {
			newest = v
		}
	}
	return newest
}

// FileURL 是某个版本的安装包在 GitHub 上的地址。
func FileURL(version, name string) string {
	return releasesURL() + "/download/v" + version + "/" + name
}

var (
	// ErrDamaged：本地的安装包和清单对不上。平时只比较大小，断电后可能留下大小对、内容不对的文件。
	ErrDamaged = errors.New("安装包损坏了")
	// ErrVanished：内容下载对了，存下来时文件却不见了，多半是被杀毒软件拦下了。
	ErrVanished = errors.New("安装包刚下载好就不见了")
)

// StatusError 是对方回应的状态码，不是 200 的都算失败，要转到别处的也是。
type StatusError int

func (e StatusError) Error() string { return fmt.Sprintf("返回 %d", int(e)) }

// Offline 判断是不是网络的问题：连不上，或者传到一半断了。
func Offline(err error) bool {
	var request *url.Error
	var conn *net.OpError
	return errors.As(err, &request) || errors.As(err, &conn) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded)
}

func open(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, StatusError(resp.StatusCode)
	}
	return resp.Body, nil
}

// Get 读取一个不大的文件（比如 update.json），最多 limit 字节。
func Get(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	body, err := open(ctx, client, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, limit))
}

// Download 把 url 下载到 dst，大小和 SHA-256 都要和清单一致；对不上时不留下任何文件。
func Download(ctx context.Context, client *http.Client, url string, f File, dst string) error {
	if f.Size <= 0 || f.Size > MaxSize {
		return errors.New("安装包大小不对")
	}
	body, err := open(ctx, client, url)
	if err != nil {
		return err
	}
	defer body.Close()
	out, err := os.Create(dst + ".part")
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(body, f.Size+1))
	switch {
	case err != nil:
	case n != f.Size:
		err = errors.New("下载到的安装包大小不对")
	case hex.EncodeToString(h.Sum(nil)) != f.SHA256:
		err = errors.New("下载到的安装包和清单对不上，可能被改动过，或者传错了")
	default:
		return commit(out, dst)
	}
	out.Close()
	os.Remove(out.Name())
	return err
}

// fsync 等文件真正写到硬盘上，测试里换掉。
var fsync = (*os.File).Sync

// commit 把写好的临时文件落盘，再改成正式的名字；没成时不留下临时文件。
// 不落盘的话，刚写完就断电，会留下名字和大小都对、内容却是空的文件。
func commit(f *os.File, dst string) error {
	err := fsync(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), dst)
	}
	if err != nil {
		if taken(f.Name(), err) {
			err = fmt.Errorf("%w（%v）", ErrVanished, err)
		}
		os.Remove(f.Name())
	}
	return err
}

// taken 判断刚写好的文件是不是被杀毒软件拿走了：文件已经没了，或者 Windows 说里面有病毒（225）、已经删掉（226）。
func taken(path string, err error) bool {
	_, serr := os.Stat(path)
	return errors.Is(serr, fs.ErrNotExist) ||
		runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(225)) || errors.Is(err, syscall.Errno(226)))
}

// VerifyFile 检查本地的安装包和清单是否一致，不一致时返回 ErrDamaged。
func VerifyFile(path string, f File) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(file, MaxSize+1))
	if err != nil {
		return err
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return ErrDamaged
	}
	return nil
}
