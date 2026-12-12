// Package protocol 定义 LinkRemote 全部进程间通信的线上协议（信令 / 直连 / DataChannel）。
//
// 协议版本 Version 变化时，旧客户端会在握手阶段收到 version_mismatch 错误。
// JSON 字段保持稳定，新增字段必须可选，删除字段需同时提升 Version。
package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 协议版本与固定路径。端口和路径属于对外契约，客户端与服务器必须一致。
const (
	Version = 1

	WSPath          = "/ws"        // 服务器信令 WebSocket
	HostUIPath      = "/host"      // 被控端本地控制面板页面
	HostWSPath      = "/host/ws"   // 本地面板事件 WebSocket
	DirectWSPath    = "/direct/ws" // 被控端直连（局域网 / 公网 IPv6）WebRTC 信令
	DirectHTTPPath  = "/"          // 直连模式下被控端托管的控制端 UI
	APIDiscovery    = "/api/discovery"
	APIMonitors     = "/api/monitors"
	APIDevices      = "/api/devices"
	APIIce          = "/api/ice"
	APIHealth       = "/api/health"
	APIHostInfo     = "/api/host/info"
	APIHostConfig   = "/api/host/config"
	APIHostDecide   = "/api/host/decide"
	APIHostPassword = "/api/host/password"
	APIHostClip     = "/api/host/clipboard"
	APISessions     = "/api/sessions"
	APIFiles        = "/api/files"

	DefaultServerPort      = 8080  // 自建服务器 HTTP/WS 端口
	DefaultHostUIPort      = 64400 // 被控端面板 + 直连 UI 端口（局域网 / IPv6 直连时使用）
	DefaultDiscoveryBeacon = 64402 // 被控端 beacon 广播端口（控制器监听；避免与本机 host 的查询端口冲突）
	DefaultDiscovery       = 64401 // 局域网 UDP 广播发现端口
)

// Role 标识连接方角色。
type Role string

// 角色常量。
const (
	RoleHost       Role = "host"       // 被控端（运行 ffmpeg 采集编码 + 输入注入）
	RoleController Role = "controller" // 控制端（浏览器 / Electron / Android WebView）
)

// MessageType 是 Envelope.Type 的类型别名。
type MessageType = string

// 信令消息类型。所有消息都包在 Envelope 中。
const (
	MsgHello   MessageType = "hello"   // C->S：角色 + 访问密钥 + 平台
	MsgWelcome MessageType = "welcome" // S->C：欢迎 + ICE 配置
	MsgError   MessageType = "error"   // 双向：错误
	MsgNotice  MessageType = "notice"  // S->C：普通提示
	MsgPing    MessageType = "ping"    // 双向心跳
	MsgPong    MessageType = "pong"    // 双向心跳回应

	MsgHostRegister   MessageType = "host.register"   // host->S：注册/更新设备
	MsgHostRegistered MessageType = "host.registered" // S->host：注册成功
	MsgHostOffline    MessageType = "host.offline"    // S->C：设备离线
	MsgDeviceList     MessageType = "device.list"     // S->C：设备列表
	MsgDeviceUpdate   MessageType = "device.update"   // S->C：单台设备变化
	MsgHostStats      MessageType = "host.stats"      // host->S：本端运行指标

	MsgJoin         MessageType = "join"          // C->S：请求连接
	MsgJoinRequest  MessageType = "join.request"  // S->host：连接请求（待用户确认）
	MsgJoinDecision MessageType = "join.decision" // host->S：同意 / 拒绝
	MsgJoinResult   MessageType = "join.result"   // S->C：请求结果 + ICE 配置
	MsgSessionStart MessageType = "session.start" // S->host：开始建立 WebRTC
	MsgSessionEnded MessageType = "session.ended" // S->C：会话结束
	MsgHangup       MessageType = "hangup"        // 双向：挂断
	MsgSignal       MessageType = "signal"        // 双向：SDP / ICE 转发
	MsgICEConfig    MessageType = "ice.config"    // S->C：刷新 ICE 配置

	MsgDirectAuth       MessageType = "direct.auth"        // C->host(直连)：密码认证
	MsgDirectAuthResult MessageType = "direct.auth.result" // host->C
	MsgHostEvent        MessageType = "host.event"         // host->本地面板：事件推送
)

// Envelope 是唯一的外层消息格式。
type Envelope struct {
	V    int             `json:"v"`
	Type MessageType     `json:"type"`
	ID   string          `json:"id,omitempty"` // 请求关联 ID（可选）
	TS   int64           `json:"ts,omitempty"` // Unix 毫秒
	Data json.RawMessage `json:"data,omitempty"`
}

