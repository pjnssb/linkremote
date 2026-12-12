//go:build windows

package identity

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// machineID 读取 HKLMSOFTWAREMicrosoftCryptographyMachineGuid，作为稳定的本机指纹。
// 读不到时退回主机名（由调用方处理）。
func machineID() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue("MachineGuid")
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(v))
}
