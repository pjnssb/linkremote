package hostagent

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"linkremote/internal/protocol"
	"linkremote/internal/quality"
)

// HostSession 是一次被控会话：PeerConnection + 采集编码 + 输入注入 + 文件/剪贴板。
type HostSession struct {
	ID             string
	agent          *Agent
	controllerName string
	ice            []protocol.ICEServer
	send           func(protocol.Signal)
	direct         bool

	pc         *webrtc.PeerConnection
	videoTrack *webrtc.TrackLocalStaticRTP
	audioTrack *webrtc.TrackLocalStaticRTP

	ctrl  *webrtc.DataChannel
	input *webrtc.DataChannel
	file  *webrtc.DataChannel

	capture   *CapturePipeline
	audioPipe *AudioPipeline
	inputCtl  *InputController
	clipboard *ClipboardWatcher
	files     *FileTransfer

	mu            sync.Mutex
	settings      protocol.SettingsPayload
	adaptive      quality.AdaptiveState
	lastClient    protocol.ClientStatsPayload
	lastClientAt  time.Time
	path          string
	codec         string
	payloadType   uint8
	videoSender   *webrtc.RTPSender
	codecFellBack bool
	remoteSet     bool
	started       bool
	closed        chan struct{}
	closeOnce     sync.Once
	log           *slog.Logger
	startedAt     time.Time
	bytesSent     int64
	lastStatAt    time.Time
	lastBytes     int64
	keyframeAt    time.Time
	statsStop     chan struct{}
	clipStop      chan struct{}
}

// NewHostSession 构造会话对象（尚未建立 WebRTC）。
func NewHostSession(agent *Agent, id, controllerName string, ice []protocol.ICEServer, codec string, send func(protocol.Signal)) *HostSession {
	if codec != "h265" {
		codec = "h264"
	}
	return &HostSession{
		ID:             id,
		agent:          agent,
		controllerName: controllerName,
		ice:            ice,
		codec:          codec,
		payloadType:    payloadTypeFor(codec),
		send:           send,
		closed:         make(chan struct{}),
		statsStop:      make(chan struct{}),
		clipStop:       make(chan struct{}),
		log:            agent.Log().With("session", id, "controller", controllerName),
		startedAt:      time.Now(),
		path:           "p2p",
	}
}

// Start 建立 PeerConnection、添加轨道与 DataChannel，并开始采集编码、发送 offer。
// Start 建立 PeerConnection、添加轨道与 DataChannel，并开始采集编码、发送 offer。
func (s *HostSession) Start() error {
	if s.settings.Profile == "" {
		s.settings = s.defaultSettings()
	}
	if err := s.reconnectPeer(s.codec); err != nil {
		return err
	}
	cs := s.captureSettings(s.settings)
	s.capture = NewCapturePipeline(s.agent, s.videoTrack, cs)
	go func() {
		if err := s.capture.Start(); err != nil {
			s.log.Error("采集编码启动失败", "error", err)
			s.sendControl(protocol.DCNotify, protocol.NotifyPayload{Level: "error", Message: "被控端采集失败：" + err.Error()})
		}
	}()
	if s.audioTrack != nil && s.settings.Audio {
		s.audioPipe = NewAudioPipeline(s.agent, s.audioTrack)
		go func() { _ = s.audioPipe.Start() }()
	}
	s.inputCtl = NewInputController()
	s.refreshInputMonitor()
	s.clipboard = newClipboardWatcher(s.agent, func(text string) {
		s.sendControl(protocol.DCClipboard, protocol.ClipboardPayload{Text: text, TS: time.Now().UnixMilli()})
	})
	s.clipboard.Start(s.clipStop)
	s.files = newFileTransfer(s)
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	go s.statsLoop()
	go s.clipboardLoop()
	return nil
}

