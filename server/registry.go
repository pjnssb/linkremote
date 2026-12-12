package server

import (
	"sort"
	"sync"
	"time"

	"linkremote/internal/protocol"
)

// hostConn 是在线被控端。
type hostConn struct {
	client   *wsClient
	register protocol.HostRegister
	lastSeen time.Time
	sessions map[string]struct{}
}

// controllerConn 是在线控制端。
type controllerConn struct {
	client   *wsClient
	hello    protocol.Hello
	sessions map[string]struct{}
}

// session 是一次控制会话。
type session struct {
	ID             string
	DeviceID       string
	Host           *hostConn
	Controller     *controllerConn
	ControllerName string
	StartedAt      time.Time
	Path           string
}

// pendingJoin 是等待被控端用户确认的连接请求。
type pendingJoin struct {
	RequestID          string
	DeviceID           string
	Mode               string
	Codecs             []string
	ControllerName     string
	ControllerPlatform string
	Host               *hostConn
	Controller         *controllerConn
	ExpiresAt          time.Time
}

// registry 保存所有在线连接、待确认请求与会话；全部方法线程安全。
type registry struct {
	mu          sync.RWMutex
	hosts       map[string]*hostConn
	controllers map[*controllerConn]struct{}
	pending     map[string]*pendingJoin
	sessions    map[string]*session
	byDevice    map[string]map[string]struct{}
}

func newRegistry() *registry {
	return &registry{
		hosts:       map[string]*hostConn{},
		controllers: map[*controllerConn]struct{}{},
		pending:     map[string]*pendingJoin{},
		sessions:    map[string]*session{},
		byDevice:    map[string]map[string]struct{}{},
	}
}

func (r *registry) putHost(h *hostConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.hosts[h.register.DeviceID]; ok && old != h {
		go old.client.close(protocol.ErrorPayload{Code: "replaced", Message: "设备已在另一处登录"})
	}
	h.lastSeen = time.Now()
	r.hosts[h.register.DeviceID] = h
}

func (r *registry) removeHost(h *hostConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur, ok := r.hosts[h.register.DeviceID]; ok && cur == h {
		delete(r.hosts, h.register.DeviceID)
	}
}

func (r *registry) host(deviceID string) *hostConn {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.hosts[deviceID]
}

func (r *registry) touchHost(h *hostConn) {
	r.mu.Lock()
	h.lastSeen = time.Now()
	r.mu.Unlock()
}

func (r *registry) addController(c *controllerConn) {
	r.mu.Lock()
	r.controllers[c] = struct{}{}
	r.mu.Unlock()
}

func (r *registry) removeController(c *controllerConn) {
	r.mu.Lock()
	delete(r.controllers, c)
	r.mu.Unlock()
}

func (r *registry) controllersSnapshot() []*controllerConn {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*controllerConn, 0, len(r.controllers))
	for c := range r.controllers {
		out = append(out, c)
	}
	return out
}

func (r *registry) devices() []protocol.Device {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]protocol.Device, 0, len(r.hosts))
	for _, h := range r.hosts {
		out = append(out, protocol.Device{
			DeviceID:    h.register.DeviceID,
			Name:        h.register.Name,
			OS:          h.register.OS,
			Version:     h.register.Version,
			Online:      true,
			LastSeen:    h.lastSeen.UnixMilli(),
			Monitors:    h.register.Monitors,
			Caps:        h.register.Caps,
			ConfirmMode: h.register.ConfirmMode,
			Network:     h.register.Network,
			Connecting:  len(r.byDevice[h.register.DeviceID]),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *registry) createPending(p *pendingJoin) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.pending[p.RequestID]; exists {
		return false
	}
	r.pending[p.RequestID] = p
	return true
}

func (r *registry) takePending(requestID string, host *hostConn) *pendingJoin {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pending[requestID]
	if !ok || p.Host != host {
		return nil
	}
	delete(r.pending, requestID)
	return p
}

func (r *registry) dropPending(requestID string) *pendingJoin {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pending[requestID]
	if !ok {
		return nil
	}
	delete(r.pending, requestID)
	return p
}

func (r *registry) pendingOf(deviceID string) []protocol.JoinRequest {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []protocol.JoinRequest
	for _, p := range r.pending {
		if p.DeviceID == deviceID {
			out = append(out, protocol.JoinRequest{
				RequestID:          p.RequestID,
				DeviceID:           p.DeviceID,
				ControllerName:     p.ControllerName,
				ControllerPlatform: p.ControllerPlatform,
				Mode:               p.Mode,
				ExpiresAt:          p.ExpiresAt.UnixMilli(),
			})
		}
	}
	return out
}

func (r *registry) addSession(s *session) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.sessions[s.ID]; exists {
		return false
	}
	r.sessions[s.ID] = s
	if s.Host != nil {
		if s.Host.sessions == nil {
			s.Host.sessions = map[string]struct{}{}
		}
		s.Host.sessions[s.ID] = struct{}{}
	}
	if r.byDevice[s.DeviceID] == nil {
		r.byDevice[s.DeviceID] = map[string]struct{}{}
	}
	r.byDevice[s.DeviceID][s.ID] = struct{}{}
	if s.Controller != nil {
		if s.Controller.sessions == nil {
			s.Controller.sessions = map[string]struct{}{}
		}
		s.Controller.sessions[s.ID] = struct{}{}
	}
	return true
}

func (r *registry) session(id string) *session {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sessions[id]
}

// removeSession 删除会话并返回它，便于通知对端。
func (r *registry) removeSession(id string) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok {
		return nil
	}
	delete(r.sessions, id)
	if s.Host != nil {
		delete(s.Host.sessions, id)
	}
	if s.Controller != nil {
		delete(s.Controller.sessions, id)
	}
	if set := r.byDevice[s.DeviceID]; set != nil {
		delete(set, id)
	}
	return s
}

func (r *registry) sessionsOfController(c *controllerConn) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(c.sessions))
	for id := range c.sessions {
		out = append(out, id)
	}
	return out
}

func (r *registry) sessionsOfHost(h *hostConn) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(h.sessions))
	for id := range h.sessions {
		out = append(out, id)
	}
	return out
}

func (r *registry) stats() (hosts, controllers, sessions, pending int) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.hosts), len(r.controllers), len(r.sessions), len(r.pending)
}