// NewEnvelope 构造带数据的消息。
func NewEnvelope(typ MessageType, payload any) (Envelope, error) {
	env := Envelope{V: Version, Type: typ, TS: time.Now().UnixMilli()}
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return env, fmt.Errorf("marshal %s payload: %w", typ, err)
		}
		env.Data = b
	}
	return env, nil
}

// MustEnvelope 仅用于已知不会失败的静态负载（内部固定结构）。
func MustEnvelope(typ MessageType, payload any) Envelope {
	env, err := NewEnvelope(typ, payload)
	if err != nil {
		panic(err)
	}
	return env
}

// DecodeData 把 Envelope.Data 解码到具体类型。
func DecodeData[T any](env Envelope) (T, error) {
	var out T
	if len(env.Data) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(env.Data, &out); err != nil {
		return out, fmt.Errorf("decode %s payload: %w", env.Type, err)
	}
	return out, nil
}

// Marshal 序列化 Envelope。
func Marshal(env Envelope) ([]byte, error) { return json.Marshal(env) }

// HashPassword 用设备 ID 作为盐，对明文验证码做 SHA-256。
// 服务器只保存/比对哈希，直连模式下被控端本地比对明文。
func HashPassword(deviceID, password string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(deviceID) + ":" + strings.TrimSpace(password)))
	return hex.EncodeToString(sum[:])
}

// NormalizeDeviceID 去除空格、统一大写（识别码展示为 9 位数字，但允许自定义）。
func NormalizeDeviceID(id string) string {
	return strings.ToUpper(strings.TrimSpace(id))
}

// ---------- 通用结构 ----------

// ICEServer 对应浏览器 RTCIceServer 与 Pion 的 ICE server 配置。
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// StunResult 是被控端 STUN 测速结果（控制端只读展示与配置选择使用）。
type StunResult struct {
	URL       string  `json:"url"`
	RTTMs     float64 `json:"rttMs"`
	Reachable bool    `json:"reachable"`
	Samples   int     `json:"samples,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// MonitorInfo 描述一台显示器（虚拟桌面绝对坐标）。
type MonitorInfo struct {
	Index   int    `json:"index"`
	Name    string `json:"name,omitempty"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Primary bool   `json:"primary"`
	Scale   int    `json:"scale,omitempty"` // DPI 百分比，例如 150
}

// Capabilities 是被控端能力集合，控制端据此启用对应按钮。
type Capabilities struct {
	H264          bool   `json:"h264"`
	H265          bool   `json:"h265,omitempty"`
	Audio         bool   `json:"audio"`
	Clipboard     bool   `json:"clipboard"`
	FileTransfer  bool   `json:"fileTransfer"`
	MultiMonitor  bool   `json:"multiMonitor"`
	HardwareCodec string `json:"hardwareCodec,omitempty"` // nvenc / amf / qsv / none
	MaxWidth      int    `json:"maxWidth,omitempty"`
	MaxHeight     int    `json:"maxHeight,omitempty"`
	MaxFPS        int    `json:"maxFps,omitempty"`
	AccessMode    string `json:"accessMode,omitempty"` // ask / auto / deny
}

// NetworkInfo 是被控端网络概况（用于 UI 展示与路径判断）。
type NetworkInfo struct {
	PublicIP4     string  `json:"publicIp4,omitempty"`
	PublicIP6     string  `json:"publicIp6,omitempty"`
	PreferredStun string  `json:"preferredStun,omitempty"`
	StunRTTMs     float64 `json:"stunRttMs,omitempty"`
	NATType       string  `json:"natType,omitempty"`
	DirectAddr    string  `json:"directAddr,omitempty"` // 如 192.168.1.8:64400 或 [2408::1]:64400
}

// ---------- 握手 ----------

// Hello 是 WebSocket 建立后的第一条消息。
type Hello struct {
	Role          Role   `json:"role"`
	Version       int    `json:"version"`
	AccessKey     string `json:"accessKey,omitempty"` // 服务器访问密钥
	Platform      string `json:"platform,omitempty"`  // windows / macos / linux / android / web
	ClientName    string `json:"clientName,omitempty"`
	ClientVersion string `json:"clientVersion,omitempty"`
	DeviceID      string `json:"deviceId,omitempty"` // host 常用
}

