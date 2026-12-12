package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"linkremote/internal/auth"
	"linkremote/internal/protocol"
	"linkremote/internal/stunx"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 70 * time.Second
	pingPeriod     = 30 * time.Second
	maxMessageSize = 1 << 20
)

// wsClient 包装 WebSocket 连接：独立写协程 + 带缓冲发送队列，避免读写互相阻塞。
type wsClient struct {
	conn *websocket.Conn
	send chan []byte
	done chan struct{}

	once sync.Once
	log  *slog.Logger
	role protocol.Role

	mu     sync.Mutex
	name   string
	device string
}

func newWSClient(conn *websocket.Conn, logger *slog.Logger, role protocol.Role) *wsClient {
	return &wsClient{
		conn: conn,
		send: make(chan []byte, 64),
		done: make(chan struct{}),
		log:  logger,
		role: role,
	}
}

func (c *wsClient) runWriter() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()
	for {
		select {
		case raw, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, raw); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *wsClient) sendEnvelope(env protocol.Envelope) bool {
	raw, err := protocol.Marshal(env)
	if err != nil {
		c.log.Warn("marshal envelope failed", "type", env.Type, "error", err)
		return false
	}
	return c.sendRaw(raw)
}

func (c *wsClient) sendRaw(raw []byte) bool {
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.send <- raw:
		return true
	default:
		// 队列满时丢弃（指标类消息可丢；信令调用方应检查返回值）。
		c.log.Warn("send queue full, dropping message")
		return false
	}
}

func (c *wsClient) sendError(code, message string) {
	_ = c.sendEnvelope(protocol.MustEnvelope(protocol.MsgError, protocol.ErrorPayload{Code: code, Message: message}))
}

func (c *wsClient) close(closeErr protocol.ErrorPayload) {
	c.once.Do(func() {
		if closeErr.Code != "" {
			_ = c.sendEnvelope(protocol.MustEnvelope(protocol.MsgError, closeErr))
			time.Sleep(30 * time.Millisecond)
		}
		close(c.done)
	})
}

// handleWS 是 /ws 入口：完成握手后按角色进入对应消息循环。
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.log.Warn("websocket upgrade failed", "error", err, "remote", r.RemoteAddr)
		return
	}
	conn.SetReadLimit(maxMessageSize)
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))

	env, err := readEnvelope(conn)
	if err != nil || env.Type != protocol.MsgHello {
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "hello required"))
		_ = conn.Close()
		return
	}
	hello, err := protocol.DecodeData[protocol.Hello](env)
	if err != nil {
		_ = conn.Close()
		return
	}
	if hello.Version != protocol.Version {
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseProtocolError, "protocol version mismatch"))
		_ = conn.Close()
		return
	}
	if !auth.VerifyAccessKey(s.cfg.AccessKey, hello.AccessKey, s.allowOpen()) {
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "access key rejected"))
		_ = conn.Close()
		s.log.Warn("rejected websocket: bad access key", "remote", r.RemoteAddr)
		return
	}

	client := newWSClient(conn, s.log.With("remote", r.RemoteAddr, "role", hello.Role), hello.Role)
	client.mu.Lock()
	client.name = hello.ClientName
	client.device = hello.DeviceID
	client.mu.Unlock()
	go client.runWriter()

	welcome := protocol.Welcome{
		ServerName:        s.cfg.Name,
		Version:           protocol.Version,
		ProtocolVersion:   protocol.Version,
		AccessKeyRequired: !s.allowOpen(),
		StunServers:       s.stunList(),
		PreferredStun:     s.preferredStun(),
		Features:          []string{"webrtc", "turn", "direct", "ipv6", "file", "clipboard", "multimonitor", "adaptive"},
		ServerTime:        time.Now().UnixMilli(),
	}
	_ = client.sendEnvelope(protocol.MustEnvelope(protocol.MsgWelcome, welcome))

	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	switch hello.Role {
	case protocol.RoleHost:
		s.runHost(client, hello)
	case protocol.RoleController:
		s.runController(client, hello)
	default:
		client.sendError("bad_role", "unknown role")
		client.close(protocol.ErrorPayload{})
	}
}

func readEnvelope(conn *websocket.Conn) (protocol.Envelope, error) {
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return protocol.Envelope{}, err
	}
	var env protocol.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return protocol.Envelope{}, err
	}
	return env, nil
}

// ---------- 被控端 ----------

