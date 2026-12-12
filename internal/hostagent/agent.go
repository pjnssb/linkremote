// Package hostagent 实现被控端 Agent：采集编码、WebRTC、输入注入、直连、局域网发现与本地控制面板。
//
// 运行模式：
//   - 服务器模式：连接自建服务器（或他人的服务器）完成信令与 TURN 中继；
//   - 纯直连模式：完全不需要任何服务器，直接监听局域网 / 公网 IPv6 端口，
//     控制端用浏览器打开 http://<本机IP>:64410 即可连接（见 direct 实现）。
package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"linkremote/internal/config"
	"linkremote/internal/identity"
	"linkremote/internal/protocol"
	"linkremote/internal/stunx"
	"linkremote/internal/version"
	"linkremote/web"
)

// Agent 是被控端主对象。
type Agent struct {
	cfg      *config.Host
	log      *slog.Logger
	deviceID string
	password string
	hostName string

	mu       sync.RWMutex
	monitors []protocol.MonitorInfo
	caps     protocol.Capabilities
	netInfo  protocol.NetworkInfo
	encoders *EncoderSet
	stun     *stunx.Manager
	sessions map[string]*HostSession
	pending  map[string]*pendingApproval
	status   string
	lastErr  string
	started  time.Time

	sig       *signalClient
	uiEvents  *eventHub
	uiSrv     *http.Server
	directSrv *http.Server
	discovery *Discovery

	stopCh   chan struct{}
	stopOnce sync.Once
}

// New 创建被控端 Agent：补齐身份、枚举显示器、初始化 STUN 与编码器探测。
func New(cfg *config.Host, logger *slog.Logger) (*Agent, error) {
	if cfg == nil {
		return nil, errors.New("nil host config")
	}
	if logger == nil {
		logger = slog.Default()
	}
	a := &Agent{
		cfg:      cfg,
		log:      logger.With("component", "host"),
		sessions: map[string]*HostSession{},
		pending:  map[string]*pendingApproval{},
		status:   "starting",
		started:  time.Now(),
		stopCh:   make(chan struct{}),
	}
	a.uiEvents = newEventHub()

	changed := false
	if strings.TrimSpace(cfg.Device.ID) == "" {
		cfg.Device.ID = identity.DeviceID("")
		changed = true
	}
	cfg.Device.ID = protocol.NormalizeDeviceID(cfg.Device.ID)
	if strings.TrimSpace(cfg.Device.Password) == "" {
		cfg.Device.Password = identity.Password(6)
		changed = true
	}
	if strings.TrimSpace(cfg.Device.Name) == "" {
		cfg.Device.Name = identity.HostName()
		changed = true
	}
	a.deviceID = cfg.Device.ID
	a.password = cfg.Device.Password
	a.hostName = cfg.Device.Name

	a.monitors = ListMonitors()
	a.stun = stunx.NewManager(stunx.Merge(cfg.ICE.StunServers, stunx.DefaultServers))
	a.encoders = NewEncoderSet(cfg.FFmpegPath, a.log)
	a.caps = a.buildCaps()

	if changed {
		if err := config.Save(configPathFromEnv(), cfg); err != nil {
			a.log.Warn("保存自动生成的设备身份失败", "error", err)
		}
	}
	return a, nil
}

// Run 启动本地面板、直连服务、局域网发现与服务器信令，阻塞直到 ctx 结束。
func (a *Agent) Run(ctx context.Context) error {
	if err := a.startLocalUI(); err != nil {
		return err
	}
	if a.cfg.Direct.Enabled {
		if err := a.startDirectServer(); err != nil {
			a.log.Warn("直连服务启动失败", "error", err)
		}
	}
	if a.cfg.Discovery.Enabled {
		a.discovery = newDiscovery(a)
		a.discovery.Start(ctx)
	}
	go a.encoderProbeLoop(ctx)
	go a.monitorRefreshLoop(ctx)
	go a.stunProbeLoop(ctx)
	if strings.TrimSpace(a.cfg.ServerURL) != "" {
		a.sig = newSignalClient(a)
		go a.sig.run(ctx)
	} else {
		a.log.Info("未配置 serverUrl：以纯直连模式运行（局域网 / 公网 IPv6 可直接连接）")
	}
	a.setStatus("online")

	<-ctx.Done()
	a.Stop()
	return nil
}

