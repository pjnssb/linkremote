//go:build windows

package hostagent

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32DLL   = windows.NewLazySystemDLL("user32.dll")
	kernel32DLL = windows.NewLazySystemDLL("kernel32.dll")

	procEnumDisplayMonitors = user32DLL.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32DLL.NewProc("GetMonitorInfoW")
	procSendInput           = user32DLL.NewProc("SendInput")

	procOpenClipboard              = user32DLL.NewProc("OpenClipboard")
	procCloseClipboard             = user32DLL.NewProc("CloseClipboard")
	procEmptyClipboard             = user32DLL.NewProc("EmptyClipboard")
	procGetClipboardData           = user32DLL.NewProc("GetClipboardData")
	procSetClipboardData           = user32DLL.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable = user32DLL.NewProc("IsClipboardFormatAvailable")

	procGlobalAlloc  = kernel32DLL.NewProc("GlobalAlloc")
	procGlobalLock   = kernel32DLL.NewProc("GlobalLock")
	procGlobalUnlock = kernel32DLL.NewProc("GlobalUnlock")
	procGlobalFree   = kernel32DLL.NewProc("GlobalFree")
	procGlobalSize   = kernel32DLL.NewProc("GlobalSize")
	procLstrcpyW     = kernel32DLL.NewProc("lstrcpyW")
)

// Windows INPUT 结构（64 位布局）：Type(4) + 对齐(4) + 联合体(32)。
type winMouseInput struct {
	Dx, Dy    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type winKeyInput struct {
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type winInput struct {
	Type uint32
	_    uint32
	Data [32]byte
}

func fillInputData(dst *winInput, src any) {
	var p unsafe.Pointer
	var n uintptr
	switch v := src.(type) {
	case winMouseInput:
		p = unsafe.Pointer(&v)
		n = unsafe.Sizeof(v)
	case winKeyInput:
		p = unsafe.Pointer(&v)
		n = unsafe.Sizeof(v)
	default:
		return
	}
	raw := unsafe.Slice((*byte)(p), n)
	copy(dst.Data[:], raw)
}