// reconnectPeer 建立/重建 PeerConnection、轨道与 DataChannel，并发送 offer。
// H.265→H.264 回退时会先通知控制端 restart，再重建 PC（两端同时重建，避免 SDP 编解码不匹配）。
func (s *HostSession) reconnectPeer(codec string) error {
	if codec != "h265" {
		codec = "h264"
	}
	if s.pc != nil {
		_ = s.pc.Close()
		s.pc = nil
	}
	pc, err := newPeerConnection(s.ice, codec)
	if err != nil {
		return err
	}
	s.pc = pc
	videoTrack, err := createVideoTrack(codec)
	if err != nil {
		_ = pc.Close()
		return err
	}
	s.videoTrack = videoTrack
	sender, err := pc.AddTrack(videoTrack)
	if err != nil {
		_ = pc.Close()
		return err
	}
	s.videoSender = sender
	go func() {
		buf := make([]byte, 1500)
		for {
			if _, _, rerr := sender.Read(buf); rerr != nil {
				return
			}
		}
	}()
	s.audioTrack = nil
	if s.agent.Caps().Audio {
		if track, aerr := createAudioTrack(); aerr == nil {
			s.audioTrack = track
			_, _ = pc.AddTrack(track)
		}
	}
	zero := uint16(0)
	ctrl, err := pc.CreateDataChannel(protocol.DCControl, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		_ = pc.Close()
		return err
	}
	input, err := pc.CreateDataChannel(protocol.DCInput, dcInit(false, &zero))
	if err != nil {
		_ = pc.Close()
		return err
	}
	fileDC, err := pc.CreateDataChannel(protocol.DCFile, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		_ = pc.Close()
		return err
	}
	s.ctrl, s.input, s.file = ctrl, input, fileDC
	s.bindChannels()
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		cand := toICECandidate(*c)
		if cand == nil {
			return
		}
		s.send(protocol.Signal{SessionID: s.ID, Kind: "candidate", Candidate: cand})
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		s.log.Info("connection state", "state", state.String(), "codec", codec)
		switch state {
		case webrtc.PeerConnectionStateConnected:
			s.mu.Lock()
			s.path = pathFromPeer(s.pc)
			s.mu.Unlock()
			s.agent.broadcast("session", map[string]any{"sessionId": s.ID, "state": "connected", "path": s.path, "codec": codec})
		case webrtc.PeerConnectionStateFailed:
			s.Close("连接失败")
		case webrtc.PeerConnectionStateClosed:
		}
	})
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		_ = pc.Close()
		return err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		_ = pc.Close()
		return err
	}
	s.mu.Lock()
	s.codec = codec
	s.payloadType = payloadTypeFor(codec)
	s.remoteSet = false
	s.mu.Unlock()
	s.send(protocol.Signal{SessionID: s.ID, Kind: "offer", SDP: offer.SDP})
	s.log.Info("offer sent", "codec", codec, "iceServers", len(s.ice))
	return nil
}

func boolPtr(v bool) *bool { return &v }

func (s *HostSession) bindChannels() {
	s.ctrl.OnOpen(func() {
		s.log.Info("control channel open")
		s.sendHello()
	})
	s.ctrl.OnMessage(func(msg webrtc.DataChannelMessage) {
		s.onControlMessage(msg.Data)
	})
	s.input.OnOpen(func() { s.log.Info("input channel open") })
	s.input.OnMessage(func(msg webrtc.DataChannelMessage) {
		s.onInputMessage(msg.Data)
	})
	s.file.OnOpen(func() { s.log.Info("file channel open") })
	s.file.OnMessage(func(msg webrtc.DataChannelMessage) {
		if s.files != nil {
			s.files.OnFileFrame(msg.Data)
		}
	})
}

func (s *HostSession) defaultSettings() protocol.SettingsPayload {
	cfg := s.agent.Config()
	return quality.Clamp(quality.Apply(cfg.Capture.Quality, protocol.SettingsPayload{
		FPS:          cfg.Capture.FPS,
		BitrateKbps:  cfg.Capture.BitrateKbps,
		ScalePercent: cfg.Capture.ScalePercent,
		MonitorIndex: cfg.Capture.Monitor,
		Audio:        cfg.Capture.Audio,
		Cursor:       cfg.Capture.Cursor,
		Adaptive:     cfg.Capture.Adaptive,
		Profile:      cfg.Capture.Quality,
	}), cfg.Capture.MaxWidth, cfg.Capture.MaxHeight, cfg.Capture.FPS,
		cfg.Capture.MinBitrateKbps, cfg.Capture.MaxBitrateKbps)
}

