package platform

import (
	"net/url"
	"slices"
	"testing"
)

// via 是访问 rawURL 要走的代理，直接连时是空的。
func via(t *testing.T, p Proxy, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if x := p.For(u); x != nil {
		return x.String()
	}
	return ""
}

// 从真的 Mac 上抄来的输出：开着代理软件，例外列表里有网段、通配符和 <local>。
const scutilOut = `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : 192.168.0.0/16
    2 : 169.254/16
    3 : localhost
    4 : *.local
    5 : *.crashlytics.com
    6 : <local>
  }
  FTPPassive : 1
  HTTPEnable : 1
  HTTPPort : 7897
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7898
  HTTPSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 7899
  SOCKSProxy : 127.0.0.1
  __SCOPED__ : <dictionary> {
    en0 : <dictionary> {
      ExceptionsList : <array> {
        0 : github.com
      }
      HTTPSEnable : 1
      HTTPSPort : 1
      HTTPSProxy : 10.0.0.1
    }
  }
}
`

func TestScutilProxy(t *testing.T) {
	p := parseScutil(scutilOut)
	for u, want := range map[string]string{
		"https://github.com/x":           "http://127.0.0.1:7898",
		"http://github.com/x":            "http://127.0.0.1:7897",
		"https://localhost/":             "",
		"https://127.0.0.1:28380/":       "",
		"http://192.168.1.20:28380/":     "",
		"http://169.254.3.4/":            "",
		"http://192.169.1.20/":           "http://127.0.0.1:7897",
		"http://Mac.LOCAL/":              "",
		"https://e.crashlytics.com/":     "",
		"https://crashlytics.com/":       "http://127.0.0.1:7898",
		"http://nas/":                    "",
		"https://x.github.com.evil.com/": "http://127.0.0.1:7898",
	} {
		if got := via(t, p, u); got != want {
			t.Errorf("%s 走 %q，应该是 %q", u, got, want)
		}
	}

	// 只开了 SOCKS；关掉的那几项地址还留着，不能用
	p = parseScutil(`<dictionary> {
  ExcludeSimpleHostnames : 1
  HTTPEnable : 0
  HTTPPort : 7897
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 1080
  SOCKSProxy : ::1
}`)
	if got := via(t, p, "https://github.com/"); got != "socks5://[::1]:1080" {
		t.Errorf("只开了 SOCKS 时走 %q", got)
	}
	if got := via(t, p, "http://nas/"); got != "" {
		t.Errorf("勾了不包括简单主机名，应该直接连，实际走 %q", got)
	}
	for _, out := range []string{"", "<dictionary> {\n}\n", "No such key"} {
		if p := parseScutil(out); p.HTTP+p.HTTPS+p.SOCKS != "" || via(t, p, "https://github.com/") != "" {
			t.Errorf("%q：没设代理时应该直接连：%+v", out, p)
		}
	}
}

func TestWindowsProxy(t *testing.T) {
	const bypass = `localhost;127.*;10.*;192.168.*;*.corp.example;https://git.example:8443;<local>`
	for server, want := range map[string][2]string{ // 代理设置 -> 访问 http、https 网站各走哪里
		"127.0.0.1:7890":         {"http://127.0.0.1:7890", "http://127.0.0.1:7890"},
		"http://127.0.0.1:7890/": {"http://127.0.0.1:7890", "http://127.0.0.1:7890"},
		"http=127.0.0.1:1;https=127.0.0.1:2;socks=127.0.0.1:3": {"http://127.0.0.1:1", "http://127.0.0.1:2"},
		"http=127.0.0.1:1;socks=127.0.0.1:3":                   {"http://127.0.0.1:1", "socks5://127.0.0.1:3"},
		"http=127.0.0.1:1":                                     {"http://127.0.0.1:1", ""},
		"socks5://127.0.0.1:1080":                              {"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		"HTTPS=http://proxy.example:8080 ftp=x:1":              {"", "http://proxy.example:8080"},
		"": {"", ""},
	} {
		p := parseWinProxy(server, bypass)
		if got := [2]string{via(t, p, "http://github.com/"), via(t, p, "https://github.com/")}; got != want {
			t.Errorf("%q：走 %q，应该是 %q", server, got, want)
		}
	}
	p := parseWinProxy("127.0.0.1:7890", bypass)
	for _, u := range []string{"http://localhost/", "http://127.0.0.1:28380/", "http://10.0.0.8/", "http://192.168.1.2/", "https://A.corp.example/", "https://git.example/", "http://nas/"} {
		if got := via(t, p, u); got != "" {
			t.Errorf("%s 在例外列表里，应该直接连，实际走 %q", u, got)
		}
	}
	if !slices.Equal(p.Bypass, []string{"localhost", "127.*", "10.*", "192.168.*", "*.corp.example", "https://git.example:8443", "<local>"}) {
		t.Errorf("例外列表拆得不对：%q", p.Bypass)
	}
}
