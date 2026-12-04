package webui

import (
	"embed"
	"io/fs"
)

// embeddedAssets 将前端 HTML、CSS 与 JS 资源静态编译内嵌到二进制文件中。
//
//go:embed assets/*
var embeddedAssets embed.FS

// assetsFS 返回以 assets 目录为根的只读文件系统。
// 返回：用于静态资源服务的 fs.FS 接口与可能发生的错误。
func assetsFS() (fs.FS, error) {
	return fs.Sub(embeddedAssets, "assets")
}