func (s *Server) runHost(client *wsClient, hello protocol.Hello) {
	var h *hostConn
	defer func() {
		if h != nil {
			s.removeHost(h, "被控端断开")
		}
		client.close(protocol.ErrorPayload{})
	}()

	for {
		env, err := readEnvelope(client.conn)
		if err != nil {
			return
		}
		switch env.Type {
		case protocol.MsgHostRegister:
			reg, err := protocol.DecodeData[protocol.HostRegister](env)
			if err != nil || reg.DeviceID == "" || reg.PasswordHash == "" {
				client.sendError("bad_register", "invalid host register payload")
				return
			}
			reg.DeviceID = protocol.NormalizeDeviceID(reg.DeviceID)
			if reg.Name == "" {
				reg.Name = "未命名设备"
			}
			if reg.ConfirmMode == "" {
				reg.ConfirmMode = "ask"
			}
			if h == nil {
				h = &hostConn{client: client, sessions: map[string]struct{}{}, lastSeen: time.Now()}
				client.mu.Lock()
				client.device = reg.DeviceID
				client.mu.Unlock()
			}
			h.register = reg
			s.reg.putHost(h)
			_ = client.sendEnvelope(protocol.MustEnvelope(protocol.MsgHostRegistered, protocol.HostRegistered{
				DeviceID:      reg.DeviceID,
				PreferredStun: s.preferredStun(),
			}))
			s.broadcastDevices()
			s.log.Info("host registered", "device", reg.DeviceID, "name", reg.Name, "os", reg.OS)
			for _, p := range s.reg.pendingOf(reg.DeviceID) {
				_ = client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinRequest, p))
			}
		case protocol.MsgHostStats:
			stats, err := protocol.DecodeData[protocol.HostStats](env)
			if err == nil && h != nil {
				s.reg.touchHost(h)
				if stats.SessionID != "" {
					if sess := s.reg.session(stats.SessionID); sess != nil && sess.Host == h {
						sess.Path = stats.Path
					}
				}
			}
		case protocol.MsgJoinDecision:
			if h == nil {
				continue
			}
			decision, err := protocol.DecodeData[protocol.JoinDecision](env)
			if err == nil {
				s.handleJoinDecision(h, decision)
			}
		case protocol.MsgSignal:
			sig, err := protocol.DecodeData[protocol.Signal](env)
			if err == nil {
				s.relaySignal(client, sig, true)
			}
		case protocol.MsgHangup:
			hg, err := protocol.DecodeData[protocol.Hangup](env)
			if err == nil {
				s.endSession(hg.SessionID, hg.Reason, true, false)
			}
		case protocol.MsgPing:
			_ = client.sendEnvelope(protocol.MustEnvelope(protocol.MsgPong, nil))
		}
	}
}

func (s *Server) removeHost(h *hostConn, reason string) {
	s.reg.removeHost(h)
	for _, id := range s.reg.sessionsOfHost(h) {
		s.endSession(id, reason, true, false)
	}
	s.broadcastDevices()
}

// ---------- 控制端 ----------

func (s *Server) runController(client *wsClient, hello protocol.Hello) {
	cc := &controllerConn{client: client, hello: hello, sessions: map[string]struct{}{}}
	s.reg.addController(cc)
	defer func() {
		s.reg.removeController(cc)
		for _, id := range s.reg.sessionsOfController(cc) {
			s.endSession(id, "控制端断开", false, true)
		}
		client.close(protocol.ErrorPayload{})
	}()

	s.sendDeviceList(client)

	for {
		env, err := readEnvelope(client.conn)
		if err != nil {
			return
		}
		switch env.Type {
		case protocol.MsgJoin:
			join, err := protocol.DecodeData[protocol.Join](env)
			if err != nil {
				client.sendError("bad_join", "invalid join payload")
				continue
			}
			s.handleJoin(cc, join)
		case protocol.MsgSignal:
			sig, err := protocol.DecodeData[protocol.Signal](env)
			if err == nil {
				s.relaySignal(client, sig, false)
			}
		case protocol.MsgHangup:
			hg, err := protocol.DecodeData[protocol.Hangup](env)
			if err == nil {
				s.endSession(hg.SessionID, hg.Reason, false, true)
			}
		case protocol.MsgDeviceList:
			s.sendDeviceList(client)
		case protocol.MsgPing:
			_ = client.sendEnvelope(protocol.MustEnvelope(protocol.MsgPong, nil))
		}
	}
}

func (s *Server) sendDeviceList(client *wsClient) {
	_ = client.sendEnvelope(protocol.MustEnvelope(protocol.MsgDeviceList, protocol.DeviceList{Devices: s.reg.devices()}))
}

func (s *Server) broadcastDevices() {
	list := protocol.DeviceList{Devices: s.reg.devices()}
	for _, cc := range s.reg.controllersSnapshot() {
		_ = cc.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgDeviceList, list))
	}
}

