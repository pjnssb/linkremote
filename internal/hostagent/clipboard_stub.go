//go:build !windows

package hostagent

// GetText 非 Windows 平台返回空字符串。
func (w *ClipboardWatcher) GetText() string { return "" }

// SetText 非 Windows 平台空实现。
func (w *ClipboardWatcher) SetText(text string) bool { return false }
