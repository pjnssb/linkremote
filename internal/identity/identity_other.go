//go:build !windows

package identity

import (
	"os"
	"strings"
)

// machineID 在非 Windows 平台读取 /etc/machine-id 或 /var/lib/dbus/machine-id。
func machineID() string {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		b, err := os.ReadFile(p)
		if err == nil {
			if v := strings.TrimSpace(string(b)); v != "" {
				return v
			}
		}
	}
	return ""
}
