//go:build windows

package hostagent

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"linkremote/internal/protocol"
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

// MONITORINFOEXW：cbSize 必须是结构大小，缺省会导致 GetMonitorInfoW 失败。
type winMonitorInfoEx struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	Flags     uint32
	Device    [32]uint16
}

const monitorInfoFlagPrimary = 0x00000001

func listMonitors() []protocol.MonitorInfo {
	var out []protocol.MonitorInfo
	idx := 0
	cb := windows.NewCallback(func(hMonitor syscall.Handle, hdc syscall.Handle, lprc *winRect, data uintptr) uintptr {
		var mi winMonitorInfoEx
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		r, _, _ := procGetMonitorInfoW.Call(uintptr(hMonitor), uintptr(unsafe.Pointer(&mi)))
		if r != 0 {
			w := int(mi.RcMonitor.Right - mi.RcMonitor.Left)
			h := int(mi.RcMonitor.Bottom - mi.RcMonitor.Top)
			out = append(out, protocol.MonitorInfo{
				Index:   idx,
				Name:    windows.UTF16ToString(mi.Device[:]),
				X:       int(mi.RcMonitor.Left),
				Y:       int(mi.RcMonitor.Top),
				W:       w,
				H:       h,
				Primary: mi.Flags&monitorInfoFlagPrimary != 0,
				Scale:   100,
			})
			idx++
		}
		return 1
	})
	_, _, _ = procEnumDisplayMonitors.Call(0, 0, cb, 0)
	return out
}
