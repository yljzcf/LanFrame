package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// 同一个标识的几份 .app 都找得到，版本读得出来。用临时的标识登记，测完就取消。
func TestRegisteredApps(t *testing.T) {
	const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	const id = "local.lan-video-review.copiestest"
	cache, err := os.UserCacheDir() // 临时文件夹里的程序，系统不会列出来
	if err != nil {
		t.Skip(err)
	}
	root, err := os.MkdirTemp(cache, "lanframe-test-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	var want []string
	for _, ver := range []string{"0.8.0", "0.8.1"} {
		app := filepath.Join(root, ver, "审片 测试.app")
		if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(app, "Contents", "MacOS", "x"), []byte("#!/bin/sh\n"), 0o755)
		os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>
			<key>CFBundleIdentifier</key><string>`+id+`</string><key>CFBundleExecutable</key><string>x</string>
			<key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>`+ver+`</string></dict></plist>`), 0o644)
		if got, err := appVersion(app); err != nil || got != ver {
			t.Errorf("版本 %q %v，应该是 %s", got, err, ver)
		}
		if out, err := exec.Command(lsregister, "-f", app).CombinedOutput(); err != nil {
			t.Skipf("这台电脑上登记不了：%v %s", err, out)
		}
		t.Cleanup(func() { exec.Command(lsregister, "-u", app).Run() })
		want = append(want, app)
	}
	got := registeredApps(id)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("找到的是 %q，应该是 %q", got, want)
	}
	if got := registeredApps("local.lan-video-review.nothing"); len(got) != 0 {
		t.Errorf("没有的标识：%q", got)
	}
}
