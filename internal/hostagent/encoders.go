package hostagent

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Encoder 描述一个可用的视频编码器（H.264 或 H.265/HEVC）。
type Encoder struct {
	Name        string // ffmpeg 编码器名，例如 h264_nvenc / hevc_nvenc
	Display     string // 界面展示名，例如 NVENC
	Codec       string // h264 | h265
	Hardware    bool
	PayloadType uint8 // H.264=96，H.265=97
	Args        func(bitrateKbps, gop, fps int) []string
}

// EncoderSet 负责探测 ffmpeg、硬件编码器与采集方式（Desktop Duplication / GDI）。
type EncoderSet struct {
	ffmpegPath string
	log        *slog.Logger

	mu        sync.RWMutex
	probed    bool
	ffmpegOK  bool
	version   string
	available map[string]bool
	methods   map[string]bool // ddagrab / gdigrab
	all       []*Encoder
	byCodec   map[string][]*Encoder
	preferred map[string]*Encoder
}

// NewEncoderSet 创建编码器集合；Probe 之前返回保守的软编结果。
func NewEncoderSet(ffmpegPath string, logger *slog.Logger) *EncoderSet {
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	if logger == nil {
		logger = slog.Default()
	}
	x264 := encoderFor("h264", "libx264")
	e := &EncoderSet{
		ffmpegPath: ffmpegPath,
		log:        logger.With("component", "encoder"),
		available:  map[string]bool{},
		methods:    map[string]bool{},
		byCodec:    map[string][]*Encoder{"h264": {x264}},
		preferred:  map[string]*Encoder{"h264": x264},
		all:        []*Encoder{x264},
	}
	return e
}

// FFMpegPath 返回 ffmpeg 可执行文件路径。
func (e *EncoderSet) FFMpegPath() string { return e.ffmpegPath }

func encoderFor(codec, name string) *Encoder {
	switch name {
	case "h264_nvenc":
		return &Encoder{Name: name, Display: "NVENC", Codec: codec, Hardware: true, PayloadType: payloadFor(codec), Args: h264NVENCArgs}
	case "h264_amf":
		return &Encoder{Name: name, Display: "AMF", Codec: codec, Hardware: true, PayloadType: payloadFor(codec), Args: h264AMFArgs}
	case "h264_qsv":
		return &Encoder{Name: name, Display: "QSV", Codec: codec, Hardware: true, PayloadType: payloadFor(codec), Args: h264QSVArgs}
	case "hevc_nvenc":
		return &Encoder{Name: name, Display: "NVENC", Codec: codec, Hardware: true, PayloadType: payloadFor(codec), Args: hevcNVENCArgs}
	case "hevc_amf":
		return &Encoder{Name: name, Display: "AMF", Codec: codec, Hardware: true, PayloadType: payloadFor(codec), Args: hevcAMFArgs}
	case "hevc_qsv":
		return &Encoder{Name: name, Display: "QSV", Codec: codec, Hardware: true, PayloadType: payloadFor(codec), Args: hevcQSVArgs}
	case "libx265":
		return &Encoder{Name: name, Display: "x265", Codec: codec, Hardware: false, PayloadType: payloadFor(codec), Args: x265Args}
	default:
		return &Encoder{Name: "libx264", Display: "x264", Codec: "h264", Hardware: false, PayloadType: 96, Args: x264Args}
	}
}

func payloadFor(codec string) uint8 {
	if codec == "h265" {
		return 97
	}
	return 96
}

func candidateEncoders() []*Encoder {
	return []*Encoder{
		encoderFor("h264", "h264_nvenc"),
		encoderFor("h265", "hevc_nvenc"),
		encoderFor("h264", "h264_amf"),
		encoderFor("h265", "hevc_amf"),
		encoderFor("h264", "h264_qsv"),
		encoderFor("h265", "hevc_qsv"),
		encoderFor("h264", "libx264"),
		encoderFor("h265", "libx265"),
	}
}

func h264NVENCArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ll", "-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps), "-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2), "-g", fmt.Sprint(gop), "-bf", "0",
		"-profile:v", "baseline",
	}
}

func hevcNVENCArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "hevc_nvenc", "-preset", "p1", "-tune", "ll", "-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps), "-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2), "-g", fmt.Sprint(gop), "-bf", "0",
		"-profile:v", "main",
	}
}

func h264AMFArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "h264_amf", "-usage", "lowlatency", "-quality", "speed", "-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps), "-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2), "-g", fmt.Sprint(gop), "-bf", "0",
		"-profile:v", "baseline",
	}
}

func hevcAMFArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "hevc_amf", "-usage", "lowlatency", "-quality", "speed", "-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps), "-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2), "-g", fmt.Sprint(gop), "-bf", "0",
		"-profile:v", "main",
	}
}

func h264QSVArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "h264_qsv", "-preset", "veryfast", "-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps), "-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2), "-g", fmt.Sprint(gop), "-bf", "0",
		"-look_ahead", "0", "-profile:v", "baseline",
	}
}

func hevcQSVArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "hevc_qsv", "-preset", "veryfast", "-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps), "-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2), "-g", fmt.Sprint(gop), "-bf", "0",
		"-look_ahead", "0", "-profile:v", "main",
	}
}

func x264Args(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
		"-profile:v", "baseline", "-b:v", fmt.Sprintf("%dk", bitrateKbps),
		"-maxrate", fmt.Sprintf("%dk", bitrateKbps), "-bufsize", fmt.Sprintf("%dk", bitrateKbps/2),
		"-g", fmt.Sprint(gop), "-keyint_min", fmt.Sprint(gop), "-bf", "0",
		"-x264-params", "bframes=0:ref=1:no-scenecut=1:repeat_headers=1",
	}
}

func x265Args(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "libx265", "-preset", "ultrafast", "-tune", "zerolatency",
		"-profile:v", "main", "-b:v", fmt.Sprintf("%dk", bitrateKbps),
		"-maxrate", fmt.Sprintf("%dk", bitrateKbps), "-bufsize", fmt.Sprintf("%dk", bitrateKbps/2),
		"-g", fmt.Sprint(gop), "-keyint_min", fmt.Sprint(gop), "-bf", "0",
		"-x265-params", "bframes=0:ref=1:no-scenecut=1:repeat_headers=1",
	}
}

