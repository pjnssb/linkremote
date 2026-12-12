// Package quality 定义画质档位（画质 / 帧率 / 分辨率 / 码率组合）以及自适应码率控制。
//
// 档位沿用同类远控软件的直觉命名：流畅 / 均衡 / 高清 / 超清 / 原画 / 自定义。
// 自适应算法只做纯函数计算，状态由调用方（被控端）保存，便于测试。
package quality

import (
	"math"
	"time"

	"linkremote/internal/protocol"
)

// Profile 是一个画质档位。
type Profile struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	FPS          int    `json:"fps"`
	MaxWidth     int    `json:"maxWidth"`
	MaxHeight    int    `json:"maxHeight"`
	BitrateKbps  int    `json:"bitrateKbps"`
	ScalePercent int    `json:"scalePercent"`
}

// Profiles 是内置档位（顺序即 UI 中的展示顺序）。
var Profiles = []Profile{
	{ID: "smooth", Name: "流畅", Description: "低带宽优先，适合弱网 / 移动网络", FPS: 30, MaxWidth: 1280, MaxHeight: 720, BitrateKbps: 1200, ScalePercent: 100},
	{ID: "balanced", Name: "均衡", Description: "画质与流畅兼顾（默认）", FPS: 60, MaxWidth: 1920, MaxHeight: 1080, BitrateKbps: 3500, ScalePercent: 100},
	{ID: "hd", Name: "高清", Description: "1080P 高码率，适合办公与视频", FPS: 60, MaxWidth: 1920, MaxHeight: 1080, BitrateKbps: 6000, ScalePercent: 100},
	{ID: "ultra", Name: "超清", Description: "2K 高码率，适合大屏与设计工作", FPS: 60, MaxWidth: 2560, MaxHeight: 1440, BitrateKbps: 10000, ScalePercent: 100},
	{ID: "original", Name: "原画", Description: "原始分辨率，优先清晰度", FPS: 60, MaxWidth: 4096, MaxHeight: 2160, BitrateKbps: 16000, ScalePercent: 100},
	{ID: "game", Name: "游戏高刷", Description: "高帧率低延迟，适合游戏场景", FPS: 120, MaxWidth: 1920, MaxHeight: 1080, BitrateKbps: 12000, ScalePercent: 100},
	{ID: "custom", Name: "自定义", Description: "手动设置帧率 / 分辨率 / 码率", FPS: 60, MaxWidth: 1920, MaxHeight: 1080, BitrateKbps: 6000, ScalePercent: 100},
}

// Get 按 ID 查找档位；未知 ID 返回均衡档位。
func Get(id string) Profile {
	for _, p := range Profiles {
		if p.ID == id {
			return p
		}
	}
	return Profiles[1]
}

// ProfilesJSON 返回档位列表，供 Web 端动态渲染。
func ProfilesJSON() []Profile { return Profiles }

// Apply 把档位填充到会话设置（保留显式传入的覆盖值）。
func Apply(profileID string, s protocol.SettingsPayload) protocol.SettingsPayload {
	p := Get(profileID)
	if s.Profile == "" {
		s.Profile = p.ID
	}
	if s.FPS == 0 {
		s.FPS = p.FPS
	}
	if s.BitrateKbps == 0 {
		s.BitrateKbps = p.BitrateKbps
	}
	if s.ScalePercent == 0 {
		s.ScalePercent = p.ScalePercent
	}
	return s
}

// Clamp 修正越界值，保证 ffmpeg 参数安全。
func Clamp(s protocol.SettingsPayload, cfgMaxWidth, cfgMaxHeight, cfgMaxFPS, minKbps, maxKbps int) protocol.SettingsPayload {
	if s.FPS <= 0 {
		s.FPS = 60
	}
	if cfgMaxFPS > 0 && s.FPS > cfgMaxFPS {
		s.FPS = cfgMaxFPS
	}
	if s.FPS > 240 {
		s.FPS = 240
	}
	if s.ScalePercent <= 0 {
		s.ScalePercent = 100
	}
	if s.ScalePercent < 50 {
		s.ScalePercent = 50
	}
	if s.ScalePercent > 100 {
		s.ScalePercent = 100
	}
	if s.BitrateKbps <= 0 {
		s.BitrateKbps = 6000
	}
	_ = cfgMaxWidth
	_ = cfgMaxHeight
	if minKbps > 0 && s.BitrateKbps < minKbps {
		s.BitrateKbps = minKbps
	}
	if maxKbps > 0 && s.BitrateKbps > maxKbps {
		s.BitrateKbps = maxKbps
	}
	if s.MaxBitrateKbps <= 0 {
		s.MaxBitrateKbps = s.BitrateKbps
	}
	return s
}