// captureSettings 把会话设置换算成采集/编码参数。
func (s *HostSession) captureSettings(p protocol.SettingsPayload) CaptureSettings {
	cfg := s.agent.Config()
	mons := s.agent.Monitors()
	mon := protocol.MonitorInfo{Index: 0, W: 1920, H: 1080, Name: "Display"}
	if len(mons) > 0 {
		idx := p.MonitorIndex
		if idx < 0 || idx >= len(mons) {
			idx = 0
		}
		mon = mons[idx]
	}
	prof := quality.Get(p.Profile)
	maxW := prof.MaxWidth
	maxH := prof.MaxHeight
	if cfg.Capture.MaxWidth > 0 && (maxW <= 0 || maxW > cfg.Capture.MaxWidth) {
		maxW = cfg.Capture.MaxWidth
	}
	if cfg.Capture.MaxHeight > 0 && (maxH <= 0 || maxH > cfg.Capture.MaxHeight) {
		maxH = cfg.Capture.MaxHeight
	}
	w, h := quality.ScaledSize(mon.W, mon.H, maxW, maxH, p.ScalePercent)
	return CaptureSettings{
		Monitor:        mon,
		FPS:            p.FPS,
		Width:          w,
		Height:         h,
		BitrateKbps:    p.BitrateKbps,
		Encoder:        cfg.Capture.Encoder,
		Codec:          s.codecOrH264(),
		PayloadType:    payloadTypeFor(s.codecOrH264()),
		Method:         cfg.Capture.Method,
		Cursor:         p.Cursor,
		LowLatency:     cfg.Capture.LowLatency,
		KeyframeSec:    cfg.Capture.KeyframeSec,
		PreferHardware: true,
	}
}

func (s *HostSession) refreshInputMonitor() {
	mons := s.agent.Monitors()
	mon := protocol.MonitorInfo{Index: 0, W: 1920, H: 1080}
	s.mu.Lock()
	if len(mons) > 0 {
		idx := s.settings.MonitorIndex
		if idx < 0 || idx >= len(mons) {
			idx = 0
		}
		mon = mons[idx]
	}
	s.mu.Unlock()
	if s.inputCtl != nil {
		x, y, w, h := VirtualBounds(mons)
		s.inputCtl.SetMonitor(mon, x, y, w, h)
	}
}

// HandleSignal 处理来控制端的 WebRTC 信令。
func (s *HostSession) HandleSignal(sig protocol.Signal) {
	switch sig.Kind {
	case "answer":
		if s.pc == nil {
			return
		}
		if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sig.SDP}); err != nil {
			s.log.Warn("设置远端描述失败", "error", err)
			if s.codecOrH264() == "h265" {
				s.fallbackToH264("answer rejected H.265")
			}
			return
		}
		if s.codecOrH264() == "h265" && !answerHasPayload(sig.SDP, s.payloadType) {
			s.log.Warn("控制端未选择 H.265，回退 H.264", "payloadType", s.payloadType)
			s.fallbackToH264("answer has no H.265 payload")
			return
		}
		s.mu.Lock()
		s.remoteSet = true
		s.mu.Unlock()
		go func() {
			if !waitICEConnected(s.pc, 15*time.Second) {
				s.log.Warn("ICE 连接超时，可能需要在服务器配置 TURN")
			}
		}()
	case "candidate":
		if s.pc == nil {
			return
		}
		init, ok := candidateInit(sig.Candidate)
		if !ok {
			return
		}
		if err := s.pc.AddICECandidate(init); err != nil {
			s.log.Debug("添加 ICE 候选失败", "error", err)
		}
	case "candidate.remove":
	case "restart":
		// 控制端主动要求回退 H.264（例如 H.265 SDP 协商失败）。
		s.fallbackToH264("client requested restart")
	case "renegotiate":
		offer, err := s.pc.CreateOffer(nil)
		if err == nil {
			_ = s.pc.SetLocalDescription(offer)
			s.send(protocol.Signal{SessionID: s.ID, Kind: "offer", SDP: offer.SDP})
		}
	case "bye":
		s.Close("控制端已断开")
	}
}

