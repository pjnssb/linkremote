package hostagent

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"linkremote/internal/identity"
	"linkremote/internal/protocol"
	"linkremote/internal/version"
)

// signalClient 维护与自建服务器的 WebSocket 长连接：自动重连、注册设备、转发信令。
type signalClient struct {
	a    *Agent
	log  *slog.Logger
	url  string
	conn *websocket.Conn
	send chan []byte
	done chan struct{}

	mu        sync.RWMutex
	connected bool
	closeOnce sync.Once
}

func newSignalClient(a *Agent) *signalClient {
	return &signalClient{
		a:    a,
		log:  a.log.With("component", "signal"),
		url:  a.cfg.ServerURL,
		send: make(chan []byte, 128),
		done: make(chan struct{}),
	}
}

// Close 停止信令连接。
func (s *signalClient) Close() {
	s.closeOnce.Do(func() { close(s.done) })
	s.mu.Lock()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.mu.Unlock()
}

func (s *signalClient) run(ctx context.Context) {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		default:
		}
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, s.url, nil)
		if err != nil {
			s.log.Warn("连接服务器失败", "url", s.url, "error", err, "retryIn", backoff)
			if !sleep(ctx, backoff) {
				return
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		s.mu.Lock()
		s.conn = conn
		s.mu.Unlock()
		s.setConnected(true)
		conn.SetReadLimit(1 << 20)
		conn.SetPingHandler(func(appData string) error {
			_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
			return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(10*time.Second))
		})

		wctx, cancel := context.WithCancel(ctx)
		go s.writeLoop(wctx, conn)
		s.register()
		_ = s.readLoop(wctx, conn)
		cancel()
		_ = conn.Close()
		s.mu.Lock()
		s.conn = nil
		s.mu.Unlock()
		s.setConnected(false)
		s.a.setStatus("offline")
		s.a.broadcast("signal", map[string]any{"connected": false})
		if !sleep(ctx, backoff) {
			return
		}
	}
}

func (s *signalClient) readLoop(ctx context.Context, conn *websocket.Conn) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var env protocol.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			s.log.Warn("解析服务器消息失败", "error", err)
			continue
		}
		s.handle(env)
	}
}

func (s *signalClient) handle(env protocol.Envelope) {
	switch env.Type {
	case protocol.MsgWelcome:
		if welcome, err := protocol.DecodeData[protocol.Welcome](env); err == nil {
			if len(welcome.StunServers) > 0 {
				s.a.stun.SetServers(welcome.StunServers)
			}
			s.log.Info("已连接服务器", "server", welcome.ServerName, "protocol", welcome.ProtocolVersion)
			s.a.broadcast("signal", map[string]any{"connected": true, "server": welcome.ServerName})
		}
	case protocol.MsgHostRegistered:
		s.a.setStatus("online")
	case protocol.MsgJoinRequest:
		req, err := protocol.DecodeData[protocol.JoinRequest](env)
		if err != nil {
			return
		}
		s.handleJoinRequest(req)
	case protocol.MsgSessionStart:
		start, err := protocol.DecodeData[protocol.SessionStart](env)
		if err == nil {
			s.a.startServerSession(start)
		}
	case protocol.MsgSignal:
		sig, err := protocol.DecodeData[protocol.Signal](env)
		if err == nil {
			if hs := s.a.GetSession(sig.SessionID); hs != nil {
				hs.HandleSignal(sig)
			}
		}
	case protocol.MsgSessionEnded:
		end, err := protocol.DecodeData[protocol.SessionEnded](env)
		if err == nil {
			if hs := s.a.GetSession(end.SessionID); hs != nil {
				hs.Close(end.Reason)
			}
		}
	case protocol.MsgError:
		e, _ := protocol.DecodeData[protocol.ErrorPayload](env)
		s.log.Warn("服务器错误", "code", e.Code, "message", e.Message)
		s.a.broadcast("error", map[string]any{"code": e.Code, "message": e.Message})
	case protocol.MsgPing:
		s.sendEnvelope(protocol.MustEnvelope(protocol.MsgPong, nil))
	case protocol.MsgPong:
	}
}

func (s *signalClient) handleJoinRequest(req protocol.JoinRequest) {
	a := s.a
	timeout := 30 * time.Second
	if req.ExpiresAt > 0 {
		timeout = time.Until(time.UnixMilli(req.ExpiresAt))
		if timeout <= 0 || timeout > 120*time.Second {
			timeout = 30 * time.Second
		}
	}
	mode := a.cfg.Device.ConfirmMode
	// 自动接受（强烈建议只在可信局域网使用）。
	if mode == configConfirmAuto || a.cfg.Device.AutoAcceptSec > 0 {
		s.sendDecision(req.RequestID, true, "")
		a.broadcast("join.request", map[string]any{
			"requestId": req.RequestID, "controllerName": req.ControllerName,
			"platform": req.ControllerPlatform, "autoAccepted": true,
		})
		return
	}
	if mode == configConfirmDeny {
		s.sendDecision(req.RequestID, false, "本机已禁止远程连接")
		return
	}
	a.requestApproval(req.RequestID, req.ControllerName, req.ControllerPlatform, req.Mode, timeout, func(accept bool, reason string) {
		s.sendDecision(req.RequestID, accept, reason)
	})
}

func (s *signalClient) setConnected(v bool) {
	s.mu.Lock()
	s.connected = v
	s.mu.Unlock()
}

// Connected 返回当前是否在线。
func (s *signalClient) Connected() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.connected
}

func (s *signalClient) writeLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case raw, ok := <-s.send:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
				return
			}
		case <-ticker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (s *signalClient) sendEnvelope(env protocol.Envelope) bool {
	if !s.Connected() {
		return false
	}
	raw, err := protocol.Marshal(env)
	if err != nil {
		s.log.Warn("序列化信令失败", "error", err)
		return false
	}
	select {
	case s.send <- raw:
		return true
	case <-s.done:
		return false
	default:
		s.log.Warn("信令发送队列已满，丢弃消息", "type", env.Type)
		return false
	}
}

// register 发送 hello 与设备注册（登录 / 刷新设备信息）。
func (s *signalClient) register() {
	s.sendEnvelope(protocol.MustEnvelope(protocol.MsgHello, protocol.Hello{
		Role: protocol.RoleHost, Version: protocol.Version,
		AccessKey: s.a.cfg.AccessKey, Platform: identity.Platform(),
		ClientName: s.a.hostName, ClientVersion: version.Version, DeviceID: s.a.deviceID,
	}))
	reg := s.a.buildRegister()
	s.sendEnvelope(protocol.MustEnvelope(protocol.MsgHostRegister, reg))
}

// reregister 在网络 / 显示器 / 验证码变化时刷新注册。
func (s *signalClient) reregister() { s.register() }

func (s *signalClient) sendDecision(requestID string, accept bool, reason string) {
	s.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinDecision, protocol.JoinDecision{
		RequestID: requestID, Accept: accept, Reason: reason,
	}))
}

func (s *signalClient) sendSignal(sig protocol.Signal) {
	s.sendEnvelope(protocol.MustEnvelope(protocol.MsgSignal, sig))
}

func (s *signalClient) sendHangup(sessionID, reason string) {
	s.sendEnvelope(protocol.MustEnvelope(protocol.MsgHangup, protocol.Hangup{SessionID: sessionID, Reason: reason}))
}

func (s *signalClient) sendHostStats(stats protocol.HostStats) {
	s.sendEnvelope(protocol.MustEnvelope(protocol.MsgHostStats, stats))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// 兼容不同构建下 may be empty 的辅助常量。
var _ = strings.TrimSpace