// ScaledSize 按目标宽高、缩放百分比与上限计算编码分辨率（保持宽高比，宽高均为偶数）。
func ScaledSize(srcW, srcH, maxW, maxH, scalePercent int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 1280, 720
	}
	w, h := float64(srcW), float64(srcH)
	if scalePercent > 0 && scalePercent < 100 {
		f := float64(scalePercent) / 100.0
		w *= f
		h *= f
	}
	if maxW > 0 && int(w) > maxW {
		f := float64(maxW) / w
		w *= f
		h *= f
	}
	if maxH > 0 && int(h) > maxH {
		f := float64(maxH) / h
		w *= f
		h *= f
	}
	return even(int(w)), even(int(h))
}

func even(v int) int {
	if v < 16 {
		v = 16
	}
	if v%2 != 0 {
		v--
	}
	return v
}

// AdaptiveState 是自适应码率的状态；零值可用。
type AdaptiveState struct {
	GoodStreak   int
	BadStreak    int
	LastChangeAt time.Time
	LastReason   string
	FloorKbps    int
	FloorFPS     int
	FloorScale   int
}

const (
	// 升降码率的最小间隔：避免 ffmpeg 编码器频繁重启造成卡顿。
	minChangeInterval = 3 * time.Second
	// 连续多少次差评才降档。
	batchDownStreak = 2
	// 连续多少次好评才升档。
	batchUpStreak = 4
)

// Evaluate 根据接收端回传的统计调整码率 / 帧率 / 缩放。
// 返回 changed=true 时调用方需要重启编码管线（分辨率、帧率、码率任一变化）。
func (st *AdaptiveState) Evaluate(cur protocol.SettingsPayload, capsKbps int, stats protocol.ClientStatsPayload, now time.Time, adaptive bool) (protocol.SettingsPayload, bool, string) {
	next := cur
	if !adaptive {
		st.GoodStreak, st.BadStreak = 0, 0
		return cur, false, ""
	}
	if cur.BitrateKbps <= 0 {
		cur.BitrateKbps = 6000
	}
	if capsKbps <= 0 {
		capsKbps = cur.BitrateKbps
	}
	if st.FloorKbps <= 0 {
		// 下限：不低于 600kbps，且不超过当前配置的一半。
		st.FloorKbps = int(math.Max(600, float64(capsKbps)*0.25))
	}
	if st.FloorFPS <= 0 {
		st.FloorFPS = 30
	}
	if st.FloorScale <= 0 {
		st.FloorScale = 75
	}

	bad := stats.LossPct >= 4.0 || stats.RTTMs >= 220 || stats.FPS < float64(cur.FPS)*0.6
	veryBad := stats.LossPct >= 10.0 || stats.RTTMs >= 400 || stats.FPS < float64(cur.FPS)*0.4
	good := stats.LossPct < 1.0 && stats.RTTMs < 90 && stats.FPS >= float64(cur.FPS)*0.95

	if bad {
		st.BadStreak++
		st.GoodStreak = 0
	} else if good {
		st.GoodStreak++
		st.BadStreak = 0
	} else {
		st.GoodStreak = 0
		st.BadStreak = 0
	}

	canChange := now.Sub(st.LastChangeAt) >= minChangeInterval || st.LastChangeAt.IsZero()
	if (bad && st.BadStreak >= batchDownStreak || veryBad) && canChange {
		// 先降码率（对画质影响最小），连续差评再降分辨率/帧率。
		next.BitrateKbps = int(math.Max(float64(st.FloorKbps), float64(cur.BitrateKbps)*0.65))
		if veryBad || st.BadStreak >= batchDownStreak*2 {
			next.ScalePercent = int(math.Max(float64(st.FloorScale), float64(cur.ScalePercent)*0.85))
			next.FPS = int(math.Max(float64(st.FloorFPS), float64(cur.FPS)*0.85))
		}
		if next != cur {
			st.LastChangeAt = now
			st.LastReason = "network congestion"
			st.BadStreak = 0
			return next, true, st.LastReason
		}
	}
	if good && st.GoodStreak >= batchUpStreak && canChange {
		if cur.BitrateKbps < capsKbps {
			next.BitrateKbps = int(math.Min(float64(capsKbps), float64(cur.BitrateKbps)*1.15))
		}
		// 只有曾降过分辨率/帧率且网络持续良好时才恢复一档。
		if cur.ScalePercent < 100 {
			next.ScalePercent = int(math.Min(100, float64(cur.ScalePercent)*1.1))
		}
		if cur.FPS < 60 && next.FPS < 60 {
			next.FPS = int(math.Min(60, float64(cur.FPS)*1.1))
		}
		if next != cur {
			st.LastChangeAt = now
			st.LastReason = "network recovered"
			st.GoodStreak = 0
			return next, true, st.LastReason
		}
	}
	return cur, false, ""
}