// codecOrH264 返回当前编码（h264/h265）。
func (s *HostSession) codecOrH264() string {
	if s.codec == "h265" {
		return "h265"
	}
	return "h264"
}

// answerHasPayload 检查 SDP answer 是否选择了指定 payload type 的 H.265。
func answerHasPayload(sdp string, pt uint8) bool {
	needle := fmt.Sprintf("a=rtpmap:%d h265/", pt)
	return strings.Contains(strings.ToLower(sdp), strings.ToLower(needle))
}

// fallbackToH264 在控制端无法解码 H.265 时，通知控制端重建连接，并改用 H.264 重新协商。
func (s *HostSession) fallbackToH264(reason string) {
	s.mu.Lock()
	if s.codecFellBack || s.codecOrH264() == "h264" {
		s.mu.Unlock()
		return
	}
	s.codecFellBack = true
	settings := s.settings
	s.mu.Unlock()
	s.log.Info("H.265 不可用，回退 H.264", "reason", reason)
	if s.capture != nil {
		s.capture.Stop()
	}
	s.send(protocol.Signal{SessionID: s.ID, Kind: "restart", Reason: "codec_fallback"})
	if err := s.reconnectPeer("h264"); err != nil {
		s.log.Error("回退 H.264 失败", "error", err)
		s.Close("codec fallback failed")
		return
	}
	cs := s.captureSettings(settings)
	s.capture = NewCapturePipeline(s.agent, s.videoTrack, cs)
	go func() {
		if err := s.capture.Start(); err != nil {
			s.log.Error("H.264 采集启动失败", "error", err)
		}
	}()
	if s.audioPipe != nil {
		s.audioPipe.Stop()
		s.audioPipe = nil
	}
	if s.audioTrack != nil && settings.Audio {
		s.audioPipe = NewAudioPipeline(s.agent, s.audioTrack)
		go func() { _ = s.audioPipe.Start() }()
	}
	s.sendControl(protocol.DCNotify, protocol.NotifyPayload{Level: "warn", Code: "codec_fallback", Message: "控制端不支持 H.265，已自动切换为 H.264"})
}

// applySettings 应用控制端下发的画质/帧率/显示器设置。
func (s *HostSession) applySettings(p protocol.SettingsPayload) {
	cfg := s.agent.Config()
	s.mu.Lock()
	cur := s.settings
	next := cur
	if p.Profile != "" {
		next.Profile = p.Profile
		next = quality.Apply(p.Profile, next)
	}
	if p.FPS > 0 {
		next.FPS = p.FPS
	}
	if p.BitrateKbps > 0 {
		next.BitrateKbps = p.BitrateKbps
	}
	if p.MaxBitrateKbps > 0 {
		next.MaxBitrateKbps = p.MaxBitrateKbps
	}
	if p.ScalePercent > 0 {
		next.ScalePercent = p.ScalePercent
	}
	if p.MonitorIndex >= 0 && p.MonitorIndex < len(s.agent.Monitors()) {
		next.MonitorIndex = p.MonitorIndex
	}
	if p.Audio != next.Audio {
		next.Audio = p.Audio
	}
	next.Cursor = p.Cursor || next.Cursor
	if p.Adaptive {
		next.Adaptive = true
	}
	next = quality.Clamp(next, cfg.Capture.MaxWidth, cfg.Capture.MaxHeight, cfg.Capture.FPS,
		cfg.Capture.MinBitrateKbps, cfg.Capture.MaxBitrateKbps)
	s.settings = next
	changedMonitor := cur.MonitorIndex != next.MonitorIndex
	s.mu.Unlock()

	cs := s.captureSettings(next)
	if s.capture != nil {
		if err := s.capture.Restart(cs); err != nil {
			s.log.Warn("重启采集失败", "error", err)
		}
	}
	if changedMonitor {
		s.refreshInputMonitor()
	}
	s.audioPipeSetEnabled(next.Audio)
	s.sendControl(protocol.DCSettingsAck, map[string]any{
		"profile": next.Profile, "fps": cs.FPS, "width": cs.Width, "height": cs.Height,
		"bitrateKbps": next.BitrateKbps, "monitorIndex": next.MonitorIndex,
		"encoder": s.currentEncoder(), "adaptive": next.Adaptive,
	})
}

