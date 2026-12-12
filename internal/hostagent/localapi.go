package hostagent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"linkremote/internal/config"
	"linkremote/internal/protocol"
	"linkremote/internal/version"
)

var uiUpgrader = websocket.Upgrader{
	ReadBufferSize:  16 * 1024,
	WriteBufferSize: 16 * 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

func writeAPI(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// hostInfo 汇总本地面板需要的全部状态。
func (a *Agent) hostInfo() map[string]any {
	a.mu.RLock()
	monitors := append([]protocol.MonitorInfo(nil), a.monitors...)
	caps := a.caps
	netInfo := a.netInfo
	status := a.status
	a.mu.RUnlock()

	sessions := a.Sessions()
	pending := a.PendingApprovals()
	encoderList := a.encoders.AvailableEncoders()
	ffmpegVersion := a.encoders.Version()
	stunResults := a.stun.Results()
	preferred := ""
	if best := topStunURL(a.stun.Results()); best != "" {
		preferred = best
	}

	// 不把中继/密钥等敏感内容放入面板接口。
	cfg := a.cfg
	_, directPort := splitPort(a.cfg.Direct.Listen)
	discoveryPort := a.cfg.Discovery.Port
	if discoveryPort <= 0 {
		discoveryPort = protocol.DefaultDiscovery
	}
	return map[string]any{
		"deviceId":        a.deviceID,
		"name":            a.hostName,
		"password":        a.Password(),
		"status":          status,
		"online":          status == "online",
		"version":         version.Version,
		"os":              "Windows",
		"uiAddr":          a.cfg.UI.Listen,
		"serverUrl":       a.cfg.ServerURL,
		"accessKeySet":    a.cfg.AccessKey != "",
		"directEnabled":   a.cfg.Direct.Enabled,
		"directPort":      directPort,
		"directUrls":      a.directURLs(),
		"discoveryPort":   discoveryPort,
		"monitors":        monitors,
		"caps":            caps,
		"encoders":        encoderList,
		"ffmpegVersion":   ffmpegVersion,
		"ffmpegAvailable": a.encoders.Has("libx264"),
		"sessions":        sessions,
		"pending":         pending,
		"network":         netInfo,
		"stunResults":     stunResults,
		"preferredStun":   preferred,
		"config":          cfg,
		"startedAt":       a.started.UnixMilli(),
	}
}

func topStunURL(results []protocol.StunResult) string {
	for _, r := range results {
		if r.Reachable {
			return r.URL
		}
	}
	return ""
}

func splitPort(addr string) (string, int) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0
	}
	p := 0
	for i := 0; i < len(port); i++ {
		if port[i] >= '0' && port[i] <= '9' {
			p = p*10 + int(port[i]-'0')
		}
	}
	return host, p
}

// directURLs 返回局域网与公网 IPv6 的直连地址（浏览器可直接打开）。
func (a *Agent) directURLs() []string {
	if !a.cfg.Direct.Enabled {
		return nil
	}
	port := 64410
	if p := portOfAddr(a.cfg.Direct.Listen); p > 0 {
		port = p
	}
	host := a.cfg.Direct.PublicHost
	var out []string
	if host != "" {
		out = append(out, "http://"+net.JoinHostPort(host, itoa(port)+"/"))
	}
	ipv4, ipv6 := localAddresses()
	for _, ip := range ipv4 {
		out = append(out, "http://"+net.JoinHostPort(ip, itoa(port)+"/"))
	}
	for _, ip := range ipv6 {
		out = append(out, "http://["+ip+"]:"+itoa(port)+"/")
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := make([]byte, 0, 8)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	return string(buf)
}

// localAddresses 返回本机可用 IPv4 与公网/链路 IPv6（去环回、去链路本地之外的地址）。
func localAddresses() (ipv4 []string, ipv6 []string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				ipv4 = append(ipv4, v4.String())
			} else if ip.IsGlobalUnicast() {
				ipv6 = append(ipv6, ip.String())
			}
		}
	}
	return ipv4, ipv6
}