// Stop 关闭所有服务与会话。
func (a *Agent) Stop() {
	a.stopOnce.Do(func() {
		close(a.stopCh)
		a.mu.Lock()
		sessions := make([]*HostSession, 0, len(a.sessions))
		for _, s := range a.sessions {
			sessions = append(sessions, s)
		}
		a.mu.Unlock()
		for _, s := range sessions {
			s.Close("agent stopped")
		}
		if a.discovery != nil {
			a.discovery.Stop()
		}
		if a.sig != nil {
			a.sig.Close()
		}
		if a.directSrv != nil {
			_ = a.directSrv.Close()
		}
		if a.uiSrv != nil {
			_ = a.uiSrv.Close()
		}
	})
}

// ---------- 身份 / 状态访问 ----------

// DeviceID 返回设备识别码。
func (a *Agent) DeviceID() string { return a.deviceID }

// Password 返回当前验证码（仅本地面板与直连认证使用）。
func (a *Agent) Password() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.password
}

// HostName 返回设备名。
func (a *Agent) HostName() string { return a.hostName }

// Config 返回配置快照（只读使用）。
func (a *Agent) Config() *config.Host { return a.cfg }

// Log 返回日志器（供子模块复用）。
func (a *Agent) Log() *slog.Logger { return a.log }

// Monitors 返回显示器列表。
func (a *Agent) Monitors() []protocol.MonitorInfo {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]protocol.MonitorInfo(nil), a.monitors...)
}

// Caps 返回能力集合。
func (a *Agent) Caps() protocol.Capabilities {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.caps
}

// Encoders 暴露编码器探测结果。
func (a *Agent) Encoders() *EncoderSet { return a.encoders }

// RotatePassword 生成新的验证码并通知服务器与本地面板。
func (a *Agent) RotatePassword() string {
	a.mu.Lock()
	a.password = identity.Password(6)
	a.cfg.Device.Password = a.password
	a.mu.Unlock()
	_ = config.Save(configPathFromEnv(), a.cfg)
	a.broadcast("password", map[string]any{"password": a.password})
	if a.sig != nil {
		a.sig.reregister()
	}
	return a.Password()
}

func (a *Agent) setStatus(s string) {
	a.mu.Lock()
	a.status = s
	a.mu.Unlock()
	a.broadcast("status", map[string]any{"status": s})
}

// Status 返回状态描述。
func (a *Agent) Status() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status
}

// Sessions 返回会话摘要。
func (a *Agent) Sessions() []map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]map[string]any, 0, len(a.sessions))
	for id, s := range a.sessions {
		out = append(out, s.Summary(id))
	}
	return out
}

// ---------- 连接请求确认 ----------

// pendingApproval 是一个等待本机用户确认的连接请求。
type pendingApproval struct {
	ID             string
	ControllerName string
	Platform       string
	Mode           string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	decide         func(accept bool, reason string)
	decided        bool
}

// Decide 处理面板上的“同意 / 拒绝”。
func (a *Agent) Decide(requestID string, accept bool, reason string) error {
	a.mu.Lock()
	p := a.pending[requestID]
	if p == nil {
		a.mu.Unlock()
		return fmt.Errorf("请求不存在或已超时")
	}
	if p.decided {
		a.mu.Unlock()
		return fmt.Errorf("请求已处理")
	}
	p.decided = true
	delete(a.pending, requestID)
	a.mu.Unlock()
	p.decide(accept, reason)
	a.broadcast("pending", map[string]any{"requestId": requestID, "accept": accept, "reason": reason})
	return nil
}

// PendingApprovals 返回待确认列表。
func (a *Agent) PendingApprovals() []map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]map[string]any, 0, len(a.pending))
	for _, p := range a.pending {
		out = append(out, map[string]any{
			"requestId": p.ID, "controllerName": p.ControllerName, "platform": p.Platform,
			"mode": p.Mode, "createdAt": p.CreatedAt.UnixMilli(), "expiresAt": p.ExpiresAt.UnixMilli(),
		})
	}
	return out
}

