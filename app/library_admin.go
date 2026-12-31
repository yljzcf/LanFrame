package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"lanreview/internal/library"
	"lanreview/internal/platform"
	"lanreview/internal/store"
)

// 资产库的管理员功能：操作记录、存储空间、群通知，和管理员身份的恢复文件。
//
//	GET  /api/library/log         操作记录，从新到旧，只给管理员
//	GET  /api/library/storage     「资产库」文件夹占多少空间
//	GET  /api/library/notify      群通知设好了没有
//	POST /api/library/notify      {url} 设置，{test:true} 发一条试试
//	POST /api/library/key/export  {dir} 把恢复文件存到 dir
//	POST /api/library/key/import  {secret} 用恢复文件把这台电脑变成管理员，重新打开程序后生效

const (
	logLimit   = 1000
	keyPrefix  = "MOREnMO 资产库管理员恢复文件"
	toldName   = "群通知.json"
	oldLogName = "以前的操作记录.json"
)

// adminBody 是管理员那几个接口的请求。
type adminBody struct {
	URL    string `json:"url"`
	Dir    string `json:"dir"`
	Secret string `json:"secret"`
	Test   bool   `json:"test"`
}

type logView struct {
	library.Entry
	Code string `json:"code"`
}

func (a *App) libraryLog() []logView {
	out := []logView{}
	lib, _ := a.lib.now()
	if lib == nil {
		return out
	}
	list := lib.State().Log
	for _, e := range slices.Backward(list[max(0, len(list)-logLimit):]) {
		out = append(out, logView{e, store.DeviceCode(e.Author)})
	}
	// 合并以前的资产库留下的，排在最后
	var old []logView
	if _, files := a.lib.now(); files != nil {
		store.LoadJSON(filepath.Join(library.MetaDir(files.Root()), oldLogName), &old)
	}
	return append(out, old...)
}

type storagePart struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Count int    `json:"count"`
}

type storageView struct {
	Dir   string        `json:"dir"`
	Free  uint64        `json:"free"`
	Total int64         `json:"total"`
	Parts []storagePart `json:"parts"`
}

func (a *App) libraryStorage() (*storageView, error) {
	_, files := a.lib.now()
	if files == nil {
		return nil, errNoLibrary
	}
	root := files.Root()
	v := &storageView{Dir: root}
	saved, n := folderSize(filepath.Join(root, library.SavedDir))
	review, rn := folderSize(filepath.Join(root, library.ReviewDir))
	meta, mn := folderSize(library.MetaDir(root))
	v.Parts = []storagePart{
		{"资产保存", saved, n},
		{"内部审片", review, rn}, {"资料和小图", meta, mn},
	}
	for _, p := range v.Parts {
		v.Total += p.Bytes
	}
	v.Free, _ = freeSpace(root)
	return v, nil
}

// ---- 群通知 ----

// 用 Lark 群的自定义机器人发通知，只有管理员的电脑发，免得每台电脑都发一遍。它没开时，等打开后再发。
// 只发送，不读取任何消息。地址相当于密码，不显示、不写进日志。

var reWebhook = regexp.MustCompile(`^https://open\.(larksuite\.com|feishu\.cn)/open-apis/bot/v2/hook/[\w-]+$`)

// 通知过的记录编号存在「资产库」里，免得重启以后又发一遍。按编号记，不按时间：离线的人删除的，要等他上线才同步过来。
func (a *App) tellGroup(s *library.State) {
	hook := a.config().Webhook
	_, files := a.lib.now()
	if hook == "" || files == nil || !a.isLibraryAdmin() {
		return
	}
	path := filepath.Join(library.MetaDir(files.Root()), toldName)
	var told []string
	err := store.LoadJSON(path, &told)
	first := errors.Is(err, fs.ErrNotExist)
	if err != nil && !first && !errors.Is(err, store.ErrDamaged) {
		return
	}
	n := len(told)
	for _, m := range s.Drops {
		if slices.Contains(told, m.ID) {
			continue
		}
		if !first && m.By != a.me().ID { // 开始通知以前的不补发，自己删除的不用告诉自己
			title, lines := dropText(s, m)
			if err := postGroup(hook, title, lines); err != nil {
				log.Printf("群通知没有发出，稍后再试：%v", err)
				break
			}
		}
		told = append(told, m.ID)
	}
	if first || len(told) != n {
		if err := store.SaveJSON(path, append([]string{}, told...)); err != nil {
			log.Printf("没有记下通知过哪些：%v", err)
		}
	}
}

func dropText(s *library.State, m library.Removed) (title string, lines []string) {
	title, kind, asset := "有资产被删除", "资产", m.Target
	if l := s.Looks[m.Target]; l != nil {
		kind, asset = s.Assets[l.Asset].Part(), l.Asset
		title = "有" + kind + "被删除"
	}
	lines = []string{fmt.Sprintf("%s 从资产库里删除了%s「%s」", m.ByName, kind, m.Name)}
	if projects := usedBy(s, asset); len(projects) > 0 {
		lines = append(lines, "在用这项资产的项目："+strings.Join(projects, "、"))
	}
	return title, append(lines, "管理员的电脑上还留着一份，请到资产库的「通知」里选清理还是保留。")
}