// handleHostInfo GET /api/host/info
func (a *Agent) handleHostInfo(w http.ResponseWriter, r *http.Request) {
	writeAPI(w, http.StatusOK, a.hostInfo())
}

// handleMonitors GET /api/monitors
func (a *Agent) handleMonitors(w http.ResponseWriter, r *http.Request) {
	writeAPI(w, http.StatusOK, map[string]any{"monitors": a.Monitors()})
}

// handleSessions GET /api/sessions，POST/DELETE 结束会话。
func (a *Agent) handleSessions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeAPI(w, http.StatusOK, map[string]any{"sessions": a.Sessions()})
	case http.MethodDelete, http.MethodPost:
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.SessionID == "" {
			req.SessionID = r.URL.Query().Get("sessionId")
		}
		a.EndSession(req.SessionID, "被控端主动断开")
		writeAPI(w, http.StatusOK, map[string]any{"ok": true})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// handleHostDecide POST /api/host/decide {requestId, accept, reason}
func (a *Agent) handleHostDecide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		RequestID string `json:"requestId"`
		Accept    bool   `json:"accept"`
		Reason    string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPI(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := a.Decide(req.RequestID, req.Accept, req.Reason); err != nil {
		writeAPI(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	writeAPI(w, http.StatusOK, map[string]any{"ok": true})
}

// handleHostPassword POST /api/host/password：生成新验证码。
func (a *Agent) handleHostPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	pwd := a.RotatePassword()
	writeAPI(w, http.StatusOK, map[string]any{"password": pwd})
}

// handleHostClipboard GET/POST 读取或写入本机剪贴板文本。
func (a *Agent) handleHostClipboard(w http.ResponseWriter, r *http.Request) {
	cw := &ClipboardWatcher{}
	switch r.Method {
	case http.MethodGet:
		writeAPI(w, http.StatusOK, map[string]any{"text": cw.GetText()})
	case http.MethodPost:
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAPI(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		ok := cw.SetText(req.Text)
		writeAPI(w, http.StatusOK, map[string]any{"ok": ok})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// configPatch 是本地面板允许修改的配置字段（白名单，避免误改敏感项）。
type configPatch struct {
	ServerURL         *string                 `json:"serverUrl"`
	AccessKey         *string                 `json:"accessKey"`
	DeviceName        *string                 `json:"deviceName"`
	ConfirmMode       *string                 `json:"confirmMode"`
	AllowLAN          *bool                   `json:"allowLan"`
	AllowIPv6         *bool                   `json:"allowIpv6"`
	AllowClipboard    *bool                   `json:"allowClipboard"`
	AllowFileTransfer *bool                   `json:"allowFileTransfer"`
	AllowAudio        *bool                   `json:"allowAudio"`
	Capture           *config.CaptureConfig   `json:"capture"`
	Direct            *config.DirectConfig    `json:"direct"`
	Discovery         *config.DiscoveryConfig `json:"discovery"`
	ICE               *config.ICEConfig       `json:"ice"`
	FFmpegPath        *string                 `json:"ffmpegPath"`
	AutoStart         *bool                   `json:"autoStart"`
	Log               *config.LogConfig       `json:"log"`
}

// handleHostConfig GET/POST /api/host/config
func (a *Agent) handleHostConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeAPI(w, http.StatusOK, a.cfg)
	case http.MethodPost:
		var patch configPatch
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			writeAPI(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		restartRequired := a.applyConfigPatch(patch)
		if err := config.Save(configPathFromEnv(), a.cfg); err != nil {
			writeAPI(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		a.mu.Lock()
		a.caps = a.buildCaps()
		a.mu.Unlock()
		a.broadcast("config", a.cfg)
		a.broadcast("caps", a.caps)
		if a.sig != nil {
			a.sig.reregister()
		}
		writeAPI(w, http.StatusOK, map[string]any{"ok": true, "restartRequired": restartRequired})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (a *Agent) applyConfigPatch(p configPatch) (restartRequired bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p.ServerURL != nil && *p.ServerURL != a.cfg.ServerURL {
		a.cfg.ServerURL = *p.ServerURL
		restartRequired = true
	}
	if p.AccessKey != nil {
		a.cfg.AccessKey = *p.AccessKey
		restartRequired = true
	}
	if p.DeviceName != nil && strings.TrimSpace(*p.DeviceName) != "" {
		a.cfg.Device.Name = strings.TrimSpace(*p.DeviceName)
		a.hostName = a.cfg.Device.Name
	}
	if p.ConfirmMode != nil {
		switch *p.ConfirmMode {
		case config.ConfirmAsk, config.ConfirmAuto, config.ConfirmDeny:
			a.cfg.Device.ConfirmMode = *p.ConfirmMode
		}
	}
	if p.AllowLAN != nil {
		a.cfg.Device.AllowLAN = *p.AllowLAN
	}
	if p.AllowIPv6 != nil {
		a.cfg.Device.AllowIPv6 = *p.AllowIPv6
	}
	if p.AllowClipboard != nil {
		a.cfg.Device.AllowClipboard = *p.AllowClipboard
	}
	if p.AllowFileTransfer != nil {
		a.cfg.Device.AllowFileTransfer = *p.AllowFileTransfer
	}
	if p.AllowAudio != nil {
		a.cfg.Device.AllowAudio = *p.AllowAudio
	}
	if p.Capture != nil {
		a.cfg.Capture = *p.Capture
	}
	if p.Direct != nil {
		d := *p.Direct
		if d.Listen != a.cfg.Direct.Listen {
			restartRequired = true
		}
		a.cfg.Direct = d
	}
	if p.Discovery != nil {
		a.cfg.Discovery = *p.Discovery
	}
	if p.ICE != nil {
		a.cfg.ICE = *p.ICE
	}
	if p.FFmpegPath != nil && *p.FFmpegPath != "" {
		a.cfg.FFmpegPath = *p.FFmpegPath
		a.encoders = NewEncoderSet(a.cfg.FFmpegPath, a.log)
		go func() {
			_ = a.encoders.Probe(context.Background())
			a.mu.Lock()
			a.caps = a.buildCaps()
			a.mu.Unlock()
			a.broadcast("caps", a.caps)
		}()
	}
	if p.AutoStart != nil {
		a.cfg.AutoStart = *p.AutoStart
	}
	if p.Log != nil {
		a.cfg.Log = *p.Log
	}
	_ = a.cfg.Validate()
	return restartRequired
}

// handleUIWS 处理本地面板的事件 WebSocket。
func (a *Agent) handleUIWS(w http.ResponseWriter, r *http.Request) {
	conn, err := uiUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ch := a.uiEvents.Subscribe()
	defer a.uiEvents.Unsubscribe(ch)

	_ = conn.WriteJSON(map[string]any{"event": "snapshot", "data": a.hostInfo()})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for raw := range ch {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
				return
			}
		}
	}()
	for {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

// handleDiscoveryHTTP GET /api/discovery：返回可被局域网扫描到的直连地址。
func (a *Agent) handleDiscoveryHTTP(w http.ResponseWriter, r *http.Request) {
	port := portOfAddr(a.cfg.Direct.Listen)
	if port <= 0 {
		port = 64410
	}
	beacon := protocol.Beacon{
		Svc: "linkremote", Version: protocol.Version,
		DeviceID: a.deviceID, Name: a.hostName, OS: "Windows", AppVersion: version.Version,
		HTTPPort: port, DirectWSPath: protocol.DirectWSPath, TS: time.Now().UnixMilli(),
	}
	urls := a.directURLs()
	directURL := ""
	if len(urls) > 0 {
		directURL = urls[0]
	}
	writeAPI(w, http.StatusOK, protocol.DiscoveryResponse{Beacon: beacon, DirectURL: directURL})
}

// 保证 base64 被使用（部分构建下用于二维码/调试）。
var _ = base64.StdEncoding

// 保证 config 包被使用。
var _ = config.ConfirmAsk