func (a *Agent) requestApproval(id, controller, platform, mode string, timeout time.Duration, decide func(accept bool, reason string)) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	p := &pendingApproval{
		ID: id, ControllerName: controller, Platform: platform, Mode: mode,
		CreatedAt: time.Now(), ExpiresAt: time.Now().Add(timeout), decide: decide,
	}
	a.mu.Lock()
	a.pending[id] = p
	a.mu.Unlock()
	a.broadcast("join.request", map[string]any{
		"requestId": id, "controllerName": controller, "platform": platform,
		"mode": mode, "expiresAt": p.ExpiresAt.UnixMilli(),
	})
	time.AfterFunc(timeout, func() {
		a.mu.Lock()
		cur := a.pending[id]
		if cur == nil {
			a.mu.Unlock()
			return
		}
		delete(a.pending, id)
		a.mu.Unlock()
		if !cur.decided {
			cur.decide(false, "连接请求已超时")
			a.broadcast("pending", map[string]any{"requestId": id, "accept": false, "reason": "timeout"})
		}
	})
}

// ---------- 会话管理 ----------

func (a *Agent) putSession(s *HostSession) {
	a.mu.Lock()
	a.sessions[s.ID] = s
	a.mu.Unlock()
}

func (a *Agent) removeSession(id string) {
	a.mu.Lock()
	delete(a.sessions, id)
	a.mu.Unlock()
	a.broadcast("session", map[string]any{"sessionId": id, "state": "ended"})
}

// GetSession 按 ID 查询会话。
func (a *Agent) GetSession(id string) *HostSession {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.sessions[id]
}

// EndSession 主动结束会话。
func (a *Agent) EndSession(id, reason string) {
	if s := a.GetSession(id); s != nil {
		s.Close(reason)
	}
}

// ---------- 注册信息 ----------

// chooseCodec 根据控制端声明、本机编码能力与配置决定本次会话视频编码。
func (a *Agent) chooseCodec(clientCodecs []string) string {
	pref := strings.ToLower(strings.TrimSpace(a.cfg.Capture.Codec))
	wantH265 := false
	for _, c := range clientCodecs {
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "h265", "hevc", "video/h265":
			wantH265 = true
		}
	}
	hasH265 := a.encoders != nil && a.encoders.SupportsCodec("h265")
	if pref == "h264" {
		return "h264"
	}
	if pref == "h265" {
		if hasH265 && wantH265 {
			return "h265"
		}
		return "h264"
	}
	if hasH265 && wantH265 {
		return "h265"
	}
	return "h264"
}

func (a *Agent) buildCaps() protocol.Capabilities {
	c := protocol.Capabilities{
		H264: true, H265: a.encoders != nil && a.encoders.SupportsCodec("h265"),
		Audio:     a.cfg.Device.AllowAudio && a.cfg.Capture.Audio,
		Clipboard: a.cfg.Device.AllowClipboard, FileTransfer: a.cfg.Device.AllowFileTransfer,
		MultiMonitor: len(a.monitors) > 1, AccessMode: a.cfg.Device.ConfirmMode,
		MaxWidth: a.cfg.Capture.MaxWidth, MaxHeight: a.cfg.Capture.MaxHeight, MaxFPS: a.cfg.Capture.FPS,
	}
	if a.encoders != nil {
		if enc := a.encoders.Preferred(); enc != nil {
			if enc.Hardware {
				c.HardwareCodec = enc.Name
			} else {
				c.HardwareCodec = "none"
			}
		}
	}
	return c
}

