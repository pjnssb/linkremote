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

// videoCodecFor 返回指定编码的 RTP 编解码参数。
// H.264 payload type 96；H.265(HEVC) payload type 97（RFC 7798）。
func videoCodecFor(codec string) webrtc.RTPCodecCapability {
	if codec == "h265" {
		return webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeH265,
			ClockRate:   90000,
			SDPFmtpLine: "profile-id=1",
		}
	}
	return webrtc.RTPCodecCapability{
		MimeType:    webrtc.MimeTypeH264,
		ClockRate:   90000,
		SDPFmtpLine: "profile-level-id=42e01f;packetization-mode=1",
	}
}

func payloadTypeFor(codec string) uint8 {
	if codec == "h265" {
		return 97
	}
	return 96
}

func opusCodec() webrtc.RTPCodecCapability {
	return webrtc.RTPCodecCapability{
		MimeType:  webrtc.MimeTypeOpus,
		ClockRate: 48000,
		Channels:  2,
	}
}

// newPeerConnection 创建只发送所选编码视频、接受 DataChannel 的 PeerConnection。
func newPeerConnection(ice []protocol.ICEServer, codec string) (*webrtc.PeerConnection, error) {
	if codec != "h265" {
		codec = "h264"
	}
	media := &webrtc.MediaEngine{}
	if err := media.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: videoCodecFor(codec),
		PayloadType:        webrtc.PayloadType(payloadTypeFor(codec)),
	}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, fmt.Errorf("register %s: %w", codec, err)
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

// createVideoTrack 创建与所选编码匹配的静态 RTP 视频轨。
func createVideoTrack(codec string) (*webrtc.TrackLocalStaticRTP, error) {
	return webrtc.NewTrackLocalStaticRTP(videoCodecFor(codec), "video", "linkremote")
}

func createAudioTrack() (*webrtc.TrackLocalStaticRTP, error) {
	return webrtc.NewTrackLocalStaticRTP(opusCodec(), "audio", "linkremote")
}

func dcInit(ordered bool, maxRetransmits *uint16) *webrtc.DataChannelInit {
	init := &webrtc.DataChannelInit{Ordered: &ordered}
	if maxRetransmits != nil {
		init.MaxRetransmits = maxRetransmits
	}
	return init
}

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

func gatherWait() time.Duration { return 5 * time.Second }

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
