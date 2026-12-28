package platform

import "testing"

// 只认平时放程序、放下载的地方。更新用的临时文件夹、开发时编译出来的、废纸篓里的都不算。
func TestMacLoose(t *testing.T) {
	const home = "/Users/x"
	for app, want := range map[string][2]bool{
		"/Applications/局域网审片.app":                                {true, true},
		"/Applications/局域网审片 2.app":                              {true, true},
		home + "/Applications/局域网审片.app":                         {true, true},
		home + "/Downloads/局域网审片.app":                            {false, true},
		home + "/Downloads/lan-video-review-0.8.1-mac/局域网审片.app": {false, true},
		home + "/Desktop/局域网审片.app":                              {false, true},
		home + "/Documents/局域网审片.app":                            {false, true},
		home + "/Desktop/PROJECT/dist/局域网审片.app":                 {false, false},
		home + "/Downloads2/局域网审片.app":                           {false, false},
		home + "/.Trash/局域网审片.app":                               {false, false},
		"/Applications/.lanreview-update/old.app":                {false, false},
		"/Volumes/硬盘/局域网审片.app":                                  {false, false},
		"/private/var/folders/x/AppTranslocation/A/d/局域网审片.app":  {false, false},
	} {
		if got := [2]bool{macInstalled(app, home), macLoose(app, home)}; got != want {
			t.Errorf("%s：%v，应该是 %v", app, got, want)
		}
	}
}

// 还没放进“应用程序”的，要先装进去；有意放在别处的不管。
func TestMacStray(t *testing.T) {
	const home = "/Users/x"
	for app, want := range map[string]bool{
		"/Applications/局域网审片.app":                               false,
		home + "/Applications/局域网审片.app":                        false,
		home + "/Downloads/lan-video-review-mac/局域网审片.app":      true,
		home + "/Desktop/局域网审片.app":                             true,
		home + "/Desktop/PROJECT/dist/局域网审片.app":                false,
		"/Volumes/硬盘/局域网审片.app":                                 false,
		"/private/var/folders/x/AppTranslocation/A/d/局域网审片.app": true,
	} {
		if got := macStray(app, home); got != want {
			t.Errorf("%s：%v，应该是 %v", app, got, want)
		}
	}
}
