// Package config 定义服务器与被控端 Agent 的 JSON 配置、默认值与加载逻辑。
// 所有字段均可选：缺失字段自动使用默认值，便于版本平滑升级。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"linkremote/internal/protocol"
)

// Server 是自建服务器配置。
type Server struct {
	Version   int       `json:"version"`
	Name      string    `json:"name"`
	Listen    string    `json:"listen"`
	PublicURL string    `json:"publicUrl"`
	AccessKey string    `json:"accessKey"`
	TLS       TLSConfig `json:"tls"`
	ICE       ICEConfig `json:"ice"`
	Limits    Limits    `json:"limits"`
	Web       WebConfig `json:"web"`
	Log       LogConfig `json:"log"`
	DataDir   string    `json:"dataDir"`
}

// TLSConfig 用于直连 HTTPS/WSS（生产环境通常由 nginx 终结 TLS）。
type TLSConfig struct {
	Enabled  bool   `json:"enabled"`
	CertFile string `json:"certFile"`
	KeyFile  string `json:"keyFile"`
}

// WebConfig 控制下发给前端的站点信息。
type WebConfig struct {
	Title       string `json:"title"`
	Brand       string `json:"brand"`
	AllowOpen   bool   `json:"allowOpen"`
	DefaultMode string `json:"defaultMode"` // auto | direct | relay
}

// Limits 是服务器资源与超时限制。
type Limits struct {
	MaxDevices      int `json:"maxDevices"`
	MaxSessions     int `json:"maxSessions"`
	JoinTimeoutSec  int `json:"joinTimeoutSec"`
	IdleTimeoutSec  int `json:"idleTimeoutSec"`
	MaxConnPerIP    int `json:"maxConnPerIp"`
	MaxMessageBytes int `json:"maxMessageBytes"`
}

// ICEConfig 是 STUN/TURN 配置，服务器与被控端共用。
type ICEConfig struct {
	StunServers     []string             `json:"stunServers"`
	StunListURL     string               `json:"stunListUrl"`
	Probe           ProbeConfig          `json:"probe"`
	TURN            TURNConfig           `json:"turn"`
	ExtraICEServers []protocol.ICEServer `json:"extraIceServers"`
	PreferDirect    bool                 `json:"preferDirect"`
	ForceRelay      bool                 `json:"forceRelay"`
}

// ProbeConfig 是 STUN 延迟探测参数（用于自动选择延迟最低的服务器）。
type ProbeConfig struct {
	Enabled     bool `json:"enabled"`
	IntervalSec int  `json:"intervalSec"`
	TimeoutMS   int  `json:"timeoutMs"`
	TopN        int  `json:"topN"`
	AutoSelect  bool `json:"autoSelect"`
}

// TURNConfig 是内建 TURN 中继服务器配置（基于 pion/turn，无需额外安装 coturn）。
type TURNConfig struct {
	Enabled     bool     `json:"enabled"`
	ListenUDP   string   `json:"listenUdp"`
	ListenTCP   string   `json:"listenTcp"`
	ListenTLS   string   `json:"listenTls"`
	Realm       string   `json:"realm"`
	Secret      string   `json:"secret"`
	PublicHost  string   `json:"publicHost"`
	ExternalIPs []string `json:"externalIps"`
	TTLSeconds  int      `json:"ttlSeconds"`
	CertFile    string   `json:"certFile"`
	KeyFile     string   `json:"keyFile"`
	PortRange   string   `json:"portRange"`
}

// LogConfig 日志配置。
type LogConfig struct {
	Level  string `json:"level"`
	Format string `json:"format"`
	File   string `json:"file"`
}

