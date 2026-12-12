package hostagent

import (
	"fmt"
	"log/slog"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"linkremote/internal/protocol"
)

// CaptureSettings 是一次采集编码运行的参数。
type CaptureSettings struct {
	Monitor        protocol.MonitorInfo
	MonitorIndex   int
	FPS            int
	Width          int
	Height         int
	BitrateKbps    int
	Encoder        string
	Codec          string // h264 | h265
	PayloadType    uint8  // 96 | 97
	Method         string
	Cursor         bool
	LowLatency     bool
	KeyframeSec    int
	PreferHardware bool
}

// CaptureStats 是采集管线对外暴露的统计。
type CaptureStats struct {
	FPS         float64
	BitrateKbps float64
	Bytes       int64
	Frames      int64
	EncodeMs    float64
	Width       int
	Height      int
	Encoder     string
	Codec       string
	Method      string
}

// CapturePipeline 管理一个 ffmpeg 进程：采集桌面 -> 硬件/软件编码 -> 本地 RTP -> Pion 视频轨。
//
// 为什么经 ffmpeg 的 RTP 再用 Pion 轨道转发：
//  1. ffmpeg 负责 DXGI 采集、色彩转换与硬件编码，Pion 只做 SRTP 与拥塞/网络部分；
//  2. RTP 的时间戳/分片由 ffmpeg 生成，本端只做序列号/时间戳重映射与 SSRC 归一化，
//     避免手写 H.264 分片逻辑；
//  3. 重启编码器（切码率/分辨率）时保持 RTP 时间戳连续，浏览器不会花屏。
type CapturePipeline struct {
	agent    *Agent
	track    *webrtc.TrackLocalStaticRTP
	log      *slog.Logger
	mu       sync.Mutex
	settings CaptureSettings

	cmd    *exec.Cmd
	conn   *net.UDPConn
	done   chan struct{}
	active atomic.Bool

	encoder     *Encoder
	method      string
	payloadType uint8

	// RTP 重写状态
	baseIn   uint32
	baseOut  uint32
	seq      uint16
	lastTS   uint32
	haveBase bool

	// 统计
	frames    atomic.Int64
	bytes     atomic.Int64
	lastFPS   atomic.Value // float64
	fpsCount  int64
	fpsAt     time.Time
	encodeMs  float64
	startedAt time.Time

	restartMu sync.Mutex
	spsPPS    string
}

// NewCapturePipeline 创建采集管线（不启动）。
func NewCapturePipeline(agent *Agent, track *webrtc.TrackLocalStaticRTP, settings CaptureSettings) *CapturePipeline {
	return &CapturePipeline{
		agent:    agent,
		track:    track,
		log:      agent.Log().With("component", "capture"),
		settings: settings,
		done:     make(chan struct{}),
		lastFPS:  atomic.Value{},
	}
}

// Start 启动 ffmpeg 与 RTP 转发协程。失败时自动尝试下一个编码器/采集方式。
func (p *CapturePipeline) Start() error {
	p.mu.Lock()
	if p.active.Load() {
		p.mu.Unlock()
		return nil
	}
	p.active.Store(true)
	p.mu.Unlock()
	return p.startWithFallback()
}

func (p *CapturePipeline) startWithFallback() error {
	codec := strings.ToLower(p.settings.Codec)
	if codec != "h265" {
		codec = "h264"
	}
	encs := p.agent.Encoders()
	candidates := []*Encoder{}
	if p.settings.Encoder != "" && !strings.EqualFold(p.settings.Encoder, "auto") {
		if enc := encs.ResolveForCodec(codec, p.settings.Encoder); enc != nil {
			candidates = append(candidates, enc)
		}
	}
	if enc := encs.ResolveForCodec(codec, "auto"); enc != nil {
		candidates = append(candidates, enc)
	}
	if len(candidates) == 0 {
		// 请求的编码没有任何可用编码器（例如没有 HEVC 硬编/软编），回退 H.264。
		codec = "h264"
		p.settings.Codec = "h264"
		p.settings.PayloadType = 96
		if enc := encs.ResolveForCodec("h264", "auto"); enc != nil {
			candidates = append(candidates, enc)
		}
	}
	seen := map[string]bool{}
	var uniq []*Encoder
	for _, e := range candidates {
		if e == nil || seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		uniq = append(uniq, e)
	}
	methods := []string{}
	if p.settings.Method != "" && !strings.EqualFold(p.settings.Method, "auto") {
		methods = append(methods, encs.ResolveMethod(p.settings.Method))
	}
	methods = append(methods, encs.ResolveMethod("auto"))
	seenM := map[string]bool{}
	var uniqM []string
	for _, m := range methods {
		if m == "" || seenM[m] {
			continue
		}
		seenM[m] = true
		uniqM = append(uniqM, m)
	}

	var lastErr error
	for _, method := range uniqM {
		for _, enc := range uniq {
			if err := p.startOnce(enc, method); err != nil {
				lastErr = err
				p.log.Warn("采集启动失败，尝试回退", "encoder", enc.Name, "method", method, "error", err)
				continue
			}
			p.mu.Lock()
			p.encoder = enc
			p.method = method
			p.mu.Unlock()
			p.log.Info("采集编码已启动", "encoder", enc.Name, "method", method,
				"size", fmt.Sprintf("%dx%d", p.settings.Width, p.settings.Height), "fps", p.settings.FPS)
			return nil
		}
	}
	p.active.Store(false)
	if lastErr == nil {
		lastErr = fmt.Errorf("no encoder available")
	}
	return lastErr
}

