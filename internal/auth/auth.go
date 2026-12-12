// Package auth 提供 TURN 临时凭证（coturn REST API 风格）、访问密钥校验与安全比较。
//
// 采用 HMAC-SHA1 共享密钥方案，与 coturn 的 use-auth-secret 兼容：
//
//	username   = <过期Unix秒>:<标识>
//	credential = base64(HMAC-SHA1(secret, username))
//
// 这样同一套配置既可跑内建 TURN，也可无缝切换为外部 coturn。
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TURNCredential 生成临时 TURN 用户名与密码。
func TURNCredential(secret, identity string, ttl time.Duration, now time.Time) (username, credential string) {
	if ttl <= 0 {
		ttl = time.Hour
	}
	expiry := now.Add(ttl).Unix()
	if strings.TrimSpace(identity) == "" {
		identity = "session"
	}
	username = fmt.Sprintf("%d:%s", expiry, identity)
	credential = hmacCredential(secret, username)
	return username, credential
}

func hmacCredential(secret, username string) string {
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write([]byte(username))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyTURNCredential 校验 TURN 凭证是否有效（用于内建 TURN 的 AuthHandler）。
func VerifyTURNCredential(secret, username, credential string, now time.Time) (bool, error) {
	parts := strings.SplitN(username, ":", 2)
	if len(parts) != 2 {
		return false, fmt.Errorf("malformed turn username")
	}
	expiry, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false, fmt.Errorf("malformed turn expiry: %w", err)
	}
	if now.Unix() > expiry {
		return false, ErrExpired
	}
	expected := hmacCredential(secret, username)
	return ConstantTimeEqual(expected, credential), nil
}

// ErrExpired 表示 TURN 凭证已过期。
var ErrExpired = fmt.Errorf("turn credential expired")

// ConstantTimeEqual 常量时间字符串比较（用于密钥 / 验证码）。
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// VerifyAccessKey 校验服务器访问密钥；allowOpen 为 true 或密钥为空时直接放行。
func VerifyAccessKey(configured, provided string, allowOpen bool) bool {
	if allowOpen || configured == "" {
		return true
	}
	return ConstantTimeEqual(configured, provided)
}

// RandomToken 生成 n 字节随机 token 的 base64url 编码（用于会话 ID / 请求 ID）。
func RandomToken(n int) string {
	if n <= 0 {
		n = 16
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// 极端情况退化：用时间戳填充，仍保证非空唯一性。
		for i := range b {
			b[i] = byte(time.Now().UnixNano() >> (i % 8))
		}
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// RandomHex 生成 n 位十六进制随机串。
func RandomHex(n int) string {
	if n <= 0 {
		n = 16
	}
	b := make([]byte, (n+1)/2)
	if _, err := rand.Read(b); err != nil {
		for i := range b {
			b[i] = byte(time.Now().UnixNano() >> (i % 8))
		}
	}
	s := fmt.Sprintf("%x", b)
	if len(s) > n {
		s = s[:n]
	}
	return s
}