// Host 是被控端 Agent 配置。
type Host struct {
	Version    int             `json:"version"`
	ServerURL  string          `json:"serverUrl"`
	AccessKey  string          `json:"accessKey"`
	Device     DeviceConfig    `json:"device"`
	UI         UIConfig        `json:"ui"`
	Direct     DirectConfig    `json:"direct"`
	Discovery  DiscoveryConfig `json:"discovery"`
	Capture    CaptureConfig   `json:"capture"`
	ICE        ICEConfig       `json:"ice"`
	FFmpegPath string          `json:"ffmpegPath"`
	AutoStart  bool            `json:"autoStart"`
	Tray       bool            `json:"tray"`
	Log        LogConfig       `json:"log"`
}

// DeviceConfig 是本机身份与安全策略。
type DeviceConfig struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Password          string `json:"password"`
	ConfirmMode       string `json:"confirmMode"`
	AutoAcceptSec     int    `json:"autoAcceptSec"`
	MaxSessions       int    `json:"maxSessions"`
	AllowLAN          bool   `json:"allowLan"`
	AllowIPv6         bool   `json:"allowIpv6"`
	AllowClipboard    bool   `json:"allowClipboard"`
	AllowFileTransfer bool   `json:"allowFileTransfer"`
	AllowAudio        bool   `json:"allowAudio"`
}

// UIConfig 是本地面板监听地址（仅绑定 127.0.0.1，避免验证码泄露到局域网）。
type UIConfig struct {
	Listen string `json:"listen"`
}

// DirectConfig 是局域网 / 公网 IPv6 直连服务监听地址。
type DirectConfig struct {
	Enabled    bool   `json:"enabled"`
	Listen     string `json:"listen"`
	AutoAccept bool   `json:"autoAccept"`
	PublicHost string `json:"publicHost"`
	MaxKbps    int    `json:"maxKbps"`
}

// DiscoveryConfig 是局域网 UDP 广播发现。
type DiscoveryConfig struct {
	Enabled     bool `json:"enabled"`
	Port        int  `json:"port"`
	IntervalSec int  `json:"intervalSec"`
}

// CaptureConfig 是采集与编码参数。
type CaptureConfig struct {
	Monitor          int    `json:"monitor"`
	FPS              int    `json:"fps"`
	Quality          string `json:"quality"`
	ScalePercent     int    `json:"scalePercent"`
	MaxWidth         int    `json:"maxWidth"`
	MaxHeight        int    `json:"maxHeight"`
	BitrateKbps      int    `json:"bitrateKbps"`
	MinBitrateKbps   int    `json:"minBitrateKbps"`
	MaxBitrateKbps   int    `json:"maxBitrateKbps"`
	Encoder          string `json:"encoder"`
	Codec            string `json:"codec"` // auto | h264 | h265（H.265 需要控制端支持解码）
	Method           string `json:"method"`
	Cursor           bool   `json:"cursor"`
	Audio            bool   `json:"audio"`
	AudioDevice      string `json:"audioDevice"`
	Adaptive         bool   `json:"adaptive"`
	LowLatency       bool   `json:"lowLatency"`
	KeyframeSec      int    `json:"keyframeSec"`
	CaptureTimeoutMS int    `json:"captureTimeoutMs"`
}

const (
	// ConfirmAsk 表示连接前需要被控端用户确认。
	ConfirmAsk = "ask"
	// ConfirmAuto 表示自动接受（仅建议在可信局域网内使用）。
	ConfirmAuto = "auto"
	// ConfirmDeny 表示拒绝所有连接（仅本机控制）。
	ConfirmDeny = "deny"
)

// DefaultLog 默认日志配置。
func DefaultLog() LogConfig { return LogConfig{Level: "info", Format: "text"} }

// DefaultProbe 默认 STUN 探测参数。
func DefaultProbe() ProbeConfig {
	return ProbeConfig{Enabled: true, IntervalSec: 300, TimeoutMS: 800, TopN: 4, AutoSelect: true}
}

