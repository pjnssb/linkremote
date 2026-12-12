//go:build !windows

package hostagent

import "os/exec"

// setNoWindow 非 Windows 平台无操作。
func setNoWindow(cmd *exec.Cmd) {}
