package hostagent

// ClipboardWatcher 负责本机剪贴板读取与写入；会话轮询它并把文本同步给控制端。
type ClipboardWatcher struct {
	agent    *Agent
	onChange func(string)
	stop     chan struct{}
	last     string
}

func newClipboardWatcher(agent *Agent, onChange func(string)) *ClipboardWatcher {
	return &ClipboardWatcher{agent: agent, onChange: onChange}
}

// Start 保存停止信号；具体轮询由会话的 clipboardLoop 执行。
func (w *ClipboardWatcher) Start(stop chan struct{}) { w.stop = stop }

// Stop 停止剪贴板监视。
func (w *ClipboardWatcher) Stop() {}

// SetOnChange 设置回调（可选）。
func (w *ClipboardWatcher) SetOnChange(fn func(string)) { w.onChange = fn }
