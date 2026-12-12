// DataChannel 应用层帧格式。
//
// 通道划分：
//   - "ctrl"：可靠有序，承载控制指令、质量反馈、剪贴板、文件元数据、统计。
//   - "input"：不可靠无序（maxRetransmits=0, ordered=false），只承载鼠标移动，
//     丢包时由浏览器/被控端直接丢弃旧点，保持低延迟。
//   - "file"：可靠有序，承载文件二进制分块，帧头为 4 字节小端协议号。
package protocol

import (
	"encoding/binary"
	"fmt"
)

// DataChannel 名称常量。
const (
	DCControl = "ctrl"
	DCInput   = "input"
	DCFile    = "file"
)

// DC 消息类型（ctrl 通道，文本 JSON）。
const (
	DCHello         = "hello"          // host->client：设备信息、显示器、编码器
	DCStats         = "stats"          // host->client：编码/发送指标
	DCClientStats   = "client.stats"   // client->host：接收端质量反馈（自适应码率输入）
	DCPing          = "ping"           // client->host
	DCPong          = "pong"           // host->client
	DCClipboard     = "clipboard"      // 双向：文本剪贴板
	DCClipboardReq  = "clipboard.req"  // client->host：请求被控端剪贴板
	DCSettings      = "settings"       // client->host：画质/帧率/屏幕/音频等设置
	DCSettingsAck   = "settings.ack"   // host->client
	DCMonitors      = "monitors"       // host->client：显示器列表刷新
	DCMonitorSelect = "monitor.select" // client->host：切换显示器
	DCNotify        = "notify"         // host->client：提示（权限、错误、会话事件）
	DCKeyframe      = "keyframe"       // client->host：请求关键帧
	DCDisconnect    = "disconnect"     // 双向：结束会话
	DCSessionEnd    = "session.end"    // host->client：被控端主动结束
	DCLatencyProbe  = "latency.probe"  // client->host：应用层延迟探针
	DCLatencyPong   = "latency.pong"   // host->client

	// 文件传输（ctrl 通道元数据 + file 通道二进制分块）。
	DCFileOffer    = "file.offer"  // 双向
	DCFileAccept   = "file.accept" // 双向
	DCFileReject   = "file.reject" // 双向
	DCFileBegin    = "file.begin"  // 双向：开始发送
	DCFileEnd      = "file.end"    // 双向：发送完成
	DCFileDone     = "file.done"   // 双向：接收完成/校验结果
	DCFileCancel   = "file.cancel" // 双向
	DCFileProgress = "file.progress"
)

// DCEnvelope 是 ctrl 通道 JSON 帧的外层结构。
type DCEnvelope struct {
	T string `json:"t"`
	D any    `json:"d,omitempty"`
}

// HelloPayload 描述被控端能力。
type HelloPayload struct {
	DeviceID    string        `json:"deviceId"`
	Name        string        `json:"name"`
	OS          string        `json:"os"`
	Version     string        `json:"version"`
	Monitors    []MonitorInfo `json:"monitors"`
	Caps        Capabilities  `json:"caps"`
	Encoder     string        `json:"encoder"`
	Codec       string        `json:"codec,omitempty"`
	Resolution  string        `json:"resolution"`
	FPS         int           `json:"fps"`
	BitrateKbps int           `json:"bitrateKbps"`
	Audio       bool          `json:"audio"`
}

// SettingsPayload 控制端下发的会话设置。
type SettingsPayload struct {
	Profile        string `json:"profile"` // smooth | balanced | hd | ultra | original | custom
	FPS            int    `json:"fps"`
	ScalePercent   int    `json:"scalePercent"`
	BitrateKbps    int    `json:"bitrateKbps"`
	MaxBitrateKbps int    `json:"maxBitrateKbps"`
	MonitorIndex   int    `json:"monitorIndex"`
	PreferHardware bool   `json:"preferHardware"`
	Audio          bool   `json:"audio"`
	Cursor         bool   `json:"cursor"`
	Adaptive       bool   `json:"adaptive"`
	Codec          string `json:"codec,omitempty"`
	Mode           string `json:"mode,omitempty"`
}

// ClientStatsPayload 是接收端质量反馈，用于被控端自适应码率控制。
type ClientStatsPayload struct {
	RTTMs         float64 `json:"rttMs"`
	JitterMs      float64 `json:"jitterMs"`
	LossPct       float64 `json:"lossPct"`
	FPS           float64 `json:"fps"`
	RecvKbps      float64 `json:"recvKbps"`
	DecodeMs      float64 `json:"decodeMs"`
	DroppedFrames int64   `json:"droppedFrames"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	Path          string  `json:"path"`
}

// ClipboardPayload 剪贴板文本（限制大小，避免巨大文本拖慢通道）。
type ClipboardPayload struct {
	Text     string `json:"text"`
	MimeType string `json:"mimeType,omitempty"`
	TS       int64  `json:"ts,omitempty"`
}

// NotifyPayload 控制端提示。
type NotifyPayload struct {
	Level   string `json:"level"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

// FileMetadata 文件传输元数据。Dir 为 "up" 表示控制端 -> 被控端。
type FileMetadata struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Dir       string `json:"dir"`
	MimeType  string `json:"mimeType,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"`
}

// FileBegin 开始传输：file 通道随后发送二进制分块。
type FileBegin struct {
	ID        string `json:"id"`
	ChunkSize int    `json:"chunkSize"`
	Offset    int64  `json:"offset,omitempty"`
}

// FileProgress 进度回报。
type FileProgress struct {
	ID       string `json:"id"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	SpeedBps int64  `json:"speedBps,omitempty"`
	Dir      string `json:"dir"`
}

// FileDone 完成与校验。
type FileDone struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	SHA256 string `json:"sha256,omitempty"`
	Error  string `json:"error,omitempty"`
}

// FileFrameHeaderLen 是 file 通道每个分块的帧头长度：4 字节小端序号。
const FileFrameHeaderLen = 4

// PackFileFrame 给分块加序号头。序号从 0 递增，接收端据此检测丢块。
func PackFileFrame(seq uint32, data []byte) []byte {
	out := make([]byte, FileFrameHeaderLen+len(data))
	binary.LittleEndian.PutUint32(out[:FileFrameHeaderLen], seq)
	copy(out[FileFrameHeaderLen:], data)
	return out
}

// UnpackFileFrame 解析分块帧头。
func UnpackFileFrame(frame []byte) (seq uint32, data []byte, err error) {
	if len(frame) < FileFrameHeaderLen {
		return 0, nil, fmt.Errorf("file frame too short: %d", len(frame))
	}
	return binary.LittleEndian.Uint32(frame[:FileFrameHeaderLen]), frame[FileFrameHeaderLen:], nil
}

// CursorPayload 远程光标开关。
type CursorPayload struct {
	Visible bool `json:"visible"`
}
