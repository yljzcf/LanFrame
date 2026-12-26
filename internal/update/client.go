package update

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// 新版本从两种地方来，连法不一样：
//   - 同事的电脑：在局域网里，永远直接连（代理连不到局域网），也不跟着对方给的地址跳转，免得被引去别处。
//   - GitHub：先走代理，走不通再直接连一次。GitHub 会转到它存文件的地方，可以跟着走，但不能转到本机或者局域网里。

// PeerClient 是找同事要新版本用的。
func PeerClient() *http.Client {
	return &http.Client{
		Transport:     newTransport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// GitHubClient 是从 GitHub 检查和下载用的。system 返回系统设置里访问这个网址要走的代理，不用代理时返回 nil。
func GitHubClient(system func(*url.URL) *url.URL) *http.Client {
	tr := newTransport()
	tr.Proxy = func(r *http.Request) (*url.URL, error) {
		p, _ := r.Context().Value(viaProxy{}).(*url.URL)
		return p, nil
	}
	return &http.Client{
		Transport:     &proxyFirst{tr: tr, system: system, wait: 20 * time.Second},
		CheckRedirect: checkRedirect,
	}
}

func newTransport() *http.Transport {
	return &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
}

// viaProxy 是请求里记着"这次走哪个代理"的键。
type viaProxy struct{}

// proxyRest：代理走不通以后，这么久之内都直接连。下载一次要跳转几回，不用每回都再等它一遍。
const proxyRest = time.Minute

// proxyFirst 先走代理，走不通（没开着、连不上、没有回应）再直接连一次。
type proxyFirst struct {
	tr     *http.Transport
	system func(*url.URL) *url.URL
	wait   time.Duration // 走代理时最多等这么久开始回应。有的代理软件收下了连接，却一直没有下文

	mu    sync.Mutex
	until time.Time // 这之前不走代理
}

func (t *proxyFirst) RoundTrip(r *http.Request) (*http.Response, error) {
	proxy := t.proxy(r.URL)
	if proxy == nil {
		return t.tr.RoundTrip(r)
	}
	// 只管到开始回应为止，之后下载多久都行，所以开始回应了就把定时器停掉
	ctx, cancel := context.WithCancel(context.WithValue(r.Context(), viaProxy{}, proxy))
	timer := time.AfterFunc(t.wait, cancel)
	resp, err := t.tr.RoundTrip(r.WithContext(ctx))
	inTime := timer.Stop()
	if err == nil && inTime {
		return resp, nil
	}
	cancel()
	if err == nil { // 刚开始回应就到时间了，连接已经断开
		resp.Body.Close()
		err = context.DeadlineExceeded
	}
	if r.Context().Err() != nil {
		return nil, err
	}
	log.Printf("更新：走代理 %s 没连上，直接连一次：%v", proxy.Host, err)
	t.mu.Lock()
	t.until = time.Now().Add(proxyRest)
	t.mu.Unlock()
	return t.tr.RoundTrip(r)
}

// envProxy 按环境变量选代理，测试里换掉。
var envProxy = http.ProxyFromEnvironment

// proxy 决定访问 u 走哪个代理：环境变量优先，没设再看系统设置。返回 nil 是直接连。
func (t *proxyFirst) proxy(u *url.URL) *url.URL {
	t.mu.Lock()
	rest := time.Now().Before(t.until)
	t.mu.Unlock()
	if rest || localHost(u.Hostname()) {
		return nil
	}
	if os.Getenv(strings.ToUpper(u.Scheme)+"_PROXY") != "" || os.Getenv(u.Scheme+"_proxy") != "" {
		if p, err := envProxy(&http.Request{URL: u}); err == nil {
			return p // 也可能是 NO_PROXY 里写了不走代理
		}
	}
	return t.system(u)
}

// checkRedirect 限制 GitHub 能把下载转到哪里：不能转到本机和局域网里的地址，也不能从加密的退回不加密的。
// 只看网址，不查域名对应哪个 IP：有的加速工具就是把 GitHub 的域名指到本机，证书对得上就行。
func checkRedirect(r *http.Request, via []*http.Request) error {
	switch {
	case len(via) >= 5:
		return errors.New("跳转的次数太多")
	case localHost(r.URL.Hostname()):
		return errors.New("不能跳转到本机或局域网里的地址")
	case via[0].URL.Scheme == "https" && r.URL.Scheme != "https":
		return errors.New("不能跳转到不加密的地址")
	}
	return nil
}

// localHost 判断是不是本机或者局域网里的地址。代理软件会把外网的域名对应到 198.18.x.x，那个不算。
func localHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsPrivate() || !ip.IsGlobalUnicast()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	last := host[strings.LastIndexByte(host, '.')+1:]
	// 没有点的是局域网里的电脑名；最后一段全是数字的，系统会当成另一种写法的 IP（比如 127.1）
	return last == host || last == "local" || last == "localhost" || strings.Trim(last, "0123456789") == ""
}