// Welcome 是服务器握手响应。
type Welcome struct {
	ServerName        string      `json:"serverName"`
	Version           int         `json:"version"`
	ProtocolVersion   int         `json:"protocolVersion"`
	AccessKeyRequired bool        `json:"accessKeyRequired"`
	ICEServers        []ICEServer `json:"iceServers,omitempty"`
	StunServers       []string    `json:"stunServers,omitempty"`
	PreferredStun     string      `json:"preferredStun,omitempty"`
	Features          []string    `json:"features,omitempty"`
	ServerTime        int64       `json:"serverTime"`
}

// ErrorPayload 统一错误格式。
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

// Notice 平台提示。
type Notice struct {
	Level   string `json:"level"` // info / warn / update
	Message string `json:"message"`
	URL     string `json:"url,omitempty"`
}

// ---------- 设备注册 ----------

// HostRegister 由被控端上报。PasswordHash 只用于服务器侧校验，绝不下发给控制端。
type HostRegister struct {
	DeviceID        string        `json:"deviceId"`
	PasswordHash    string        `json:"passwordHash"`
	PasswordVersion int           `json:"passwordVersion"`
	Name            string        `json:"name"`
	OS              string        `json:"os"`
	Version         string        `json:"version"`
	Monitors        []MonitorInfo `json:"monitors"`
	Caps            Capabilities  `json:"caps"`
	ConfirmMode     string        `json:"confirmMode"` // ask | auto | deny
	Network         NetworkInfo   `json:"network"`
	StunStats       []StunResult  `json:"stunStats,omitempty"`
	HostUIPort      int           `json:"hostUiPort,omitempty"`
}

// Device 是服务器设备列表中向下发的设备信息。
type Device struct {
	DeviceID    string        `json:"deviceId"`
	Name        string        `json:"name"`
	OS          string        `json:"os"`
	Version     string        `json:"version"`
	Online      bool          `json:"online"`
	LastSeen    int64         `json:"lastSeen"`
	Monitors    []MonitorInfo `json:"monitors"`
	Caps        Capabilities  `json:"caps"`
	ConfirmMode string        `json:"confirmMode"`
	Network     NetworkInfo   `json:"network"`
	Connecting  int           `json:"connecting"` // 当前会话数
}

// DeviceList 设备列表全量消息。
type DeviceList struct {
	Devices []Device `json:"devices"`
}

// HostRegistered 注册成功回执。
type HostRegistered struct {
	DeviceID      string      `json:"deviceId"`
	ICEServers    []ICEServer `json:"iceServers,omitempty"`
	PreferredStun string      `json:"preferredStun,omitempty"`
}

// ---------- 连接请求 ----------

// Join 控制端请求连接。
type Join struct {
	DeviceID   string   `json:"deviceId"`
	Password   string   `json:"password"`
	ClientName string   `json:"clientName"`
	Platform   string   `json:"platform"`
	Mode       string   `json:"mode,omitempty"` // control | assist | share
	RequestID  string   `json:"requestId,omitempty"`
	Codecs     []string `json:"codecs,omitempty"` // 控制端支持/偏好的视频编码：h265,h264
}

// JoinRequest 服务器转发给被控端的连接请求（可被拒绝/超时）。
type JoinRequest struct {
	RequestID          string   `json:"requestId"`
	DeviceID           string   `json:"deviceId"`
	ControllerName     string   `json:"controllerName"`
	ControllerPlatform string   `json:"controllerPlatform"`
	Mode               string   `json:"mode,omitempty"`
	Codecs             []string `json:"codecs,omitempty"`
	ExpiresAt          int64    `json:"expiresAt,omitempty"`
}

// JoinDecision 被控端决定。
type JoinDecision struct {
	RequestID string `json:"requestId"`
	Accept    bool   `json:"accept"`
	Reason    string `json:"reason,omitempty"`
}

// HostBrief 是控制端可展示的被控端摘要。
type HostBrief struct {
	DeviceID string        `json:"deviceId"`
	Name     string        `json:"name"`
	OS       string        `json:"os"`
	Version  string        `json:"version"`
	Monitors []MonitorInfo `json:"monitors"`
	Caps     Capabilities  `json:"caps"`
	Network  NetworkInfo   `json:"network"`
}

// JoinResult 控制端收到连接请求结果。
type JoinResult struct {
	RequestID     string      `json:"requestId"`
	Accepted      bool        `json:"accepted"`
	Reason        string      `json:"reason,omitempty"`
	SessionID     string      `json:"sessionId,omitempty"`
	Host          *HostBrief  `json:"host,omitempty"`
	ICEServers    []ICEServer `json:"iceServers,omitempty"`
	PreferredStun string      `json:"preferredStun,omitempty"`
	ExpiresAt     int64       `json:"expiresAt,omitempty"`
}

