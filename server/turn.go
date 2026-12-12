package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"

	"github.com/pion/logging"
	"github.com/pion/turn/v4"

	"linkremote/internal/auth"
	"linkremote/internal/config"
)

// turnRuntime 是内建 TURN 中继服务器（UDP + TCP，可选 TLS）。
type turnRuntime struct {
	secret string
	urls   []string
	srv    *turn.Server
	log    *slog.Logger
}

// startTURN 按配置启动内建 TURN。
func (s *Server) startTURN(ctx context.Context) error {
	cfg := s.cfg.ICE.TURN
	if !cfg.Enabled {
		return nil
	}
	secret := cfg.Secret
	if secret == "" {
		secret = auth.RandomHex(40)
		s.log.Warn("turn.secret 为空，已随机生成；重启后旧凭证全部失效（建议写入配置文件）")
	}

	relayIP := turnRelayIP(cfg)
	if relayIP == nil {
		s.log.Warn("无法确定 TURN 对外 IP：请在 ice.turn.publicHost 或 externalIps 配置公网地址，否则中继不可用")
	}

	authHandler := func(username, realm string, srcAddr net.Addr) ([]byte, bool) {
		key, ok := longTermTURNKey(secret, realm, username)
		if !ok {
			s.log.Warn("turn auth rejected", "username", username, "from", srcAddr.String())
		}
		return key, ok
	}

	srvCfg := turn.ServerConfig{
		Realm:         cfg.Realm,
		AuthHandler:   authHandler,
		LoggerFactory: logging.NewDefaultLoggerFactory(),
	}
	var packetCfgs []turn.PacketConnConfig
	if cfg.ListenUDP != "" {
		pc, err := net.ListenPacket("udp4", cfg.ListenUDP)
		if err != nil {
			return fmt.Errorf("turn udp listen %s: %w", cfg.ListenUDP, err)
		}
		packetCfgs = append(packetCfgs, turn.PacketConnConfig{
			PacketConn:            pc,
			RelayAddressGenerator: turnRelayGenerator(relayIP),
		})
	}
	var listenerCfgs []turn.ListenerConfig
	if cfg.ListenTCP != "" {
		ln, err := net.Listen("tcp", cfg.ListenTCP)
		if err != nil {
			return fmt.Errorf("turn tcp listen %s: %w", cfg.ListenTCP, err)
		}
		listenerCfgs = append(listenerCfgs, turn.ListenerConfig{
			Listener:              ln,
			RelayAddressGenerator: turnRelayGenerator(relayIP),
		})
	}
	if len(packetCfgs) == 0 && len(listenerCfgs) == 0 {
		return fmt.Errorf("turn enabled but no listen address configured")
	}
	srvCfg.PacketConnConfigs = packetCfgs
	srvCfg.ListenerConfigs = listenerCfgs

	srv, err := turn.NewServer(srvCfg)
	if err != nil {
		return fmt.Errorf("turn start: %w", err)
	}
	t := &turnRuntime{secret: secret, urls: buildTURNURLs(cfg), srv: srv, log: s.log}
	s.mu.Lock()
	s.turn = t
	s.mu.Unlock()
	s.log.Info("turn started", "udp", cfg.ListenUDP, "tcp", cfg.ListenTCP, "urls", t.urls, "relayIp", ipString(relayIP))
	return nil
}

// Close 停止 TURN 服务器。
func (t *turnRuntime) Close() {
	if t == nil || t.srv == nil {
		return
	}
	_ = t.srv.Close()
	t.log.Info("turn stopped")
}

// turnRelayIP 返回 TURN 中继对外通告的 IP：
// 优先 externalIps / publicHost（IP 字面量），否则退化为本机出站 IP（仅适合公网直连部署）。
func turnRelayIP(cfg config.TURNConfig) net.IP {
	for _, s := range cfg.ExternalIPs {
		if ip := net.ParseIP(s); ip != nil {
			return ip
		}
	}
	if ip := net.ParseIP(cfg.PublicHost); ip != nil {
		return ip
	}
	// 通过 UDP 连接外部地址取本机出站 IP（不会真正发包）。
	if conn, err := net.Dial("udp4", "8.8.8.8:80"); err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			return addr.IP
		}
	}
	return nil
}

func turnRelayGenerator(ip net.IP) turn.RelayAddressGenerator {
	if ip == nil {
		ip = net.IPv4zero
	}
	return &turn.RelayAddressGeneratorStatic{
		RelayAddress: ip,
		Address:      "0.0.0.0",
	}
}

func ipString(ip net.IP) string {
	if ip == nil {
		return ""
	}
	return ip.String()
}
