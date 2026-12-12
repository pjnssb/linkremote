// Package web 内嵌控制端 / 被控端 UI 静态资源。
package web

import (
	"embed"
	"io/fs"
)

//go:embed index.html host.html assets
var assets embed.FS

// FS 返回以站点根目录为根的只读文件系统（index.html、host.html、assets/*）。
func FS() fs.FS {
	sub, err := fs.Sub(assets, ".")
	if err != nil {
		return assets
	}
	return sub
}

// ReadFile 读取内嵌文件内容。
func ReadFile(name string) ([]byte, error) {
	return assets.ReadFile(name)
}