func (s *HostSession) currentEncoder() string {
	if s.capture == nil {
		return "unknown"
	}
	return s.capture.EncoderName()
}

func (s *HostSession) audioPipeSetEnabled(enabled bool) {
	if !enabled {
		if s.audioPipe != nil {
			s.audioPipe.Stop()
		}
		return
	}
	if s.audioPipe == nil && s.audioTrack != nil {
		s.audioPipe = NewAudioPipeline(s.agent, s.audioTrack)
		go func() { _ = s.audioPipe.Start() }()
	}
}

// ---------- DataChannel 消息 ----------

func (s *HostSession) sendHello() {
	mons := s.agent.Monitors()
	caps := s.agent.Caps()
	s.mu.Lock()
	settings := s.settings
	s.mu.Unlock()
	s.sendControl(protocol.DCHello, protocol.HelloPayload{
		DeviceID: s.agent.DeviceID(), Name: s.agent.HostName(), OS: "Windows",
		Version: "1.0.0", Monitors: mons, Caps: caps,
		Encoder: s.currentEncoder(), Codec: s.codecOrH264(), Resolution: fmt.Sprintf("%dx%d", 0, 0),
		FPS: settings.FPS, BitrateKbps: settings.BitrateKbps, Audio: settings.Audio,
	})
}

func (s *HostSession) sendControl(typ string, payload any) {
	if s.ctrl == nil {
		return
	}
	env := protocol.DCEnvelope{T: typ, D: payload}
	raw, err := json.Marshal(env)
	if err != nil {
		return
	}
	if err := s.ctrl.SendText(string(raw)); err != nil {
		s.log.Debug("发送控制消息失败", "type", typ, "error", err)
	}
}

type dcFrame struct {
	T string          `json:"t"`
	D json.RawMessage `json:"d,omitempty"`
}

