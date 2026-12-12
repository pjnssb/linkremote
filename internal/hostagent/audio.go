package hostagent

import (
	"fmt"
	"net"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// AudioPipeline 采集系统声音（Windows 上通过 DirectShow 回环设备）并编码为 Opus 发送。
//
// Windows 默认没有回环采集设备；需要启用“立体声混音(Stereo Mix)”或安装
// screen-capture-recorder 的 virtual-audio-capturer。未找到设备时自动禁用音频。
type AudioPipeline struct {
	agent  *Agent
	track  *webrtc.TrackLocalStaticRTP
	mu     sync.Mutex
	cmd    *exec.Cmd
	conn   *net.UDPConn
	active atomic.Bool
	seq    uint16
	device string
	stop   chan struct{}
}

// NewAudioPipeline 创建音频管线。
func NewAudioPipeline(agent *Agent, track *webrtc.TrackLocalStaticRTP) *AudioPipeline {
	return &AudioPipeline{
		agent: agent, track: track, stop: make(chan struct{}),
	}
}

// Start 启动音频采集。
func (p *AudioPipeline) Start() error {
	p.mu.Lock()
	if p.active.Load() {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()
	if p.track == nil {
		return fmt.Errorf("no audio track")
	}
	device := p.agent.Config().Capture.AudioDevice
	if device == "" {
		devices, err := listAudioDevices(p.agent.Encoders().FFMpegPath())
		if err != nil {
			return fmt.Errorf("枚举音频设备失败: %w", err)
		}
		for _, d := range devices {
			if strings.Contains(strings.ToLower(d), "stereo mix") || strings.Contains(strings.ToLower(d), "混音") {
				device = d
				break
			}
		}
		if device == "" && len(devices) > 0 {
			device = devices[0]
		}
	}
	if device == "" {
		return fmt.Errorf("未找到音频采集设备（需启用立体声混音或安装虚拟音频设备）")
	}
	p.device = device

	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		return err
	}
	p.conn = conn
	port := conn.LocalAddr().(*net.UDPAddr).Port
	rtpAddr := fmt.Sprintf("rtp://127.0.0.1:%d?pkt_size=1200", port)
	args := []string{
		"-hide_banner", "-loglevel", "warning", "-nostdin",
		"-fflags", "nobuffer", "-flags", "low_delay",
		"-f", "dshow", "-i", "audio=" + device,
		"-c:a", "libopus", "-b:a", "64k", "-application", "lowdelay", "-frame_duration", "20",
		"-f", "rtp", "-payload_type", "111", rtpAddr,
	}
	cmd := exec.Command(p.agent.Encoders().FFMpegPath(), args...)
	setNoWindow(cmd)
	if err := cmd.Start(); err != nil {
		_ = conn.Close()
		return err
	}
	p.cmd = cmd
	p.active.Store(true)
	go p.readRTP(conn)
	p.agent.Log().Info("音频采集已启动", "device", device)
	return nil
}

func (p *AudioPipeline) readRTP(conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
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
		p.mu.Lock()
		pkt.SSRC = 0x4C524155 // "LRAU"
		pkt.PayloadType = 111
		pkt.SequenceNumber = p.seq
		p.seq++
		p.mu.Unlock()
		if err := p.track.WriteRTP(pkt); err != nil {
			return
		}
	}
}

// Stop 停止音频采集。
func (p *AudioPipeline) Stop() {
	p.mu.Lock()
	if !p.active.Load() {
		p.mu.Unlock()
		return
	}
	p.active.Store(false)
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
		p.cmd = nil
	}
	p.mu.Unlock()
}

func listAudioDevices(ffmpeg string) ([]string, error) {
	out, err := exec.Command(ffmpeg, "-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy").CombinedOutput()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	var devices []string
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "(audio)") {
			continue
		}
		q1 := strings.Index(line, "\"")
		if q1 < 0 {
			continue
		}
		q2 := strings.Index(line[q1+1:], "\"")
		if q2 < 0 {
			continue
		}
		devices = append(devices, line[q1+1:q1+1+q2])
	}
	return devices, nil
}
