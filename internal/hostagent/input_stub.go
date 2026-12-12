//go:build !windows

package hostagent

// 非 Windows 平台暂不注入输入（可作为后续 X11/Wayland/macOS 实现占位）。

// MouseMove 非 Windows 平台空实现。
func (i *InputController) MouseMove(nx, ny float64) {}

// MouseButton 非 Windows 平台空实现。
func (i *InputController) MouseButton(button int, down bool) {}

// Wheel 非 Windows 平台空实现。
func (i *InputController) Wheel(deltaY, deltaX int) {}

// Key 非 Windows 平台空实现。
func (i *InputController) Key(code string, down bool) {}

// Text 非 Windows 平台空实现。
func (i *InputController) Text(text string) {}