func (s *HostSession) onControlMessage(data []byte) {
	var f dcFrame
	if err := json.Unmarshal(data, &f); err != nil {
		return
	}
	switch f.T {
	case protocol.DCPing:
		s.sendControl(protocol.DCPong, nil)
	case protocol.DCLatencyProbe:
		var probe struct {
			TS int64 `json:"ts"`
		}
		_ = json.Unmarshal(f.D, &probe)
		s.sendControl(protocol.DCLatencyPong, map[string]any{"ts": probe.TS, "serverTs": time.Now().UnixMilli()})
	case protocol.DCHello:
		s.sendHello()
	case protocol.DCSettings, "quality":
		var p protocol.SettingsPayload
		_ = json.Unmarshal(f.D, &p)
		s.applySettings(p)
	case protocol.DCClientStats:
		var p protocol.ClientStatsPayload
		_ = json.Unmarshal(f.D, &p)
		s.mu.Lock()
		s.lastClient = p
		s.lastClientAt = time.Now()
		s.path = p.Path
		s.mu.Unlock()
	case protocol.DCClipboard:
		var p protocol.ClipboardPayload
		_ = json.Unmarshal(f.D, &p)
		if s.clipboard != nil {
			s.clipboard.SetText(p.Text)
		}
	case protocol.DCClipboardReq:
		if s.clipboard != nil {
			s.sendControl(protocol.DCClipboard, protocol.ClipboardPayload{
				Text: s.clipboard.GetText(), TS: time.Now().UnixMilli(),
			})
		}
	case protocol.DCKeyframe:
		s.forceKeyframe()
	case "m", "b", "w", "k", "t":
		// 浏览器把键盘/按键/文本放在可靠 ctrl 通道发送（鼠标移动在不可靠通道），
		// 这里统一解码并路由到输入控制器。
		var p struct {
			X  float64 `json:"x,omitempty"`
			Y  float64 `json:"y,omitempty"`
			X2 float64 `json:"x2,omitempty"`
			Y2 float64 `json:"y2,omitempty"`
			B  int     `json:"b,omitempty"`
			D  bool    `json:"d,omitempty"`
			C  string  `json:"c,omitempty"`
			V  string  `json:"v,omitempty"`
		}
		_ = json.Unmarshal(f.D, &p)
		s.applyInput(inputFrame{T: f.T, X: p.X, Y: p.Y, X2: p.X2, Y2: p.Y2, B: p.B, D: p.D, C: p.C, V: p.V})
	case protocol.DCMonitorSelect:
		var p struct {
			Index int `json:"index"`
		}
		_ = json.Unmarshal(f.D, &p)
		s.applySettings(protocol.SettingsPayload{MonitorIndex: p.Index})
	case protocol.DCDisconnect, protocol.DCSessionEnd:
		s.Close("控制端主动断开")
	case protocol.DCPong:
	default:
		if s.files != nil {
			s.files.OnControl(f.T, f.D)
		}
	}
}

// inputFrame 是不可靠通道上的输入事件（字段按类型复用）。
type inputFrame struct {
	T  string  `json:"t"`
	X  float64 `json:"x,omitempty"`
	Y  float64 `json:"y,omitempty"`
	B  int     `json:"b,omitempty"`
	D  bool    `json:"d,omitempty"`
	X2 float64 `json:"x2,omitempty"`
	Y2 float64 `json:"y2,omitempty"`
	C  string  `json:"c,omitempty"`
	V  string  `json:"v,omitempty"`
}

func (s *HostSession) onInputMessage(data []byte) {
	var f inputFrame
	if err := json.Unmarshal(data, &f); err != nil {
		return
	}
	s.applyInput(f)
}

// applyInput 把输入事件路由到 InputController。
func (s *HostSession) applyInput(f inputFrame) {
	ic := s.inputCtl
	if ic == nil {
		return
	}
	switch f.T {
	case "m":
		ic.MouseMove(f.X, f.Y)
	case "b":
		ic.MouseButton(f.B, f.D)
	case "w":
		ic.Wheel(int(f.Y2), int(f.X2))
	case "k":
		ic.Key(f.C, f.D)
	case "t":
		ic.Text(f.V)
	}
}

// forceKeyframe 请求编码器立即插入关键帧（通过重启管线实现，带节流）。
func (s *HostSession) forceKeyframe() {
	s.mu.Lock()
	now := time.Now()
	if now.Sub(s.keyframeAt) < 800*time.Millisecond {
		s.mu.Unlock()
		return
	}
	s.keyframeAt = now
	settings := s.settings
	s.mu.Unlock()
	if s.capture != nil {
		_ = s.capture.Restart(s.captureSettings(settings))
	}
}

// ---------- 统计 / 自适应 ----------

func (s *HostSession) statsLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.closed:
			return
		case <-ticker.C:
			s.pushStats()
		}
	}
}