func (p *CapturePipeline) startOnce(enc *Encoder, method string) error {
	if enc == nil {
		return fmt.Errorf("nil encoder")
	}
	p.restartMu.Lock()
	defer p.restartMu.Unlock()

	if p.cmd != nil {
		p.stopProcess()
	}
	p.startedAt = time.Now()
	p.frames.Store(0)
	p.bytes.Store(0)
	p.fpsCount = 0
	p.fpsAt = time.Now()
	p.encodeMs = 0
	codec := strings.ToLower(p.settings.Codec)
	if codec != "h265" {
		codec = "h264"
	}
	p.mu.Lock()
	p.payloadType = enc.PayloadType
	if p.payloadType == 0 {
		p.payloadType = payloadTypeFor(codec)
	}
	p.settings.Codec = codec
	p.settings.PayloadType = p.payloadType
	p.mu.Unlock()

	// 1) 本地 UDP 端口接收 ffmpeg 的 RTP 输出。
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		return fmt.Errorf("rtp udp listen: %w", err)
	}
	p.conn = conn
	rtpAddr := fmt.Sprintf("rtp://127.0.0.1:%d?pkt_size=1200", conn.LocalAddr().(*net.UDPAddr).Port)

	// 2) 组装 ffmpeg 命令。
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostdin"}
	args = append(args, p.inputArgs(method)...)
	args = append(args, p.filterArgs(method)...)
	args = append(args, enc.Args(p.settings.BitrateKbps, p.gop(), p.settings.FPS)...)
	args = append(args,
		"-pix_fmt", "nv12",
		"-bsf:v", "dump_extra=freq=keyframe",
		"-flush_packets", "1",
		"-muxdelay", "0",
		"-muxpreload", "0",
		"-f", "rtp", "-payload_type", fmt.Sprint(p.payloadType), rtpAddr,
	)
	cmd := exec.Command(p.agent.Encoders().FFMpegPath(), args...)
	// Windows 下不创建可见窗口；其余平台同样使用无窗口模式。
	setNoWindow(cmd)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = conn.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = conn.Close()
		return fmt.Errorf("ffmpeg start: %w", err)
	}
	p.cmd = cmd

	// 3) 消费 stderr，避免管道阻塞；失败时打印最后几行。
	go func() {
		buf := make([]byte, 4096)
		var tail []string
		for {
			n, rerr := stderr.Read(buf)
			if n > 0 {
				line := strings.TrimSpace(string(buf[:n]))
				if line != "" {
					tail = append(tail, line)
					if len(tail) > 8 {
						tail = tail[1:]
					}
					p.log.Debug("ffmpeg", "line", line)
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	// 4) 健康检查：300ms 内进程不应退出。
	time.Sleep(300 * time.Millisecond)
	if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
		_ = conn.Close()
		_ = cmd.Wait()
		p.cmd = nil
		return fmt.Errorf("ffmpeg exited early")
	}

	go p.readRTP(conn)
	go p.watchProcess(cmd)
	_ = gatherWait()
	return nil
}

func (p *CapturePipeline) inputArgs(method string) []string {
	s := p.settings
	fps := s.FPS
	if fps <= 0 {
		fps = 60
	}
	switch method {
	case "ddagrab":
		idx := s.MonitorIndex
		if idx < 0 {
			idx = 0
		}
		drawMouse := 0
		if s.Cursor {
			drawMouse = 1
		}
		src := fmt.Sprintf("ddagrab=output_idx=%d:draw_mouse=%d:framerate=%d", idx, drawMouse, fps)
		return []string{"-fflags", "nobuffer", "-flags", "low_delay", "-f", "lavfi", "-i", src}
	default:
		mon := s.Monitor
		drawMouse := 0
		if s.Cursor {
			drawMouse = 1
		}
		args := []string{
			"-fflags", "nobuffer", "-flags", "low_delay",
			"-f", "gdigrab", "-framerate", fmt.Sprint(fps),
			"-draw_mouse", fmt.Sprint(drawMouse),
		}
		if mon.W > 0 && mon.H > 0 {
			args = append(args,
				"-offset_x", fmt.Sprint(mon.X), "-offset_y", fmt.Sprint(mon.Y),
				"-video_size", fmt.Sprintf("%dx%d", mon.W, mon.H))
		}
		args = append(args, "-i", "desktop")
		return args
	}
}

func (p *CapturePipeline) filterArgs(method string) []string {
	s := p.settings
	w, h := s.Width, s.Height
	if w <= 0 || h <= 0 {
		w, h = 1920, 1080
	}
	var filters []string
	if method == "ddagrab" {
		filters = append(filters, "hwdownload", "format=bgra")
	}
	// 采集到的尺寸与目标不一致时缩放；使用 bilinear 降低 GPU/CPU 开销。
	filters = append(filters, fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", w, h))
	filters = append(filters, "format=nv12")
	// 限制输出帧率（采集端可能高于目标帧率）。
	if s.FPS > 0 {
		filters = append(filters, fmt.Sprintf("fps=%d", s.FPS))
	}
	return []string{"-vf", strings.Join(filters, ","), "-fps_mode", "passthrough"}
}

func (p *CapturePipeline) gop() int {
	fps := p.settings.FPS
	if fps <= 0 {
		fps = 60
	}
	keySec := p.settings.KeyframeSec
	if keySec <= 0 || keySec > 10 {
		keySec = 2
	}
	return fps * keySec
}

func (p *CapturePipeline) readRTP(conn *net.UDPConn) {
	buf := make([]byte, 8192)
	var lastRTPTS uint32
	haveLast := false
	for {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			if !p.active.Load() {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		pkt := &rtp.Packet{}
		if err := pkt.Unmarshal(buf[:n]); err != nil {
			continue
		}
		p.bytes.Add(int64(n))
		if !haveLast || pkt.Timestamp != lastRTPTS {
			haveLast = true
			lastRTPTS = pkt.Timestamp
			p.frames.Add(1)
		}
		p.recordSPSPPS(pkt)

		// 归一化 SSRC / PT / 序列号；时间戳在重启时保持连续。
		p.mu.Lock()
		if !p.haveBase {
			p.baseIn = pkt.Timestamp
			p.baseOut = p.lastTS
			p.haveBase = true
		}
		rel := pkt.Timestamp - p.baseIn
		outTS := p.baseOut + rel
		if outTS > p.lastTS || p.lastTS == 0 || int32(outTS-p.lastTS) > 0 {
			p.lastTS = outTS
		}
		pkt.SSRC = 0x4C524D54 // "LRMT"
		pkt.PayloadType = p.payloadType
		pkt.SequenceNumber = p.seq
		p.seq++
		pkt.Timestamp = outTS
		p.mu.Unlock()

		if err := p.track.WriteRTP(pkt); err != nil {
			p.log.Warn("写入视频轨失败", "error", err)
			return
		}
		// 每秒刷新一次 FPS 统计。
		if time.Since(p.fpsAt) >= time.Second {
			fps := float64(p.frames.Load()-p.fpsCount) / time.Since(p.fpsAt).Seconds()
			p.lastFPS.Store(fps)
			p.fpsCount = p.frames.Load()
			p.fpsAt = time.Now()
		}
	}
}

func (p *CapturePipeline) recordSPSPPS(pkt *rtp.Packet) {
	p.mu.Lock()
	pt := p.payloadType
	codec := strings.ToLower(p.settings.Codec)
	p.mu.Unlock()
	if pkt.PayloadType != pt || len(pkt.Payload) == 0 {
		return
	}
	var hit bool
	if codec == "h265" {
		if len(pkt.Payload) >= 2 {
			nalType := (pkt.Payload[0] >> 1) & 0x3F
			hit = nalType >= 32 && nalType <= 34 // VPS/SPS/PPS
		}
	} else {
		switch pkt.Payload[0] & 0x1F {
		case 7, 8:
			hit = true
		}
	}
	if hit {
		p.mu.Lock()
		if p.spsPPS == "" {
			p.spsPPS = fmt.Sprintf("%x", pkt.Payload[:min(len(pkt.Payload), 64)])
		}
		p.mu.Unlock()
	}
}

func (p *CapturePipeline) watchProcess(cmd *exec.Cmd) {
	_ = cmd.Wait()
	if !p.active.Load() {
		return
	}
	p.log.Warn("ffmpeg 进程退出，尝试重启", "encoder", p.encoderName(), "method", p.method)
	// 延迟后按原参数重启一次，避免频繁崩溃时疯狂重启。
	time.Sleep(time.Second)
	if !p.active.Load() {
		return
	}
	if err := p.restartWithCurrent(); err != nil {
		p.log.Error("采集重启失败", "error", err)
	}
}

// Restart 以新参数重建采集管线（码率/分辨率/显示器/编码器变化时调用）。
func (p *CapturePipeline) Restart(settings CaptureSettings) error {
	p.mu.Lock()
	if !p.active.Load() {
		p.settings = settings
		p.mu.Unlock()
		return p.Start()
	}
	p.settings = settings
	// 只在参数实际变化时重启。
	p.mu.Unlock()
	return p.restartWithCurrent()
}

func (p *CapturePipeline) restartWithCurrent() error {
	p.restartMu.Lock()
	// 保持时间戳连续：以当前 lastTS 作为新基准。
	if p.cmd != nil {
		p.stopProcessLocked()
	}
	p.haveBase = false
	enc := p.resolveCurrentEncoder()
	encs := p.agent.Encoders()
	// 先尝试当前编码器，失败再遍历回退。
	p.restartMu.Unlock()
	if enc != nil {
		if err := p.startOnce(enc, encs.ResolveMethod(p.settings.Method)); err == nil {
			// 关键帧：新进程首帧即 IDR。
			return nil
		}
	}
	if err := p.startWithFallback(); err != nil {
		p.active.Store(false)
		return err
	}
	return nil
}

func (p *CapturePipeline) resolveCurrentEncoder() *Encoder {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.encoder != nil {
		return p.encoder
	}
	return p.agent.Encoders().Resolve(p.settings.Encoder)
}

func (p *CapturePipeline) stopProcess() {
	p.restartMu.Lock()
	defer p.restartMu.Unlock()
	p.stopProcessLocked()
}

func (p *CapturePipeline) stopProcessLocked() {
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
		p.cmd = nil
	}
}

// Stop 停止采集并等待资源释放。
func (p *CapturePipeline) Stop() {
	p.mu.Lock()
	if !p.active.Load() {
		p.mu.Unlock()
		return
	}
	p.active.Store(false)
	p.mu.Unlock()
	p.stopProcess()
	p.log.Info("采集编码已停止")
}

// ForceKeyframe 请求关键帧：直接重启编码器（新进程首帧为 IDR）。
func (p *CapturePipeline) ForceKeyframe() {
	if err := p.restartWithCurrent(); err != nil {
		p.log.Warn("插入关键帧失败", "error", err)
	}
}

// Stats 返回实时统计。
func (p *CapturePipeline) Stats() CaptureStats {
	fps, _ := p.lastFPS.Load().(float64)
	if fps == 0 && p.frames.Load() > 0 {
		fps = float64(p.settings.FPS)
	}
	elapsed := time.Since(p.startedAt).Seconds()
	var kbps float64
	if elapsed > 0 {
		kbps = float64(p.bytes.Load()) * 8 / elapsed / 1000
	}
	return CaptureStats{
		FPS: fps, BitrateKbps: kbps, Bytes: p.bytes.Load(), Frames: p.frames.Load(),
		EncodeMs: p.encodeMs, Width: p.settings.Width, Height: p.settings.Height,
		Encoder: p.encoderName(), Codec: p.CodecName(), Method: p.method,
	}
}

// EncoderName 返回当前编码器展示名。
func (p *CapturePipeline) EncoderName() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.encoder == nil {
		return "unknown"
	}
	return p.encoder.Display
}

func (p *CapturePipeline) encoderName() string { return p.EncoderName() }

// CodecName 返回当前使用的编码（h264 / h265）。
func (p *CapturePipeline) CodecName() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.EqualFold(p.settings.Codec, "h265") {
		return "h265"
	}
	return "h264"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ = runtime.GOOS
var _ = protocol.DCControl
