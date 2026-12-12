//go:build windows

package hostagent

import (
	"strings"
	"unicode/utf16"
	"unsafe"
)

// Windows SendInput 常量。
const (
	mouseMoveFlag    = 0x0001
	mouseLeftDown    = 0x0002
	mouseLeftUp      = 0x0004
	mouseRightDown   = 0x0008
	mouseRightUp     = 0x0010
	mouseMiddleDown  = 0x0020
	mouseMiddleUp    = 0x0040
	mouseXDown       = 0x0080
	mouseXUp         = 0x0100
	mouseWheelFlag   = 0x0800
	mouseHWheelFlag  = 0x1000
	mouseAbsolute    = 0x8000
	mouseVirtualDesk = 0x4000

	keyExtended = 0x0001
	keyKeyUp    = 0x0002
	keyScanCode = 0x0008
	keyUnicode  = 0x0004
)

// keyDef 描述浏览器 KeyboardEvent.code 到 Windows 扫描码/扩展键的映射。
// 使用扫描码而非虚拟键，可绕开输入法/键盘布局差异，游戏兼容性更好。
type keyDef struct {
	scan     uint16
	extended bool
}

var keyCodeMap = map[string]keyDef{
	"Escape": {0x01, false}, "Digit1": {0x02, false}, "Digit2": {0x03, false},
	"Digit3": {0x04, false}, "Digit4": {0x05, false}, "Digit5": {0x06, false},
	"Digit6": {0x07, false}, "Digit7": {0x08, false}, "Digit8": {0x09, false},
	"Digit9": {0x0A, false}, "Digit0": {0x0B, false}, "Minus": {0x0C, false},
	"Equal": {0x0D, false}, "Backspace": {0x0E, false}, "Tab": {0x0F, false},
	"KeyQ": {0x10, false}, "KeyW": {0x11, false}, "KeyE": {0x12, false},
	"KeyR": {0x13, false}, "KeyT": {0x14, false}, "KeyY": {0x15, false},
	"KeyU": {0x16, false}, "KeyI": {0x17, false}, "KeyO": {0x18, false},
	"KeyP": {0x19, false}, "BracketLeft": {0x1A, false}, "BracketRight": {0x1B, false},
	"Enter": {0x1C, false}, "ControlLeft": {0x1D, false}, "KeyA": {0x1E, false},
	"KeyS": {0x1F, false}, "KeyD": {0x20, false}, "KeyF": {0x21, false},
	"KeyG": {0x22, false}, "KeyH": {0x23, false}, "KeyJ": {0x24, false},
	"KeyK": {0x25, false}, "KeyL": {0x26, false}, "Semicolon": {0x27, false},
	"Quote": {0x28, false}, "Backquote": {0x29, false}, "ShiftLeft": {0x2A, false},
	"Backslash": {0x2B, false}, "KeyZ": {0x2C, false}, "KeyX": {0x2D, false},
	"KeyC": {0x2E, false}, "KeyV": {0x2F, false}, "KeyB": {0x30, false},
	"KeyN": {0x31, false}, "KeyM": {0x32, false}, "Comma": {0x33, false},
	"Period": {0x34, false}, "Slash": {0x35, false}, "ShiftRight": {0x36, false},
	"NumpadMultiply": {0x37, false}, "AltLeft": {0x38, false}, "Space": {0x39, false},
	"CapsLock": {0x3A, false}, "F1": {0x3B, false}, "F2": {0x3C, false},
	"F3": {0x3D, false}, "F4": {0x3E, false}, "F5": {0x3F, false},
	"F6": {0x40, false}, "F7": {0x41, false}, "F8": {0x42, false},
	"F9": {0x43, false}, "F10": {0x44, false}, "NumLock": {0x45, false},
	"ScrollLock": {0x46, false}, "Numpad7": {0x47, false}, "Numpad8": {0x48, false},
	"Numpad9": {0x49, false}, "NumpadSubtract": {0x4A, false}, "Numpad4": {0x4B, false},
	"Numpad5": {0x4C, false}, "Numpad6": {0x4D, false}, "NumpadAdd": {0x4E, false},
	"Numpad1": {0x4F, false}, "Numpad2": {0x50, false}, "Numpad3": {0x51, false},
	"Numpad0": {0x52, false}, "NumpadDecimal": {0x53, false}, "F11": {0x57, false},
	"F12": {0x58, false},
	// 扩展键（前缀 0xE0）。
	"ControlRight": {0x1D, true}, "NumpadDivide": {0x35, true}, "AltRight": {0x38, true},
	"PrintScreen": {0x37, true}, "Home": {0x47, true}, "Up": {0x48, true},
	"PageUp": {0x49, true}, "Left": {0x4B, true}, "Right": {0x4D, true},
	"End": {0x4F, true}, "Down": {0x50, true}, "PageDown": {0x51, true},
	"Insert": {0x52, true}, "Delete": {0x53, true}, "MetaLeft": {0x5B, true},
	"MetaRight": {0x5C, true}, "NumpadEnter": {0x1C, true}, "Pause": {0x45, true},
}

