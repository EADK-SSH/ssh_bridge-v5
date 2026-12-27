// Package web 内嵌 Web UI 静态资源（设计文档 §8、§3.7）。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var assets embed.FS

// Static 返回 static/ 子目录文件系统（index.html、app.css、app.js、favicon.svg）。
func Static() fs.FS {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

// ShellHTML 返回页面外壳模板（含 __TITLE__ / __PAGE__ 占位符）。
func ShellHTML() string {
	b, err := fs.ReadFile(assets, "static/index.html")
	if err != nil {
		return "<!doctype html><title>SSH Bridge</title>"
	}
	return string(b)
}
