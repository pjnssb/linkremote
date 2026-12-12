package server

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"linkremote/internal/auth"
	"linkremote/internal/protocol"
	"linkremote/internal/version"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) apiAuthorized(r *http.Request) bool {
	key := r.Header.Get("X-Access-Key")
	if key == "" {
		key = r.URL.Query().Get("key")
	}
	return auth.VerifyAccessKey(s.cfg.AccessKey, key, s.allowOpen())
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	hosts, controllers, sessions, pending := s.reg.stats()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"name":         s.cfg.Name,
		"version":      version.Version,
		"protocol":     protocol.Version,
		"uptimeSec":    int(time.Since(s.started).Seconds()),
		"hosts":        hosts,
		"controllers":  controllers,
		"sessions":     sessions,
		"pendingJoins": pending,
		"now":          time.Now().UnixMilli(),
	})
}

func (s *Server) handleServerInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":              s.cfg.Name,
		"brand":             s.cfg.Web.Brand,
		"title":             s.cfg.Web.Title,
		"version":           version.Version,
		"protocol":          protocol.Version,
		"accessKeyRequired": !s.allowOpen(),
		"turnEnabled":       s.cfg.ICE.TURN.Enabled,
		"preferDirect":      s.cfg.ICE.PreferDirect,
		"features":          []string{"webrtc", "turn", "direct", "ipv6", "file", "clipboard", "multimonitor", "adaptive"},
		"stunServers":       s.stunList(),
		"defaultMode":       s.cfg.Web.DefaultMode,
	})
}

// handleICEConfig 供直连 / 手动模式的客户端获取 ICE 配置（含 TURN 临时凭证）。
func (s *Server) handleICEConfig(w http.ResponseWriter, r *http.Request) {
	if !s.apiAuthorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid access key"})
		return
	}
	identity := r.URL.Query().Get("identity")
	if identity == "" {
		identity = auth.RandomToken(8)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"iceServers":    s.iceServersFor(nil, identity),
		"preferredStun": s.preferredStun(),
		"expiresIn":     s.cfg.ICE.TURN.TTLSeconds,
	})
}

func (s *Server) handleSTUN(w http.ResponseWriter, r *http.Request) {
	if !s.apiAuthorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid access key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"servers":   s.stun.Servers(),
		"results":   s.stun.Results(),
		"selected":  s.stunList(),
		"updatedAt": s.stun.UpdatedAt().UnixMilli(),
	})
}

func (s *Server) handleSTUNRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.apiAuthorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid access key"})
		return
	}
	go s.probeOnce(r.Context())
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *Server) handleDeviceListAPI(w http.ResponseWriter, r *http.Request) {
	if !s.apiAuthorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid access key"})
		return
	}
	writeJSON(w, http.StatusOK, protocol.DeviceList{Devices: s.reg.devices()})
}

func tlsConfig(certFile, keyFile string) *tls.Config {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if strings.TrimSpace(certFile) == "" || strings.TrimSpace(keyFile) == "" {
		return cfg
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err == nil {
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg
}
