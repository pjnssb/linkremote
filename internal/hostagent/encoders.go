package hostagent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Encoder 描述一个可用的 H.264 编码器。
type Encoder struct {
	Name     string // ffmpeg 编码器名，例如 h264_nvenc
	Display  string // 界面展示名，例如 NVENC
	Hardware bool
	Args     func(bitrateKbps, gop, fps int) []string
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
	preferred *Encoder
	returns   []*Encoder
}

// NewEncoderSet 创建编码器集合，Probe 之前所有查询返回保守的软编结果。
func NewEncoderSet(ffmpegPath string, logger *slog.Logger) *EncoderSet {
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	e := &EncoderSet{
		ffmpegPath: ffmpegPath,
		log:        logger.With("component", "encoder"),
		available:  map[string]bool{},
		methods:    map[string]bool{},
	}
	e.preferred = &Encoder{Name: "libx264", Display: "x264", Hardware: false, Args: x264Args}
	e.returns = []*Encoder{e.preferred}
	return e
}

// FFMpegPath 返回 ffmpeg 可执行文件路径。
func (e *EncoderSet) FFMpegPath() string { return e.ffmpegPath }

// CandidateEncoders 返回候选顺序：硬件优先，最后软编兜底。
func candidateEncoders() []*Encoder {
	return []*Encoder{
		{Name: "h264_nvenc", Display: "NVENC", Hardware: true, Args: nvencArgs},
		{Name: "h264_amf", Display: "AMF", Hardware: true, Args: amfArgs},
		{Name: "h264_qsv", Display: "QSV", Hardware: true, Args: qsvArgs},
		{Name: "libx264", Display: "x264", Hardware: false, Args: x264Args},
	}
}

func nvencArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "h264_nvenc",
		"-preset", "p1",
		"-tune", "ll",
		"-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps),
		"-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2),
		"-g", fmt.Sprint(gop),
		"-bf", "0",
		"-profile:v", "baseline",
	}
}

func amfArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "h264_amf",
		"-usage", "lowlatency",
		"-quality", "speed",
		"-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps),
		"-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2),
		"-g", fmt.Sprint(gop),
		"-bf", "0",
		"-profile:v", "baseline",
	}
}

func qsvArgs(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "h264_qsv",
		"-preset", "veryfast",
		"-rc", "cbr",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps),
		"-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2),
		"-g", fmt.Sprint(gop),
		"-bf", "0",
		"-look_ahead", "0",
		"-profile:v", "baseline",
	}
}

func x264Args(bitrateKbps, gop, fps int) []string {
	return []string{
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-tune", "zerolatency",
		"-profile:v", "baseline",
		"-b:v", fmt.Sprintf("%dk", bitrateKbps),
		"-maxrate", fmt.Sprintf("%dk", bitrateKbps),
		"-bufsize", fmt.Sprintf("%dk", bitrateKbps/2),
		"-g", fmt.Sprint(gop),
		"-keyint_min", fmt.Sprint(gop),
		"-bf", "0",
		"-x264-params", "bframes=0:ref=1:no-scenecut=1:repeat_headers=1",
	}
}

// Probe 探测 ffmpeg 版本、可用编码器与采集方式；结果缓存，重复调用无副作用。
func (e *EncoderSet) Probe(ctx context.Context) error {
	e.mu.Lock()
	if e.probed {
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()

	var firstErr error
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

	// 逐个真实编码 1 帧，排除“存在编码器但缺少驱动/硬件”的情况。
	var working []*Encoder
	for _, enc := range candidateEncoders() {
		if !list[enc.Name] {
			continue
		}
		if err := e.testEncode(ctx, enc); err != nil {
			e.log.Warn("编码器自检失败", "encoder", enc.Name, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		working = append(working, enc)
	}
	if len(working) == 0 {
		// 兜底：强制使用 libx264（若 ffmpeg 存在但测试失败，仍尝试运行）。
		working = []*Encoder{{Name: "libx264", Display: "x264", Hardware: false, Args: x264Args}}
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
	e.returns = working
	e.preferred = working[0]
	e.mu.Unlock()
	e.log.Info("编码器探测完成", "ffmpeg", e.version, "preferred", e.preferred.Display, "methods", methods)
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

// Has 判断某个 ffmpeg 组件/采集方式是否可用。
func (e *EncoderSet) Has(name string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.available[name] {
		return true
	}
	return e.methods[name]
}

// Preferred 返回首选编码器。
func (e *EncoderSet) Preferred() *Encoder {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.preferred == nil {
		return &Encoder{Name: "libx264", Display: "x264", Hardware: false, Args: x264Args}
	}
	return e.preferred
}

// Resolve 按配置解析编码器：auto 使用首选；指定硬件不可用时回退软编。
func (e *EncoderSet) Resolve(preference string) *Encoder {
	e.mu.RLock()
	defer e.mu.RUnlock()
	p := strings.ToLower(strings.TrimSpace(preference))
	if p == "" || p == "auto" {
		if e.preferred != nil {
			return e.preferred
		}
		return &Encoder{Name: "libx264", Display: "x264", Args: x264Args}
	}
	for _, enc := range e.returns {
		if strings.EqualFold(enc.Name, p) || strings.EqualFold(enc.Display, p) {
			return enc
		}
	}
	switch p {
	case "hardware", "hw":
		for _, enc := range e.returns {
			if enc.Hardware {
				return enc
			}
		}
	case "software", "sw", "x264":
		return &Encoder{Name: "libx264", Display: "x264", Hardware: false, Args: x264Args}
	}
	if e.preferred != nil {
		return e.preferred
	}
	return &Encoder{Name: "libx264", Display: "x264", Hardware: false, Args: x264Args}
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
	out := make([]map[string]any, 0, len(e.returns))
	for _, enc := range e.returns {
		out = append(out, map[string]any{"name": enc.Name, "display": enc.Display, "hardware": enc.Hardware})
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

var errNoFFmpeg = errors.New("ffmpeg unavailable")