func usedBy(s *library.State, asset string) (out []string) {
	for _, assets := range s.Picked(func(*library.Pick) bool { return true }) {
		if name, ok := assets[asset]; ok {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

var postGroup = func(hook, title string, lines []string) error {
	plain := func(s string) map[string]string { return map[string]string{"tag": "plain_text", "content": s} } // 纯文本，用户填的内容不会变成链接或 @ 人
	body, err := json.Marshal(map[string]any{"msg_type": "interactive", "card": map[string]any{
		"header":   map[string]any{"template": "orange", "title": plain("资产库：" + title)}, // 机器人设了关键词时填“资产库”就行
		"elements": []any{map[string]any{"tag": "div", "text": plain(strings.Join(lines, "\n"))}},
	}})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return errors.New("群机器人的地址不对")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil { // 系统的错误里带着地址，不能照抄
		var u *url.Error
		if errors.As(err, &u) && u.Timeout() {
			return errors.New("连接 Lark 超时，请检查网络后再试")
		}
		return errors.New("连不上 Lark，请检查网络后再试")
	}
	defer resp.Body.Close()
	var got struct {
		Code       *int `json:"code"`
		StatusCode *int `json:"StatusCode"`
	}
	json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<16)).Decode(&got)
	code := resp.StatusCode
	switch {
	case got.Code != nil:
		code = *got.Code
	case got.StatusCode != nil:
		code = *got.StatusCode
	case code == http.StatusOK:
		code = 0
	}
	switch code {
	case 0:
		return nil
	case 19001:
		return errors.New("群机器人的地址无效，可能已被移除。请在群里重新添加，再填一次新的地址")
	case 19024:
		return errors.New("群机器人设置了关键词，请把「资产库」加进关键词")
	case 19022:
		return errors.New("群机器人限制了 IP，请把办公室的公网 IP 加进白名单，或取消这项限制")
	case 19021:
		return errors.New("群机器人开启了签名校验，请在群设置里关闭它")
	}
	return fmt.Errorf("Lark 群没有收到消息（%d），请稍后再试", code)
}

func (a *App) setWebhook(hook string) error {
	hook = strings.TrimSpace(hook)
	if hook != "" && !reWebhook.MatchString(hook) {
		return errors.New("地址不对。请在群的 设置 > 机器人 里添加「自定义机器人」，复制它的 Webhook 地址")
	}
	return a.editConfig(func(c *Config) { c.Webhook = hook })
}

// ---- 管理员恢复文件 ----

// 管理员的身份就是这台电脑的密钥，电脑坏了就没了。导出的文件里是密钥原文，要用户自己收好。
func (a *App) exportKey(dir string) (string, error) {
	path := filepath.Join(dir, "MOREnMO管理员恢复文件_"+time.Now().Format("20060102")+".txt")
	text := keyPrefix + "\r\n拿到这个文件的人就能成为管理员，请存在别人拿不到的地方，不要发到群里。\r\n" +
		"用法：在新电脑上装好程序，在资产库点右上角的“设置”，选「恢复管理员身份」，再选这个文件。\r\n\r\n密钥：" + a.me().Secret() + "\r\n"
	return path, store.WriteFileAtomic(path, []byte(text))
}

func (a *App) importKey(text string) error {
	_, secret, ok := strings.Cut(text, "密钥：")
	if !ok || !strings.HasPrefix(strings.TrimPrefix(text, "\ufeff"), keyPrefix) {
		return errors.New("这不是管理员恢复文件")
	}
	id, err := store.IdentityFromSecret(secret)
	if err != nil {
		return err
	}
	if id.ID != libraryAdmin {
		return errors.New("这个恢复文件不是现在这位管理员的")
	}
	if id.ID == a.me().ID {
		return errors.New("这台电脑已经是管理员了")
	}
	return store.ReplaceIdentity(a.dataDir, id)
}

func (a *App) libraryAdminAPI(api *http.ServeMux, post func(string, func(*http.Request, *bytes.Reader) (any, error))) {
	api.HandleFunc("GET /api/library/log", func(w http.ResponseWriter, r *http.Request) {
		if !a.isLibraryAdmin() {
			httpErr(w, errAdmin, http.StatusForbidden)
			return
		}
		writeJSON(w, a.libraryLog())
	})
	api.HandleFunc("GET /api/library/devices", a.apiDevices)
	api.HandleFunc("GET /api/library/storage", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.libraryStorage()
		if err != nil {
			httpErr(w, err, http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("GET /api/library/notify", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]bool{"on": a.config().Webhook != ""})
	})
	admin := func(path string, h func(b adminBody) (any, error)) {
		post(path, func(_ *http.Request, body *bytes.Reader) (any, error) {
			b, err := decode[adminBody](body)
			if err != nil {
				return nil, err
			}
			if path != "key/import" && !a.isLibraryAdmin() {
				return nil, errAdmin
			}
			return h(b)
		})
	}
	admin("notify", func(b adminBody) (any, error) {
		if !b.Test {
			return nil, a.setWebhook(b.URL)
		}
		if a.config().Webhook == "" {
			return nil, errors.New("还没有填群机器人的地址")
		}
		return nil, postGroup(a.config().Webhook, "通知测试", []string{"收到这条消息，说明清理资产时会通知到这个群。"})
	})
	admin("key/export", func(b adminBody) (any, error) {
		path, err := a.exportKey(b.Dir)
		if err != nil {
			return nil, err
		}
		platform.Reveal(path)
		return map[string]string{"path": path}, nil
	})
	admin("key/import", func(b adminBody) (any, error) { return nil, a.importKey(b.Secret) })
}
