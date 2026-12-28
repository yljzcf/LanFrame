package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework Network
#import <Foundation/Foundation.h>
#import <Network/Network.h>

// localNetwork 建一个到 host 的 UDP 连接（不发任何数据），看系统让不让：1 可以，2 用户没允许，0 不知道。
// 系统只有在这里才明说原因是"本地网络"没允许；还没问过用户时，这一步会让系统弹出询问。
static int localNetwork(const char *host, int waitMs) {
	@autoreleasepool {
		nw_endpoint_t to = nw_endpoint_create_host(host, "9");
		nw_parameters_t params = nw_parameters_create_secure_udp(NW_PARAMETERS_DISABLE_PROTOCOL, NW_PARAMETERS_DEFAULT_CONFIGURATION);
		nw_connection_t conn = nw_connection_create(to, params);
		dispatch_semaphore_t done = dispatch_semaphore_create(0);
		__block int state = 0;
		dispatch_queue_t queue = dispatch_queue_create("lanreview.localnetwork", DISPATCH_QUEUE_SERIAL);
		nw_connection_set_queue(conn, queue);
		nw_connection_set_state_changed_handler(conn, ^(nw_connection_state_t s, nw_error_t err) {
			if (s == nw_connection_state_ready) {
				state = 1;
				dispatch_semaphore_signal(done);
			} else if (s == nw_connection_state_waiting) {
				nw_path_t path = nw_connection_copy_current_path(conn);
				if (path && nw_path_get_unsatisfied_reason(path) == nw_path_unsatisfied_reason_local_network_denied) state = 2;
			} else if (s == nw_connection_state_failed) {
				dispatch_semaphore_signal(done);
			}
		});
		nw_connection_start(conn);
		dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, (int64_t)waitMs * NSEC_PER_MSEC));
		__block int out = 0;
		dispatch_sync(queue, ^{ out = state; });
		nw_connection_set_state_changed_handler(conn, nil);
		nw_connection_cancel(conn);
		return out;
	}
}
*/
import "C"

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

// PermKinds 是这个系统上要用户允许的权限，按询问的先后排。
var PermKinds = []string{PermFolder, PermFirewall, PermNetwork}

// LocalNetwork 看程序能不能连局域网里的 host。没允许、还没回答询问都是 PermDenied，最多等 wait。
func LocalNetwork(host string, wait time.Duration) PermState {
	h := C.CString(host)
	defer C.free(unsafe.Pointer(h))
	switch C.localNetwork(h, C.int(wait.Milliseconds())) {
	case 1:
		return PermOK
	case 2:
		return PermDenied
	}
	return PermUnknown
}

const firewallTool = "/usr/libexec/ApplicationFirewall/socketfilterfw"

// Firewall 看系统防火墙让不让同事连进来。
func Firewall() PermState {
	out, err := exec.Command(firewallTool, "--getglobalstate").Output()
	switch {
	case err != nil:
		return PermUnknown
	case strings.Contains(string(out), "State = 0"):
		return PermOK
	case strings.Contains(string(out), "State = 2"): // 阻止所有传入连接
		return PermDenied
	}
	exe, err := os.Executable()
	if err != nil {
		return PermUnknown
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if app, ok := strings.CutSuffix(filepath.Dir(exe), ".app/Contents/MacOS"); ok {
		exe = app + ".app"
	}
	if out, err = exec.Command(firewallTool, "--listapps").Output(); err != nil {
		return PermUnknown
	}
	return macFirewallApp(string(out), exe)
}

// OpenPermSettings 打开系统设置里对应的那一页。
func OpenPermSettings(kind string) error {
	url := map[string]string{
		PermFolder:   "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_FilesAndFolders",
		PermNetwork:  "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_LocalNetwork",
		PermFirewall: "x-apple.systempreferences:com.apple.Network-Settings.extension?Firewall",
		PermNotify:   "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=" + launchAgentLabel, // 和 .app 的标识一样
	}[kind]
	if url == "" {
		return errors.New("没有这一项设置")
	}
	return exec.Command("open", url).Run()
}