// SessionStart 服务器通知被控端创建 PeerConnection。
type SessionStart struct {
	SessionID          string      `json:"sessionId"`
	ControllerName     string      `json:"controllerName"`
	ControllerPlatform string      `json:"controllerPlatform"`
	Mode               string      `json:"mode,omitempty"`
	Codecs             []string    `json:"codecs,omitempty"`
	ICEServers         []ICEServer `json:"iceServers,omitempty"`
	PreferredStun      string      `json:"preferredStun,omitempty"`
}

// ICECandidate 与浏览器 RTCIceCandidateInit 对齐。
type ICECandidate struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdpMid,omitempty"`
	SDPMLineIndex    *uint16 `json:"sdpMLineIndex,omitempty"`
	UsernameFragment *string `json:"usernameFragment,omitempty"`
}

// Signal 承载 SDP 与 ICE 候选。Kind 取值：
// offer / answer / candidate / candidate.remove / renegotiate / bye
type Signal struct {
	SessionID string        `json:"sessionId"`
	Kind      string        `json:"kind"`
	SDP       string        `json:"sdp,omitempty"`
	Candidate *ICECandidate `json:"candidate,omitempty"`
	MID       string        `json:"mid,omitempty"`
	Reason    string        `json:"reason,omitempty"`
}

// Hangup 任一方向挂断。
type Hangup struct {
	SessionID string `json:"sessionId"`
	Reason    string `json:"reason,omitempty"`
}

// SessionEnded 服务器通知控制端/被控端会话已结束。
type SessionEnded struct {
	SessionID string `json:"sessionId"`
	Reason    string `json:"reason,omitempty"`
}

// HostStats 被控端上报的运行指标（服务器仅用于会话管理，不持久化）。
type HostStats struct {
	SessionID   string  `json:"sessionId"`
	Path        string  `json:"path,omitempty"` // direct / p2p / relay
	Encoder     string  `json:"encoder,omitempty"`
	Codec       string  `json:"codec,omitempty"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	FPS         float64 `json:"fps,omitempty"`
	BitrateKbps float64 `json:"bitrateKbps,omitempty"`
	EncodeMs    float64 `json:"encodeMs,omitempty"`
	RTTMs       float64 `json:"rttMs,omitempty"`
	LossPct     float64 `json:"lossPct,omitempty"`
	UpdatedAt   int64   `json:"updatedAt,omitempty"`
}

// ---------- 直连 (局域网 / IPv6) ----------

// DirectAuth 直连模式下控制端发起的密码认证。
type DirectAuth struct {
	Password   string   `json:"password"`
	ClientName string   `json:"clientName,omitempty"`
	Platform   string   `json:"platform,omitempty"`
	RequestID  string   `json:"requestId,omitempty"`
	Mode       string   `json:"mode,omitempty"`
	Codecs     []string `json:"codecs,omitempty"`
}

// DirectAuthResult 直连认证结果；通过后直接开始 WebRTC 协商。
type DirectAuthResult struct {
	OK               bool        `json:"ok"`
	Reason           string      `json:"reason,omitempty"`
	SessionID        string      `json:"sessionId,omitempty"`
	Host             *HostBrief  `json:"host,omitempty"`
	ICEServers       []ICEServer `json:"iceServers,omitempty"`
	PreferredStun    string      `json:"preferredStun,omitempty"`
	RequiresApproval bool        `json:"requiresApproval,omitempty"`
}

// Beacon 局域网 UDP 广播发现包（桌面端 / Android 原生端使用）。
type Beacon struct {
	Svc          string `json:"svc"` // 固定 "linkremote"
	Version      int    `json:"version"`
	DeviceID     string `json:"deviceId"`
	Name         string `json:"name,omitempty"`
	OS           string `json:"os,omitempty"`
	AppVersion   string `json:"appVersion,omitempty"`
	HTTPPort     int    `json:"httpPort"`
	DirectWSPath string `json:"directWsPath"`
	TS           int64  `json:"ts"`
}

// DiscoveryResponse 是 HTTP 发现接口返回（浏览器无法 UDP 时可用同网段扫描）。
type DiscoveryResponse struct {
	Beacon
	DirectURL string `json:"directUrl"`
}
