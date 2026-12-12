package hostagent

import (
	"sync"

	"linkremote/internal/protocol"
)

// InputController 把归一化输入事件转换为系统级输入注入。
//
// 鼠标坐标使用“所选中显示器内部的归一化坐标 (0..1)”，再映射到 Windows 虚拟桌面绝对坐标，
// 因此多显示器、负坐标、不同 DPI 都正确。
type InputController struct {
	mu  sync.Mutex
	mon protocol.MonitorInfo
	vx  int
	vy  int
	vw  int
	vh  int
}

// NewInputController 创建输入控制器。
func NewInputController() *InputController {
	return &InputController{vw: 1, vh: 1}
}

// SetMonitor 更新当前显示器与虚拟桌面范围。
func (i *InputController) SetMonitor(mon protocol.MonitorInfo, vx, vy, vw, vh int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.mon = mon
	i.vx, i.vy, i.vw, i.vh = vx, vy, vw, vh
	if i.vw <= 0 {
		i.vw = 1
	}
	if i.vh <= 0 {
		i.vh = 1
	}
}

// monitor 返回当前显示器快照。
func (i *InputController) monitor() protocol.MonitorInfo {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.mon
}

// absPoint 把显示器内归一化坐标换算为虚拟桌面绝对像素坐标。
func (i *InputController) absPoint(nx, ny float64) (int, int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if nx < 0 {
		nx = 0
	}
	if nx > 1 {
		nx = 1
	}
	if ny < 0 {
		ny = 0
	}
	if ny > 1 {
		ny = 1
	}
	x := i.mon.X + int(float64(i.mon.W-1)*nx)
	y := i.mon.Y + int(float64(i.mon.H-1)*ny)
	return x, y
}

// virtualBox 返回虚拟桌面信息（供绝对坐标换算）。
func (i *InputController) virtualBox() (vx, vy, vw, vh int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.vx, i.vy, i.vw, i.vh
}
