// Package web：内嵌前端（同一份构建产物供双平台使用，SRS G.5）。
package web

import (
	"embed"
	"io/fs"
)

//go:embed index.html style.css app.js editor.js layouts
var files embed.FS

func FS() fs.FS { return files }
