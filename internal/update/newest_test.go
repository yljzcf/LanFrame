package update

import "testing"

func TestNewest(t *testing.T) {
	entry := func(tag string) string {
		return `<entry><id>tag:github.com,2008:Repository/1/` + tag + `</id><title>` + tag + `</title><content type="html">&lt;a href="x/v9.9.9"&gt;</content></entry>`
	}
	feed := func(s string) string {
		return `<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"><id>tag:github.com,2008:x/releases</id>` + s + `</feed>`
	}
	for in, want := range map[string]string{
		feed(entry("v0.8.9") + entry("v0.8.10") + entry("乱写") + entry("v0.8.8")): "0.8.10",
		feed(""): "", "<html>出错了": "", "": "",
	} {
		if got := Newest([]byte(in)); got != want {
			t.Errorf("%s：%q，应该是 %q", in, got, want)
		}
	}
}