func (s *HostSession) pushStats() {
	var cs CaptureStats
	if s.capture != nil {
		cs = s.capture.Stats()
	}
	s.mu.Lock()
	path := s.path
	lastBytes := s.bytesSent
	s.bytesSent = cs.Bytes
	now := time.Now()
	elapsed := now.Sub(s.lastStatAt)
	s.lastStatAt = now
	_ = lastBytes
	s.mu.Unlock()
	var kbps float64
	if elapsed > 0 {
		kbps = float64(cs.Bytes-s.lastBytes) * 8 / elapsed.Seconds() / 1000
	}
	s.lastBytes = cs.Bytes
	payload := map[string]any{
		"path": path, "fps": cs.FPS, "bitrateKbps": kbps,
		"encoder": cs.Encoder, "codec": cs.Codec, "width": cs.Width, "height": cs.Height,
		"frames": cs.Frames, "encodeMs": cs.EncodeMs,
	}
	s.sendControl(protocol.DCStats, payload)
	if s.agent.sig != nil {
		s.agent.sig.sendHostStats(protocol.HostStats{
			SessionID: s.ID, Path: path, Encoder: cs.Encoder, Codec: cs.Codec,
			Width: cs.Width, Height: cs.Height, FPS: cs.FPS, BitrateKbps: kbps,
			UpdatedAt: now.UnixMilli(),
		})
	}
	s.agent.broadcast("session.stats", map[string]any{"sessionId": s.ID, "stats": payload})

	// 自适应码率：控制器回传接收质量后调整。
	s.mu.Lock()
	lastClient := s.lastClient
	lastClientAt := s.lastClientAt
	settings := s.settings
	s.mu.Unlock()
	if settings.Adaptive && time.Since(lastClientAt) > 3*time.Second {
		_ = lastClient
	}
	if settings.Adaptive && lastClientAt.After(s.startedAt) {
		limit := s.agent.Config().Capture.MaxBitrateKbps
		next, changed, reason := s.adaptive.Evaluate(settings, limit, lastClient, time.Now(), true)
		if changed {
			s.log.Info("自适应码率调整", "reason", reason, "bitrate", next.BitrateKbps, "fps", next.FPS, "scale", next.ScalePercent)
			s.mu.Lock()
			s.settings = next
			s.mu.Unlock()
			if s.capture != nil {
				_ = s.capture.Restart(s.captureSettings(next))
			}
		}
	}
}

// pushClientStatsSnapshot 供测试/调试。
func (s *HostSession) pushClientStatsSnapshot() protocol.ClientStatsPayload {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastClient
}

// ---------- 剪贴板 ----------

func (s *HostSession) clipboardLoop() {
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()
	last := ""
	for {
		select {
		case <-s.clipStop:
			return
		case <-ticker.C:
			if s.clipboard == nil {
				continue
			}
			text := s.clipboard.GetText()
			if text != "" && text != last {
				last = text
				s.sendControl(protocol.DCClipboard, protocol.ClipboardPayload{Text: text, TS: time.Now().UnixMilli()})
			}
		}
	}
}

// Summary 返回面板展示用的会话摘要。
func (s *HostSession) Summary(id string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var cs CaptureStats
	if s.capture != nil {
		cs = s.capture.Stats()
	}
	return map[string]any{
		"sessionId": id, "controller": s.controllerName, "path": s.path,
		"startedAt": s.startedAt.UnixMilli(), "width": cs.Width, "height": cs.Height,
		"fps": cs.FPS, "encoder": cs.Encoder, "codec": cs.Codec, "bitrateKbps": cs.BitrateKbps,
	}
}

// Close 关闭会话（幂等）。
func (s *HostSession) Close(reason string) {
	s.closeOnce.Do(func() {
		close(s.closed)
		close(s.statsStop)
		close(s.clipStop)
		if s.capture != nil {
			s.capture.Stop()
		}
		if s.audioPipe != nil {
			s.audioPipe.Stop()
		}
		if s.clipboard != nil {
			s.clipboard.Stop()
		}
		if s.files != nil {
			s.files.Close()
		}
		if s.pc != nil {
			_ = s.pc.Close()
		}
		if s.agent != nil {
			s.agent.removeSession(s.ID)
		}
		// 通知服务器会话结束（直连模式由控制端 WS 自行处理）。
		if s.agent.sig != nil {
			s.agent.sig.sendHangup(s.ID, reason)
		}
		s.log.Info("session closed", "reason", reason)
	})
}
