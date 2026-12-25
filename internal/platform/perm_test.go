package platform

import "testing"

func TestMacFirewallApp(t *testing.T) {
	out := "Total number of apps = 3 \n1 : /Applications/甲.app \n             (Allow incoming connections)\n" +
		"2 : /Applications/乙.app \n             (Block incoming connections)\n3 : /Applications/甲 副本.app \n             (Block incoming connections)\n"
	for app, want := range map[string]PermState{
		"/Applications/甲.app": PermOK, "/Applications/乙.app": PermDenied, "/Applications/丙.app": PermUnknown, "/Applications/甲": PermUnknown,
	} {
		if got := macFirewallApp(out, app); got != want {
			t.Errorf("%s：得到 %s，应该是 %s", app, got, want)
		}
	}
}

func TestWinFirewallRules(t *testing.T) {
	const exe = `C:\Users\张三\审片\lan-video-review.exe`
	rule := func(action, active, dir, app string) string {
		return "v2.30|Action=" + action + "|Active=" + active + "|Dir=" + dir + "|Protocol=6|Profile=Private|App=" + app + "|Name=x|"
	}
	allow, block := rule("Allow", "TRUE", "In", exe), rule("Block", "TRUE", "In", `c:\users\张三\审片\LAN-video-review.exe`)
	for name, c := range map[string]struct {
		rules []string
		want  PermState
	}{
		"没有规则":     {nil, PermUnknown},
		"别的程序":     {[]string{rule("Block", "TRUE", "In", `C:\x.exe`)}, PermUnknown},
		"允许":       {[]string{allow}, PermOK},
		"阻止，大小写不同": {[]string{block}, PermDenied},
		"有允许也有阻止":  {[]string{block, allow}, PermOK},
		"停用的、出站的":  {[]string{rule("Allow", "FALSE", "In", exe), rule("Allow", "TRUE", "Out", exe)}, PermUnknown},
	} {
		if got := winFirewallRules(c.rules, exe); got != c.want {
			t.Errorf("%s：得到 %s，应该是 %s", name, got, c.want)
		}
	}
}