// DefaultServer 返回可直接运行的自建服务器默认配置。
func DefaultServer() Server {
	return Server{
		Version: 1,
		Name:    "LinkRemote Server",
		Listen:  "0.0.0.0:8080",
		TLS:     TLSConfig{},
		ICE: ICEConfig{
			StunServers: nil, // 空 => 使用内置公共 STUN 列表
			StunListURL: "https://gist.githubusercontent.com/mondain/b0ec1cf5f60ae726202e/raw",
			Probe:       DefaultProbe(),
			TURN: TURNConfig{
				Enabled:    true,
				ListenUDP:  "0.0.0.0:3478",
				ListenTCP:  "0.0.0.0:3478",
				ListenTLS:  "0.0.0.0:5349",
				Realm:      "linkremote",
				Secret:     "", // 空 => 启动时随机生成
				TTLSeconds: 3600,
			},
			PreferDirect: true,
		},
		Limits: Limits{MaxDevices: 256, MaxSessions: 8, JoinTimeoutSec: 30, IdleTimeoutSec: 120, MaxConnPerIP: 32, MaxMessageBytes: 1 << 20},
		Web:    WebConfig{Title: "互连远程", Brand: "LinkRemote", AllowOpen: false, DefaultMode: "auto"},
		Log:    DefaultLog(),
	}
}

// DefaultHost 返回可直接运行（配合默认服务器）的被控端配置。
func DefaultHost() Host {
	return Host{
		Version:   1,
		ServerURL: "ws://127.0.0.1:8080/ws",
		Device: DeviceConfig{
			ConfirmMode:       ConfirmAsk,
			MaxSessions:       1,
			AllowLAN:          true,
			AllowIPv6:         true,
			AllowClipboard:    true,
			AllowFileTransfer: true,
			AllowAudio:        true,
		},
		UI:        UIConfig{Listen: "127.0.0.1:64400"},
		Direct:    DirectConfig{Enabled: true, Listen: "0.0.0.0:64410", AutoAccept: false, MaxKbps: 50000},
		Discovery: DiscoveryConfig{Enabled: true, Port: protocol.DefaultDiscovery, IntervalSec: 5},
		Capture: CaptureConfig{
			Monitor: 0, FPS: 60, Quality: "balanced", ScalePercent: 100,
			MaxWidth: 2560, MaxHeight: 1440,
			BitrateKbps: 6000, MinBitrateKbps: 800, MaxBitrateKbps: 20000,
			Encoder: "auto", Method: "auto", Cursor: true, Audio: false,
			Adaptive: true, LowLatency: true, KeyframeSec: 2, CaptureTimeoutMS: 5000,
		},
		ICE: ICEConfig{
			StunListURL:  "https://gist.githubusercontent.com/mondain/b0ec1cf5f60ae726202e/raw",
			Probe:        DefaultProbe(),
			PreferDirect: true,
		},
		FFmpegPath: "ffmpeg",
		AutoStart:  true,
		Tray:       true,
		Log:        DefaultLog(),
	}
}

