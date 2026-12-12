//go:build windows

package hostagent

import (
	"strings"
	"unicode/utf16"
	"unsafe"
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0042
	gmemZeroInit  = 0x0040
)

// GetText 读取本机剪贴板文本（失败返回空字符串）。
//
// 实现细节：GlobalLock 返回的是 uintptr 地址，不直接转换成 unsafe.Pointer
// （避免 go vet 的 unsafeptr 误用提示），而是用 lstrcpyW 把 UTF-16 数据复制到 Go 切片。
func (w *ClipboardWatcher) GetText() string {
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()
	ok, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText)
	if ok == 0 {
		return ""
	}
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	size, _, _ := procGlobalSize.Call(h)
	if size == 0 || size > 4*1024*1024 {
		return ""
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(h)
	units := make([]uint16, size/2+1)
	_, _, _ = procLstrcpyW.Call(uintptr(unsafe.Pointer(&units[0])), p)
	var b strings.Builder
	b.Grow(len(units))
	for _, ch := range units {
		if ch == 0 {
			break
		}
		b.WriteString(string(utf16.Decode([]uint16{ch})))
	}
	return b.String()
}

// SetText 写入本机剪贴板文本。
func (w *ClipboardWatcher) SetText(text string) bool {
	if text == "" {
		return false
	}
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return false
	}
	defer procCloseClipboard.Call()
	_, _, _ = procEmptyClipboard.Call()

	units := utf16.Encode([]rune(strings.ReplaceAll(text, "\r\n", "\n")))
	units = append(units, 0)
	size := uintptr(len(units)) * 2
	h, _, _ := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, size)
	if h == 0 {
		return false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return false
	}
	_, _, _ = procLstrcpyW.Call(p, uintptr(unsafe.Pointer(&units[0])))
	procGlobalUnlock.Call(h)
	if ok, _, _ := procSetClipboardData.Call(cfUnicodeText, h); ok == 0 {
		procGlobalFree.Call(h)
		return false
	}
	return true
}
