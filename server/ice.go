package server

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"net"
	"strconv"
	"strings"
	"time"

	"linkremote/internal/auth"
	"linkremote/internal/config"
	"linkremote/internal/protocol"
	"linkremote/internal/stunx"
)

// iceServersFor 为一次会话生成 ICE 服务器列表：
//   - STUN：优先被控端实测延迟最低的服务器，再补充服务器 / 内置列表；
//   - TURN：内建 TURN 的临时凭证（HMAC，带过期时间），对称 NAT 无法直连时中继；
//   - 额外 ICE：配置里手工添加的服务器。
func (s *Server) iceServersFor(device *hostConn, identity string) []protocol.ICEServer {
	out := make([]protocol.ICEServer, 0, 4)

	var stunURLs []string
	if device != nil && device.register.Network.PreferredStun != "" {
		stunURLs = append(stunURLs, device.register.Network.PreferredStun)
	}
	if top := stunx.Top(s.stun.Results(), s.cfg.ICE.Probe.TopN); len(top) > 0 {
		stunURLs = append(stunURLs, top...)
	}
	stunURLs = append(stunURLs, stunx.Merge(stunServersFromConfig(s.cfg))...)
	stunURLs = stunx.Merge(stunURLs)
	if len(stunURLs) > 8 {
		stunURLs = stunURLs[:8]
	}
	for _, u := range stunURLs {
		out = append(out, protocol.ICEServer{URLs: []string{u}})
	}

	if s.cfg.ICE.TURN.Enabled && s.turn != nil {
		if turnURLs, user, cred := s.turn.credentials(identity, s.cfg.ICE.TURN.TTLSeconds); len(turnURLs) > 0 {
			out = append(out, protocol.ICEServer{URLs: turnURLs, Username: user, Credential: cred})
		}
	}

	out = append(out, s.cfg.ICE.ExtraICEServers...)
	return out
}

// longTermTURNKey 计算 TURN 长期凭证 key（pion/turn AuthHandler 使用）：
//
//	password = base64(HMAC-SHA1(secret, username))    // coturn REST 风格
//	key      = MD5(username ":" realm ":" password)    // TURN 长期凭证机制
func longTermTURNKey(secret, realm, username string) ([]byte, bool) {
	if strings.TrimSpace(secret) == "" || strings.TrimSpace(username) == "" {
		return nil, false
	}
	parts := strings.SplitN(username, ":", 2)
	if len(parts) != 2 {
		return nil, false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return nil, false
	}
	mac := hmac.New(sha1.New, []byte(secret)) //nolint:gosec
	mac.Write([]byte(username))
	password := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	sum := md5.Sum([]byte(username + ":" + realm + ":" + password)) //nolint:gosec
	return sum[:], true
}

// buildTURNURLs 根据配置生成对外 TURN URL 列表。
func buildTURNURLs(cfg config.TURNConfig) []string {
	host := cfg.PublicHost
	if host == "" && len(cfg.ExternalIPs) > 0 {
		host = cfg.ExternalIPs[0]
	}
	if host == "" {
		if h, _, err := net.SplitHostPort(cfg.ListenUDP); err == nil && h != "0.0.0.0" && h != "::" {
			host = h
		}
	}
	if host == "" {
		return nil
	}
	var urls []string
	if port := portOf(cfg.ListenUDP, "3478"); port != "" {
		urls = append(urls, "turn:"+net.JoinHostPort(host, port)+"?transport=udp")
	}
	if port := portOf(cfg.ListenTCP, ""); port != "" {
		urls = append(urls, "turn:"+net.JoinHostPort(host, port)+"?transport=tcp")
	}
	if cfg.CertFile != "" && cfg.KeyFile != "" {
		if port := portOf(cfg.ListenTLS, "5349"); port != "" {
			urls = append(urls, "turns:"+net.JoinHostPort(host, port)+"?transport=tcp")
		}
	}
	return urls
}

func portOf(addr, fallback string) string {
	if addr == "" {
		return fallback
	}
	if _, port, err := net.SplitHostPort(addr); err == nil && port != "" {
		return port
	}
	return fallback
}

// credentials 生成一次会话的 TURN 临时凭证（由 turnRuntime 实现）。
func (t *turnRuntime) credentials(identity string, ttlSec int) ([]string, string, string) {
	if t == nil {
		return nil, "", ""
	}
	if ttlSec <= 0 {
		ttlSec = 3600
	}
	username, credential := auth.TURNCredential(t.secret, identity, time.Duration(ttlSec)*time.Second, time.Now())
	return t.urls, username, credential
}