// LoadServer 读取服务器配置：先应用默认值，再覆盖文件中出现的字段。
func LoadServer(path string) (*Server, error) {
	cfg := DefaultServer()
	if err := loadInto(path, &cfg); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadHost 读取被控端配置。
func LoadHost(path string) (*Host, error) {
	cfg := DefaultHost()
	if err := loadInto(path, &cfg); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func loadInto(path string, dst any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config %s: %w", path, err)
	}
	if len(b) == 0 {
		return fmt.Errorf("config %s is empty", path)
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("parse config %s: %w", path, err)
	}
	return nil
}

// Save 原子写入配置文件（先写临时文件再重命名）。
func Save(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Validate 校验服务器配置。
func (s *Server) Validate() error {
	if err := validateListen(s.Listen); err != nil {
		return fmt.Errorf("server listen: %w", err)
	}
	if s.Limits.MaxDevices <= 0 {
		s.Limits.MaxDevices = 256
	}
	if s.Limits.MaxSessions <= 0 {
		s.Limits.MaxSessions = 8
	}
	if s.Limits.JoinTimeoutSec <= 0 {
		s.Limits.JoinTimeoutSec = 30
	}
	if s.Limits.JoinTimeoutSec > 300 {
		return errors.New("limits.joinTimeoutSec must be <= 300")
	}
	if s.ICE.TURN.Enabled {
		if err := validateListen(s.ICE.TURN.ListenUDP); err != nil {
			return fmt.Errorf("turn udp: %w", err)
		}
		if s.ICE.TURN.ListenTCP != "" {
			if err := validateListen(s.ICE.TURN.ListenTCP); err != nil {
				return fmt.Errorf("turn tcp: %w", err)
			}
		}
		if s.ICE.TURN.Realm == "" {
			s.ICE.TURN.Realm = "linkremote"
		}
		if s.ICE.TURN.TTLSeconds <= 0 {
			s.ICE.TURN.TTLSeconds = 3600
		}
	}
	if s.ICE.Probe.TimeoutMS <= 0 {
		s.ICE.Probe.TimeoutMS = 800
	}
	if s.ICE.Probe.IntervalSec <= 0 {
		s.ICE.Probe.IntervalSec = 300
	}
	if s.ICE.Probe.TopN <= 0 {
		s.ICE.Probe.TopN = 4
	}
	return nil
}

// Validate 校验被控端配置。
func (h *Host) Validate() error {
	if h.ServerURL != "" {
		u, err := url.Parse(h.ServerURL)
		if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") {
			return fmt.Errorf("serverUrl must be ws:// or wss://, got %q", h.ServerURL)
		}
	}
	if err := validateListen(h.UI.Listen); err != nil {
		return fmt.Errorf("ui listen: %w", err)
	}
	if h.Direct.Enabled {
		if err := validateListen(h.Direct.Listen); err != nil {
			return fmt.Errorf("direct listen: %w", err)
		}
	}
	switch h.Device.ConfirmMode {
	case ConfirmAsk, ConfirmAuto, ConfirmDeny:
	default:
		return fmt.Errorf("device.confirmMode must be ask/auto/deny, got %q", h.Device.ConfirmMode)
	}
	c := &h.Capture
	switch strings.ToLower(strings.TrimSpace(c.Codec)) {
	case "h264", "h265":
		c.Codec = strings.ToLower(strings.TrimSpace(c.Codec))
	default:
		c.Codec = "auto"
	}
	if c.FPS <= 0 {
		c.FPS = 60
	}
	if c.FPS > 240 {
		return errors.New("capture.fps must be <= 240")
	}
	if c.MinBitrateKbps <= 0 {
		c.MinBitrateKbps = 800
	}
	if c.MaxBitrateKbps <= 0 {
		c.MaxBitrateKbps = 20000
	}
	if c.BitrateKbps < c.MinBitrateKbps {
		c.BitrateKbps = c.MinBitrateKbps
	}
	if c.BitrateKbps > c.MaxBitrateKbps {
		c.BitrateKbps = c.MaxBitrateKbps
	}
	if c.MaxWidth <= 0 {
		c.MaxWidth = 2560
	}
	if c.MaxHeight <= 0 {
		c.MaxHeight = 1440
	}
	if c.KeyframeSec <= 0 || c.KeyframeSec > 10 {
		c.KeyframeSec = 2
	}
	if c.CaptureTimeoutMS <= 0 {
		c.CaptureTimeoutMS = 5000
	}
	if h.Device.MaxSessions <= 0 {
		h.Device.MaxSessions = 1
	}
	if h.ICE.Probe.TimeoutMS <= 0 {
		h.ICE.Probe.TimeoutMS = 800
	}
	if h.ICE.Probe.TopN <= 0 {
		h.ICE.Probe.TopN = 4
	}
	return nil
}

func validateListen(addr string) error {
	if strings.TrimSpace(addr) == "" {
		return errors.New("empty listen address")
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return err
	}
	return nil
}
