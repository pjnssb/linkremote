package hostagent

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"linkremote/internal/auth"
	"linkremote/internal/protocol"
)

var directUpgrader = websocket.Upgrader{
	ReadBufferSize:  16 * 1024,
	WriteBufferSize: 16 * 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

// handleDirectWS 是“完全不用服务器”的直连入口：
// 控制端打开被控端 IP:64410 的页面，用验证码通过 /direct/ws 建立 WebRTC 会话。
func (a *Agent) handleDirectWS(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.Direct.Enabled {
		http.NotFound(w, r)
		return
	}
	conn, err := directUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(1 << 20)
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))

	var writeMu sync.Mutex
	writeEnv := func(env protocol.Envelope) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteJSON(env)
	}

	env, err := readDirectEnvelope(conn)
	if err != nil || env.Type != protocol.MsgDirectAuth {
		_ = writeEnv(protocol.MustEnvelope(protocol.MsgDirectAuthResult, protocol.DirectAuthResult{
			OK: false, Reason: "缺少认证消息",
		}))
		return
	}
	authReq, err := protocol.DecodeData[protocol.DirectAuth](env)
	if err != nil {
		_ = writeEnv(protocol.MustEnvelope(protocol.MsgDirectAuthResult, protocol.DirectAuthResult{
			OK: false, Reason: "认证参数错误",
		}))
		return
	}
	if !auth.ConstantTimeEqual(a.Password(), authReq.Password) {
		_ = writeEnv(protocol.MustEnvelope(protocol.MsgDirectAuthResult, protocol.DirectAuthResult{
			OK: false, Reason: "验证码错误",
		}))
		a.broadcast("direct.auth.failed", map[string]any{"client": authReq.ClientName})
		return
	}

	approved := a.cfg.Direct.AutoAccept || a.cfg.Device.ConfirmMode == configConfirmAuto
	reason := ""
	if a.cfg.Device.ConfirmMode == configConfirmDeny {
		approved = false
		reason = "本机已禁止远程连接"
	}
	if !approved && a.cfg.Device.ConfirmMode != configConfirmDeny {
		reqID := "d-" + auth.RandomToken(8)
		result := make(chan bool, 1)
		a.requestApproval(reqID, authReq.ClientName, authReq.Platform, authReq.Mode, 30*time.Second,
			func(accept bool, why string) { result <- accept })
		select {
		case ok := <-result:
			approved = ok
			if !ok {
				reason = "被控端拒绝了连接"
			}
		case <-time.After(30 * time.Second):
			approved = false
			reason = "连接请求已超时"
		}
	}
	if !approved {
		_ = writeEnv(protocol.MustEnvelope(protocol.MsgDirectAuthResult, protocol.DirectAuthResult{
			OK: false, Reason: reason,
		}))
		return
	}

	sessionID := "direct-" + auth.RandomToken(12)
	ice := a.localICETunnels()
	mons := a.Monitors()
	caps := a.Caps()
	brief := protocol.HostBrief{
		DeviceID: a.DeviceID(), Name: a.HostName(), OS: "Windows",
		Version: "1.0.0", Monitors: mons, Caps: caps,
	}

	// 先回认证结果，再启动 WebRTC（保证浏览器先准备好）。
	if err := writeEnv(protocol.MustEnvelope(protocol.MsgDirectAuthResult, protocol.DirectAuthResult{
		OK: true, SessionID: sessionID, Host: &brief, ICEServers: ice,
	})); err != nil {
		return
	}

	hs := NewHostSession(a, sessionID, authReq.ClientName, ice, a.chooseCodec(authReq.Codecs), func(sig protocol.Signal) {
		env, err := protocol.NewEnvelope(protocol.MsgSignal, sig)
		if err != nil {
			return
		}
		_ = writeEnv(env)
	})
	hs.direct = true
	a.putSession(hs)
	if err := hs.Start(); err != nil {
		a.log.Error("直连会话启动失败", "error", err)
		hs.Close("直连会话启动失败")
		return
	}
	a.broadcast("session", map[string]any{"sessionId": sessionID, "state": "started", "controller": authReq.ClientName})

	defer hs.Close("直连连接断开")
	for {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		env, err := readDirectEnvelope(conn)
		if err != nil {
			return
		}
		switch env.Type {
		case protocol.MsgSignal:
			sig, err := protocol.DecodeData[protocol.Signal](env)
			if err == nil {
				hs.HandleSignal(sig)
			}
		case protocol.MsgHangup:
			return
		case protocol.MsgPing:
			_ = writeEnv(protocol.MustEnvelope(protocol.MsgPong, nil))
		}
	}
}

func readDirectEnvelope(conn *websocket.Conn) (protocol.Envelope, error) {
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return protocol.Envelope{}, err
	}
	var env protocol.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return protocol.Envelope{}, err
	}
	if env.Type == "" {
		return protocol.Envelope{}, errors.New("empty message type")
	}
	return env, nil
}