// MouseMove 移动鼠标（nx/ny 为当前显示器内归一化坐标）。
func (i *InputController) MouseMove(nx, ny float64) {
	x, y := i.absPoint(nx, ny)
	vx, vy, vw, vh := i.virtualBox()
	if vw <= 1 {
		vw = 2
	}
	if vh <= 1 {
		vh = 2
	}
	dx := int32((int64(x-vx) * 65535) / int64(vw-1))
	dy := int32((int64(y-vy) * 65535) / int64(vh-1))
	i.sendMouse(winMouseInput{Dx: dx, Dy: dy, Flags: mouseMoveFlag | mouseAbsolute | mouseVirtualDesk})
}

// MouseButton 按下/抬起鼠标键：0 左键、1 中键、2 右键、3 后退、4 前进。
func (i *InputController) MouseButton(button int, down bool) {
	var flags uint32
	var data uint32
	switch button {
	case 0:
		if down {
			flags = mouseLeftDown
		} else {
			flags = mouseLeftUp
		}
	case 1:
		if down {
			flags = mouseMiddleDown
		} else {
			flags = mouseMiddleUp
		}
	case 2:
		if down {
			flags = mouseRightDown
		} else {
			flags = mouseRightUp
		}
	case 3:
		data = 1
		if down {
			flags = mouseXDown
		} else {
			flags = mouseXUp
		}
	case 4:
		data = 2
		if down {
			flags = mouseXDown
		} else {
			flags = mouseXUp
		}
	default:
		return
	}
	i.sendMouse(winMouseInput{MouseData: data, Flags: flags})
}

// Wheel 滚轮：delta 为像素增量，正数向上；120 对应一格。
func (i *InputController) Wheel(deltaY, deltaX int) {
	if deltaY != 0 {
		i.sendMouse(winMouseInput{MouseData: uint32(int32(deltaY * 120 / 100)), Flags: mouseWheelFlag})
	}
	if deltaX != 0 {
		i.sendMouse(winMouseInput{MouseData: uint32(int32(deltaX * 120 / 100)), Flags: mouseHWheelFlag})
	}
}

// Key 按下/抬起键盘按键；code 为浏览器 KeyboardEvent.code。
func (i *InputController) Key(code string, down bool) {
	for _, def := range lookupKey(code) {
		in := winKeyInput{Scan: def.scan, Flags: keyScanCode}
		if def.extended {
			in.Flags |= keyExtended
		}
		if !down {
			in.Flags |= keyKeyUp
		}
		i.sendKey(in)
	}
}

// Text 以 Unicode 方式输入文本（可输入中文、emoji，不受键盘布局影响）。
func (i *InputController) Text(text string) {
	if text == "" {
		return
	}
	units := utf16.Encode([]rune(text))
	for _, u := range units {
		i.sendKey(winKeyInput{Scan: u, Flags: keyUnicode})
		i.sendKey(winKeyInput{Scan: u, Flags: keyUnicode | keyKeyUp})
	}
}

func (i *InputController) sendMouse(mi winMouseInput) {
	in := winInput{Type: 0}
	fillInputData(&in, mi)
	_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func (i *InputController) sendKey(ki winKeyInput) {
	in := winInput{Type: 1}
	fillInputData(&in, ki)
	_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

// lookupKey 支持带修饰组合的写法（例如 "Ctrl+Alt+Delete"）以及单键。
func lookupKey(code string) []keyDef {
	if strings.Contains(code, "+") {
		parts := strings.Split(code, "+")
		defs := make([]keyDef, 0, len(parts))
		for _, p := range parts {
			name := strings.TrimSpace(p)
			if d, ok := keyCodeMap[name]; ok {
				defs = append(defs, d)
			}
		}
		return defs
	}
	if d, ok := keyCodeMap[code]; ok {
		return []keyDef{d}
	}
	return nil
}
