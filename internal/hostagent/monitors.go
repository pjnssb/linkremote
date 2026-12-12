package hostagent

import "linkremote/internal/protocol"

// ListMonitors 返回当前显示器列表（虚拟桌面绝对坐标）。
func ListMonitors() []protocol.MonitorInfo {
	mons := listMonitors()
	if len(mons) == 0 {
		mons = []protocol.MonitorInfo{{Index: 0, Name: "Display", X: 0, Y: 0, W: 1920, H: 1080, Primary: true, Scale: 100}}
	}
	for i := range mons {
		mons[i].Index = i
	}
	return mons
}

// VirtualBounds 返回所有显示器在虚拟桌面坐标系中的外接矩形。
// 远程输入使用该矩形做绝对坐标归一化（多屏、负坐标都适用）。
func VirtualBounds(mons []protocol.MonitorInfo) (x, y, w, h int) {
	if len(mons) == 0 {
		return 0, 0, 1, 1
	}
	minX, minY := mons[0].X, mons[0].Y
	maxX, maxY := mons[0].X+mons[0].W, mons[0].Y+mons[0].H
	for _, m := range mons[1:] {
		if m.X < minX {
			minX = m.X
		}
		if m.Y < minY {
			minY = m.Y
		}
		if m.X+m.W > maxX {
			maxX = m.X + m.W
		}
		if m.Y+m.H > maxY {
			maxY = m.Y + m.H
		}
	}
	return minX, minY, maxX - minX, maxY - minY
}
