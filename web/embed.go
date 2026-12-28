// Package web 是程序的网页，编译时嵌进程序里。测试（web.test.cjs）不带进去。
package web

import "embed"

//go:embed *.html *.js *.css
var FS embed.FS