func (s *Server) handleJoin(cc *controllerConn, join protocol.Join) {
	deviceID := protocol.NormalizeDeviceID(join.DeviceID)
	h := s.reg.host(deviceID)
	if h == nil {
		_ = cc.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinResult, protocol.JoinResult{
			RequestID: join.RequestID, Accepted: false, Reason: "设备离线或识别码不存在",
		}))
		return
	}
	if protocol.HashPassword(deviceID, join.Password) != h.register.PasswordHash {
		_ = cc.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinResult, protocol.JoinResult{
			RequestID: join.RequestID, Accepted: false, Reason: "验证码错误",
		}))
		return
	}

	requestID := join.RequestID
	if requestID == "" {
		requestID = auth.RandomToken(12)
	}
	timeout := time.Duration(s.cfg.Limits.JoinTimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	req := &pendingJoin{
		RequestID: requestID, DeviceID: deviceID, Mode: join.Mode, Codecs: join.Codecs,
		ControllerName: join.ClientName, ControllerPlatform: join.Platform,
		Host: h, Controller: cc, ExpiresAt: time.Now().Add(timeout),
	}
	if !s.reg.createPending(req) {
		_ = cc.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinResult, protocol.JoinResult{
			RequestID: requestID, Accepted: false, Reason: "重复的请求",
		}))
		return
	}
	_ = h.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinRequest, protocol.JoinRequest{
		RequestID: requestID, DeviceID: deviceID,
		ControllerName: join.ClientName, ControllerPlatform: join.Platform,
		Mode: join.Mode, Codecs: join.Codecs, ExpiresAt: req.ExpiresAt.UnixMilli(),
	}))
	time.AfterFunc(timeout, func() {
		if p := s.reg.dropPending(requestID); p != nil && p.Controller != nil {
			_ = p.Controller.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinResult, protocol.JoinResult{
				RequestID: requestID, Accepted: false, Reason: "连接请求已超时",
			}))
		}
	})
}

func (s *Server) handleJoinDecision(h *hostConn, decision protocol.JoinDecision) {
	p := s.reg.takePending(decision.RequestID, h)
	if p == nil {
		return
	}
	if !decision.Accept {
		_ = p.Controller.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinResult, protocol.JoinResult{
			RequestID: p.RequestID, Accepted: false, Reason: decision.Reason,
		}))
		return
	}
	sessionID := auth.RandomToken(16)
	sess := &session{
		ID: sessionID, DeviceID: h.register.DeviceID, Host: h, Controller: p.Controller,
		ControllerName: p.ControllerName, StartedAt: time.Now(),
	}
	s.reg.addSession(sess)

	brief := hostBrief(h)
	ice := s.iceServersFor(h, sessionID)
	_ = p.Controller.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgJoinResult, protocol.JoinResult{
		RequestID: p.RequestID, Accepted: true, SessionID: sessionID, Host: &brief,
		ICEServers: ice, PreferredStun: s.preferredStun(),
	}))
	_ = h.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgSessionStart, protocol.SessionStart{
		SessionID: sessionID, ControllerName: p.ControllerName, ControllerPlatform: p.ControllerPlatform,
		Mode: p.Mode, Codecs: p.Codecs, ICEServers: ice, PreferredStun: s.preferredStun(),
	}))
	s.log.Info("session started", "session", sessionID, "device", h.register.DeviceID, "controller", p.ControllerName)
	s.broadcastDevices()
}

func hostBrief(h *hostConn) protocol.HostBrief {
	return protocol.HostBrief{
		DeviceID: h.register.DeviceID, Name: h.register.Name, OS: h.register.OS,
		Version: h.register.Version, Monitors: h.register.Monitors,
		Caps: h.register.Caps, Network: h.register.Network,
	}
}

// relaySignal 在会话两端之间转发 SDP / ICE。toHost 表示方向为 controller -> host。
func (s *Server) relaySignal(from *wsClient, sig protocol.Signal, toHost bool) {
	sess := s.reg.session(sig.SessionID)
	if sess == nil {
		return
	}
	var to *wsClient
	if toHost {
		if sess.Host == nil || sess.Host.client != from || sess.Controller == nil {
			return
		}
		to = sess.Controller.client
	} else {
		if sess.Controller == nil || sess.Controller.client != from || sess.Host == nil {
			return
		}
		to = sess.Host.client
	}
	_ = to.sendEnvelope(protocol.MustEnvelope(protocol.MsgSignal, sig))
}

// endSession 结束会话并通知双方。
func (s *Server) endSession(sessionID, reason string, notifyController, notifyHost bool) {
	sess := s.reg.removeSession(sessionID)
	if sess == nil {
		return
	}
	end := protocol.SessionEnded{SessionID: sessionID, Reason: reason}
	if notifyController && sess.Controller != nil {
		_ = sess.Controller.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgSessionEnded, end))
	}
	if notifyHost && sess.Host != nil {
		_ = sess.Host.client.sendEnvelope(protocol.MustEnvelope(protocol.MsgSessionEnded, end))
	}
	s.log.Info("session ended", "session", sessionID, "reason", reason)
	s.broadcastDevices()
}

// ---------- STUN 列表助手 ----------

func (s *Server) stunList() []string {
	if s.stun != nil {
		if top := stunx.Top(s.stun.Results(), 8); len(top) > 0 {
			return top
		}
		if servers := s.stun.Servers(); len(servers) > 0 {
			return servers
		}
	}
	return stunx.Merge(stunServersFromConfig(s.cfg))
}

func (s *Server) preferredStun() string {
	if top := s.stunList(); len(top) > 0 {
		return top[0]
	}
	return ""
}
