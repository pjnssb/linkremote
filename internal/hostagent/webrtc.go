package hostagent

import (
	"fmt"
	"time"

	"github.com/pion/webrtc/v4"

	"linkremote/internal/protocol"
)

// iceServers 把自定义 ICE 配置转换为 Pion 结构。
func iceServers(list []protocol.ICEServer) []webrtc.ICEServer {
	out := make([]webrtc.ICEServer, 0, len(list))
	for _, s := range list {
		if len(s.URLs) == 0 {
			continue
		}
		out = append(out, webrtc.ICEServer{
			URLs:       s.URLs,
			Username:   s.Username,
			Credential: s.Credential,
		})
	}
	return out
}

// videoCodec 是本端唯一使用的 H.264 编解码参数。
// 42e01f = Baseline 3.1，兼容性最好；packetization-mode=1 支持 FU-A 分片。
func videoCodec() webrtc.RTPCodecCapability {
	return webrtc.RTPCodecCapability{
		MimeType:    webrtc.MimeTypeH264,
		ClockRate:   90000,
		SDPFmtpLine: "profile-level-id=42e01f;packetization-mode=1",
	}
}

func opusCodec() webrtc.RTPCodecCapability {
	return webrtc.RTPCodecCapability{
		MimeType:  webrtc.MimeTypeOpus,
		ClockRate: 48000,
		Channels:  2,
	}
}

// newPeerConnection 创建只发送音视频、接受 DataChannel 的 PeerConnection。
// 本端为 offerer，控制端为 answerer。
func newPeerConnection(ice []protocol.ICEServer) (*webrtc.PeerConnection, error) {
	media := &webrtc.MediaEngine{}
	if err := media.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: videoCodec(),
		PayloadType:        96,
	}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, fmt.Errorf("register h264: %w", err)
	}
	if err := media.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: opusCodec(),
		PayloadType:        111,
	}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, fmt.Errorf("register opus: %w", err)
	}

	setting := webrtc.SettingEngine{}
	setting.SetNetworkTypes([]webrtc.NetworkType{
		webrtc.NetworkTypeUDP4,
		webrtc.NetworkTypeUDP6,
	})
	setting.SetIncludeLoopbackCandidate(false)

	api := webrtc.NewAPI(webrtc.WithMediaEngine(media), webrtc.WithSettingEngine(setting))
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: iceServers(ice)})
	if err != nil {
		return nil, fmt.Errorf("new peer connection: %w", err)
	}
	return pc, nil
}

// createVideoTrack 创建静态 RTP 视频轨；capture 管线会把 ffmpeg 输出的 RTP 写入该轨。
func createVideoTrack() (*webrtc.TrackLocalStaticRTP, error) {
	return webrtc.NewTrackLocalStaticRTP(videoCodec(), "video", "linkremote")
}

// createAudioTrack 创建 Opus 音频轨（可选）。
func createAudioTrack() (*webrtc.TrackLocalStaticRTP, error) {
	return webrtc.NewTrackLocalStaticRTP(opusCodec(), "audio", "linkremote")
}

// dcInit 构造 DataChannel 初始化参数。
func dcInit(ordered bool, maxRetransmits *uint16) *webrtc.DataChannelInit {
	init := &webrtc.DataChannelInit{Ordered: &ordered}
	if maxRetransmits != nil {
		init.MaxRetransmits = maxRetransmits
	}
	return init
}

// toICECandidate 把 Pion 候选转换为协议候选。
func toICECandidate(c webrtc.ICECandidate) *protocol.ICECandidate {
	init := c.ToJSON()
	if init.Candidate == "" {
		return nil
	}
	cand := &protocol.ICECandidate{Candidate: init.Candidate}
	if init.SDPMid != nil {
		mid := *init.SDPMid
		cand.SDPMid = &mid
	}
	if init.SDPMLineIndex != nil {
		idx := uint16(*init.SDPMLineIndex)
		cand.SDPMLineIndex = &idx
	}
	if init.UsernameFragment != nil {
		ufrag := *init.UsernameFragment
		cand.UsernameFragment = &ufrag
	}
	return cand
}

// candidateInit 把协议候选转换为 Pion 初始化结构。
func candidateInit(c *protocol.ICECandidate) (webrtc.ICECandidateInit, bool) {
	if c == nil || c.Candidate == "" {
		return webrtc.ICECandidateInit{}, false
	}
	init := webrtc.ICECandidateInit{Candidate: c.Candidate}
	if c.SDPMid != nil {
		init.SDPMid = c.SDPMid
	}
	if c.SDPMLineIndex != nil {
		idx := uint16(*c.SDPMLineIndex)
		init.SDPMLineIndex = &idx
	}
	if c.UsernameFragment != nil {
		init.UsernameFragment = c.UsernameFragment
	}
	return init, true
}

// pathFromPeer 从选中的 ICE 候选对判断传输路径（direct / p2p / relay）。
func pathFromPeer(pc *webrtc.PeerConnection) string {
	if pc == nil {
		return "p2p"
	}
	pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil || pair.Local == nil {
		return "p2p"
	}
	switch pair.Local.Typ {
	case webrtc.ICECandidateTypeRelay:
		return "relay"
	case webrtc.ICECandidateTypeSrflx, webrtc.ICECandidateTypePrflx:
		return "p2p"
	case webrtc.ICECandidateTypeHost:
		return "direct"
	default:
		return "p2p"
	}
}

// gatherWait 返回 ICE 收集超时（仅用于诊断日志）。
func gatherWait() time.Duration { return 5 * time.Second }

// waitICEConnected 等待 ICE 连接可用（有超时），返回是否成功。
func waitICEConnected(pc *webrtc.PeerConnection, timeout time.Duration) bool {
	if pc == nil {
		return false
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		switch pc.ICEConnectionState() {
		case webrtc.ICEConnectionStateConnected, webrtc.ICEConnectionStateCompleted:
			return true
		case webrtc.ICEConnectionStateFailed, webrtc.ICEConnectionStateClosed:
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}