func (a *Agent) buildRegister() protocol.HostRegister {
	a.mu.RLock()
	defer a.mu.RUnlock()
	netInfo := a.netInfo
	if a.cfg.Direct.Enabled {
		netInfo.DirectAddr = a.directAddr()
	}
	return protocol.HostRegister{
		DeviceID:        a.deviceID,
		PasswordHash:    protocol.HashPassword(a.deviceID, a.password),
		PasswordVersion: 0,
		Name:            a.hostName,
		OS:              identity.OSName(),
		Version:         version.Version,
		Monitors:        append([]protocol.MonitorInfo(nil), a.monitors...),
		Caps:            a.caps,
		ConfirmMode:     a.cfg.Device.ConfirmMode,
		Network:         netInfo,
		StunStats:       a.stun.Results(),
		HostUIPort:      portOfAddr(a.cfg.UI.Listen),
	}
}

func (a *Agent) directAddr() string {
	host := a.cfg.Direct.PublicHost
	if host == "" {
		host = preferredLocalIP()
	}
	port := portOfAddr(a.cfg.Direct.Listen)
	if port == 0 {
		port = 64410
	}
	return net.JoinHostPort(host, fmt.Sprint(port))
}

// ---------- 事件广播 ----------

func (a *Agent) broadcast(event string, payload any) {
	a.uiEvents.Broadcast(map[string]any{"event": event, "data": payload, "ts": time.Now().UnixMilli()})
}

// ---------- 后台循环 ----------

func (a *Agent) encoderProbeLoop(ctx context.Context) {
	if err := a.encoders.Probe(ctx); err != nil {
		a.log.Warn("编码器探测失败", "error", err)
	}
	a.mu.Lock()
	a.caps = a.buildCaps()
	a.mu.Unlock()
	a.broadcast("caps", a.caps)
	if a.sig != nil {
		a.sig.reregister()
	}
}

func (a *Agent) monitorRefreshLoop(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ms := ListMonitors()
			a.mu.Lock()
			changed := !sameMonitors(a.monitors, ms)
			if changed {
				a.monitors = ms
				a.caps.MultiMonitor = len(ms) > 1
			}
			a.mu.Unlock()
			if changed {
				a.broadcast("monitors", ms)
				if a.sig != nil {
					a.sig.reregister()
				}
			}
		}
	}
}

func (a *Agent) stunProbeLoop(ctx context.Context) {
	interval := time.Duration(a.cfg.ICE.Probe.IntervalSec) * time.Second
	if interval <= 0 {
		interval = 300 * time.Second
	}
	a.probeSTUN(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.probeSTUN(ctx)
		}
	}
}

func (a *Agent) probeSTUN(ctx context.Context) {
	opt := stunx.DefaultProbeOptions(a.cfg.ICE.Probe.TimeoutMS, 3, 8)
	results := stunx.ProbeAll(ctx, a.stun.Servers(), opt)
	a.stun.SetResults(results)
	best := ""
	var rtt float64
	if top := stunx.Top(results, 1); len(top) > 0 {
		best = top[0]
		for _, r := range results {
			if r.URL == best {
				rtt = r.RTTMs
				break
			}
		}
	}
	var mapped string
	if best != "" {
		mapped, _, _ = stunx.ProbeMapped(ctx, best, time.Duration(a.cfg.ICE.Probe.TimeoutMS)*time.Millisecond)
	}
	a.mu.Lock()
	a.netInfo.PreferredStun = best
	a.netInfo.StunRTTMs = rtt
	if mapped != "" {
		if host, _, err := net.SplitHostPort(mapped); err == nil {
			ip := net.ParseIP(host)
			if ip != nil {
				if ip.To4() != nil {
					a.netInfo.PublicIP4 = ip.String()
				} else {
					a.netInfo.PublicIP6 = ip.String()
				}
			}
		}
	}
	a.mu.Unlock()
	a.broadcast("network", map[string]any{"preferredStun": best, "rttMs": rtt, "publicIp": mapped})
	if a.sig != nil {
		a.sig.reregister()
	}
}

// ---------- 服务器会话入口 ----------

// startServerSession 由 signal client 在收到 session.start 时调用。
func (a *Agent) startServerSession(start protocol.SessionStart) {
	ice := start.ICEServers
	if len(ice) == 0 {
		ice = a.localICETunnels()
	}
	s := NewHostSession(a, start.SessionID, start.ControllerName, ice, a.chooseCodec(start.Codecs), func(sig protocol.Signal) {
		if a.sig != nil {
			a.sig.sendSignal(sig)
		}
	})
	a.putSession(s)
	if err := s.Start(); err != nil {
		a.log.Error("会话启动失败", "session", start.SessionID, "error", err)
		s.Close("webrtc start failed")
		a.removeSession(start.SessionID)
		return
	}
	a.broadcast("session", map[string]any{"sessionId": start.SessionID, "state": "started", "controller": start.ControllerName})
}

