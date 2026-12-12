// Package identity 生成稳定的设备识别码与验证码，并识别设备类型。
package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// 验证码字符集：去掉 0/O/1/I/L 等易混淆字符。
const passwordAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// DeviceID 生成 9 位设备识别码（首位 1-9），基于本机稳定硬件标识 + 可选盐值。
// 同一台机器重启、升级、重装软件后识别码保持不变；salt 可用于区分多实例。
func DeviceID(salt string) string {
	seed := machineID()
	if seed == "" {
		if h, err := os.Hostname(); err == nil {
			seed = h
		} else {
			seed = "linkremote-fallback"
		}
	}
	h := sha256.Sum256([]byte("linkremote-device-id:" + salt + ":" + seed))
	n := binary.BigEndian.Uint64(h[:8])
	digits := fmt.Sprintf("%09d", n%1_000_000_000)
	// 首位改为 1-9，避免出现前导零导致 UI 显示位数变化。
	first := byte('1' + (n % 9))
	return string(first) + digits[1:]
}

// Password 生成指定长度的验证码（默认 6 位）。
func Password(length int) string {
	if length <= 0 {
		length = 6
	}
	var b strings.Builder
	b.Grow(length)
	buf := make([]byte, 1)
	for b.Len() < length {
		if _, err := rand.Read(buf); err != nil {
			// crypto/rand 失败时退化为时间随机，保证仍可生成验证码。
			buf[0] = byte(os.Getpid() + b.Len()*7)
		}
		idx := int(buf[0]) % len(passwordAlphabet)
		b.WriteByte(passwordAlphabet[idx])
	}
	return b.String()
}

// HostName 返回可展示的设备名（去主机名后缀、限制长度）。
func HostName() string {
	h, err := os.Hostname()
	if err != nil || strings.TrimSpace(h) == "" {
		return "这台电脑"
	}
	h = strings.TrimSpace(h)
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	if len([]rune(h)) > 32 {
		h = string([]rune(h)[:32])
	}
	return h
}

// OSName 返回展示用操作系统名。
func OSName() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	default:
		return runtime.GOOS
	}
}

// Platform 返回信令中的平台标识。
func Platform() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "macos"
	case "linux":
		return "linux"
	default:
		return runtime.GOOS
	}
}
