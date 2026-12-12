//go:build !windows

package hostagent

import "linkremote/internal/protocol"

// listMonitors 在非 Windows 平台返回一个默认显示器。
// Linux 可扩展 xrandr/DRM 查询，macOS 可扩展 CGDisplay 查询。
func listMonitors() []protocol.MonitorInfo {
	return []protocol.MonitorInfo{{Index: 0, Name: "Display", X: 0, Y: 0, W: 1920, H: 1080, Primary: true, Scale: 100}}
}