// localICETunnels 构建本地 ICE 配置（直连模式 / 服务器未下发时使用）。
func (a *Agent) localICETunnels() []protocol.ICEServer {
	servers := stunx.Merge(a.cfg.ICE.StunServers, stunx.DefaultServers)
	if best := stunx.Top(a.stun.Results(), 4); len(best) > 0 {
		servers = best
	}
	out := make([]protocol.ICEServer, 0, len(servers)+len(a.cfg.ICE.ExtraICEServers))
	for _, u := range servers {
		out = append(out, protocol.ICEServer{URLs: []string{u}})
	}
	out = append(out, a.cfg.ICE.ExtraICEServers...)
	return out
}

// ---------- 本地控制面板 / 直连服务 ----------

func (a *Agent) startLocalUI() error {
	mux := http.NewServeMux()
	mux.HandleFunc(protocol.HostWSPath, a.handleUIWS)
	mux.HandleFunc(protocol.APIHostInfo, a.handleHostInfo)
	mux.HandleFunc(protocol.APIHostConfig, a.handleHostConfig)
	mux.HandleFunc(protocol.APIHostDecide, a.handleHostDecide)
	mux.HandleFunc(protocol.APIHostPassword, a.handleHostPassword)
	mux.HandleFunc(protocol.APIHostClip, a.handleHostClipboard)
	mux.HandleFunc(protocol.APIMonitors, a.handleMonitors)
	mux.HandleFunc(protocol.APISessions, a.handleSessions)
	mux.HandleFunc("/host", serveHostPage)
	mux.Handle("/assets/", http.FileServer(http.FS(web.FS())))
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	srv := &http.Server{Addr: a.cfg.UI.Listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	a.uiSrv = srv
	a.log.Info("本地控制面板已启动", "addr", a.cfg.UI.Listen)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.log.Warn("本地控制面板停止", "error", err)
		}
	}()
	return nil
}

func (a *Agent) startDirectServer() error {
	mux := http.NewServeMux()
	mux.HandleFunc(protocol.DirectWSPath, a.handleDirectWS)
	mux.HandleFunc(protocol.APIDiscovery, a.handleDiscoveryHTTP)
	mux.HandleFunc("/", serveDirectIndex)
	mux.Handle("/assets/", http.FileServer(http.FS(web.FS())))
	srv := &http.Server{Addr: a.cfg.Direct.Listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	a.directSrv = srv
	a.log.Info("直连服务已启动（无需服务器）", "addr", a.cfg.Direct.Listen)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.log.Warn("直连服务停止", "error", err)
		}
	}()
	return nil
}

func serveHostPage(w http.ResponseWriter, r *http.Request) {
	data, err := web.ReadFile("host.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func serveDirectIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := web.ReadFile("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

// ---------- 辅助函数 ----------

func configPathFromEnv() string {
	for _, key := range []string{"LINKREMOTE_HOST_CONFIG", "LINKREMOTE_CONFIG"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	return filepath.Join("configs", "host.json")
}

func portOfAddr(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	p, _ := strconv.Atoi(port)
	return p
}

// preferredLocalIP 返回局域网首选 IPv4（无法获取时返回 127.0.0.1）。
func preferredLocalIP() string {
	if ip := outboundIP(); ip != "" {
		return ip
	}
	return "127.0.0.1"
}

func outboundIP() string {
	conn, err := net.Dial("udp4", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return ""
}

func sameMonitors(a, b []protocol.MonitorInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].W != b[i].W || a[i].H != b[i].H || a[i].X != b[i].X || a[i].Y != b[i].Y {
			return false
		}
	}
	return true
}

// jsonBytes 便于事件总线与面板共用。
func jsonBytes(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
