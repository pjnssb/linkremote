//go:build windows

package hostagent

import (
	"os/exec"
	"syscall"
)

// setNoWindow 让 ffmpeg 子进程不弹出控制台窗口。
func setNoWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