// Probe 探测 ffmpeg 版本、H.264/H.265 可用编码器与采集方式；结果缓存。
func (e *EncoderSet) Probe(ctx context.Context) error {
	e.mu.Lock()
	if e.probed {
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()

	version, err := e.runText(ctx, "-hide_banner", "-version")
	if err != nil {
		e.mu.Lock()
		e.probed = true
		e.ffmpegOK = false
		e.mu.Unlock()
		return fmt.Errorf("ffmpeg not available at %q: %w", e.ffmpegPath, err)
	}
	e.mu.Lock()
	e.version = firstLine(version)
	e.ffmpegOK = true
	e.mu.Unlock()

	encs, err := e.runText(ctx, "-hide_banner", "-encoders")
	if err != nil {
		return err
	}
	list := map[string]bool{}
	for _, enc := range candidateEncoders() {
		if strings.Contains(encs, enc.Name) {
			list[enc.Name] = true
		}
	}

	working := make([]*Encoder, 0, len(list))
	for _, enc := range candidateEncoders() {
		if !list[enc.Name] {
			continue
		}
		if err := e.testEncode(ctx, enc); err != nil {
			e.log.Warn("编码器自检失败", "encoder", enc.Name, "codec", enc.Codec, "error", err)
			continue
		}
		working = append(working, enc)
	}
	if len(working) == 0 {
		working = []*Encoder{encoderFor("h264", "libx264")}
	}

	byCodec := map[string][]*Encoder{"h264": {}, "h265": {}}
	preferred := map[string]*Encoder{}
	for _, enc := range working {
		byCodec[enc.Codec] = append(byCodec[enc.Codec], enc)
		if preferred[enc.Codec] == nil {
			preferred[enc.Codec] = enc
		}
	}
	if len(byCodec["h264"]) == 0 {
		if len(byCodec["h265"]) > 0 {
			e.log.Warn("H.264 编码器不可用，将强制使用 H.265")
		}
	}

	methods := map[string]bool{}
	if e.testCapture(ctx, "ddagrab") == nil {
		methods["ddagrab"] = true
	}
	if e.testCapture(ctx, "gdigrab") == nil {
		methods["gdigrab"] = true
	}
	if len(methods) == 0 {
		methods["gdigrab"] = true
	}

	e.mu.Lock()
	e.probed = true
	e.available = list
	e.methods = methods
	e.all = working
	e.byCodec = byCodec
	e.preferred = preferred
	e.mu.Unlock()

	h264Name, h265Name := "none", "none"
	if p := preferred["h264"]; p != nil {
		h264Name = p.Display
	}
	if p := preferred["h265"]; p != nil {
		h265Name = p.Display
	}
	e.log.Info("编码器探测完成", "ffmpeg", e.version, "h264", h264Name, "h265", h265Name, "methods", methods)
	return nil
}

func (e *EncoderSet) testEncode(ctx context.Context, enc *Encoder) error {
	args := []string{"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=size=640x360:rate=30"}
	args = append(args, enc.Args(2000, 60, 30)...)
	args = append(args, "-frames:v", "1", "-f", "null", "-")
	return e.runCommand(ctx, args...)
}

func (e *EncoderSet) testCapture(ctx context.Context, method string) error {
	var args []string
	switch method {
	case "ddagrab":
		args = []string{"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "ddagrab=0,hwdownload,format=bgra", "-frames:v", "1", "-f", "null", "-"}
	default:
		args = []string{"-hide_banner", "-loglevel", "error", "-f", "gdigrab", "-framerate", "1", "-i", "desktop", "-frames:v", "1", "-f", "null", "-"}
	}
	return e.runCommand(ctx, args...)
}

// Has 判断采集方式是否可用。
func (e *EncoderSet) Has(name string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.available[name] || e.methods[name]
}

// SupportsCodec 判断某编码（h264/h265）是否有可用编码器。
func (e *EncoderSet) SupportsCodec(codec string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.byCodec[strings.ToLower(codec)]) > 0
}

// Preferred 返回 H.264 首选编码器（兼容旧调用）。
func (e *EncoderSet) Preferred() *Encoder { return e.PreferredForCodec("h264") }

// PreferredForCodec 返回指定编码的首选编码器。
func (e *EncoderSet) PreferredForCodec(codec string) *Encoder {
	e.mu.RLock()
	defer e.mu.RUnlock()
	codec = strings.ToLower(codec)
	if p := e.preferred[codec]; p != nil {
		return p
	}
	if codec == "h265" {
		if p := e.preferred["h264"]; p != nil {
			return p
		}
	}
	return encoderFor("h264", "libx264")
}

// Resolve 按配置解析 H.264 编码器（兼容旧调用）。
func (e *EncoderSet) Resolve(preference string) *Encoder {
	return e.ResolveForCodec("h264", preference)
}

// ResolveForCodec 在指定编码内解析编码器：
//   - auto/空 → 该编码的首选；
//   - hardware/hw → 该编码的硬件编码器；
//   - software/sw → 该编码的软件编码器；
//   - 指定名字/展示名匹配。
func (e *EncoderSet) ResolveForCodec(codec, preference string) *Encoder {
	codec = strings.ToLower(strings.TrimSpace(codec))
	if codec != "h265" {
		codec = "h264"
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	list := e.byCodec[codec]
	p := strings.ToLower(strings.TrimSpace(preference))
	if p == "" || p == "auto" {
		if pref := e.preferred[codec]; pref != nil {
			return pref
		}
		return nil
	}
	for _, enc := range list {
		if strings.EqualFold(enc.Name, p) || strings.EqualFold(enc.Display, p) {
			return enc
		}
	}
	switch p {
	case "hardware", "hw":
		for _, enc := range list {
			if enc.Hardware {
				return enc
			}
		}
	case "software", "sw", "x264", "x265":
		for _, enc := range list {
			if !enc.Hardware {
				return enc
			}
		}
	}
	if pref := e.preferred[codec]; pref != nil {
		return pref
	}
	return nil
}

// ResolveMethod 返回采集方式：优先 ddagrab（Desktop Duplication，性能与延迟更好）。
func (e *EncoderSet) ResolveMethod(preference string) string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	p := strings.ToLower(strings.TrimSpace(preference))
	switch p {
	case "ddagrab", "duplication", "dxgi":
		if e.methods["ddagrab"] {
			return "ddagrab"
		}
	case "gdigrab", "gdi":
		if e.methods["gdigrab"] {
			return "gdigrab"
		}
	}
	if e.methods["ddagrab"] {
		return "ddagrab"
	}
	return "gdigrab"
}

// AvailableEncoders 返回面板展示用列表。
func (e *EncoderSet) AvailableEncoders() []map[string]any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]map[string]any, 0, len(e.all))
	for _, enc := range e.all {
		out = append(out, map[string]any{
			"name": enc.Name, "display": enc.Display, "hardware": enc.Hardware,
			"codec": enc.Codec, "payloadType": enc.PayloadType,
		})
	}
	return out
}

// Version 返回 ffmpeg 版本字符串。
func (e *EncoderSet) Version() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.version
}

func (e *EncoderSet) runCommand(ctx context.Context, args ...string) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, e.ffmpegPath, args...)
	out, err := cmd.CombinedOutput()
	if cctx.Err() != nil {
		return fmt.Errorf("timeout: %s", firstLine(string(out)))
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, lastLines(string(out), 2))
	}
	return nil
}

func (e *EncoderSet) runText(ctx context.Context, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, e.ffmpegPath, args...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
