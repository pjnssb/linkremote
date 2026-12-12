// Package version 保存产品标识与构建信息。
package version

// 产品信息。品牌与图标使用原创素材，不包含任何第三方商标或图标文件。
const (
	// Name 产品名（可在 web/js/config.js 与 configs/*.json 中修改）。
	Name = "LinkRemote"
	// NameCN 中文名。
	NameCN = "互连远程"
	// Version 语义化版本号。
	Version = "1.0.1"
	// ProtocolVersion 与 protocol.Version 保持一致，用于握手兼容性检查。
	ProtocolVersion = 1
)

// BuildTime 由构建脚本通过 -ldflags 注入；源码构建时为空。
var BuildTime = ""

// Commit 由构建脚本通过 -ldflags 注入。
var Commit = ""
