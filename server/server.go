// Package server 实现 LinkRemote 自建服务器：WebSocket 信令、设备注册、内建 TURN 中继与 Web 静态托管。
//
// 一个 Server 进程即可满足全部服务端需求；用户也可以完全不部署服务器，
// 改用被控端直连模式（局域网 / 公网 IPv6）——见 internal/hostagent 的 direct 实现。
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"linkremote/internal/config"
	"linkremote/internal/protocol"
	"linkremote/internal/stunx"
	"linkremote/internal/version"
	"linkremote/web"
)

// Server 是自建服务器的运行时实例。
type Server struct {
	cfg     *config.Server
	log     *slog.Logger
	started time.Time

	reg      *registry
	upgrader websocket.Upgrader
	mux      *http.ServeMux

	stun     *stunx.Manager
	turn     *turnRuntime
	probeCtx context.CancelFunc

	mu       sync.Mutex
	listener net.Listener
	httpSrv  *http.Server
}

// New 构造服务器实例（不启动监听）。
func New(cfg *config.Server, logger *slog.Logger) (*Server, error) {
	if cfg == nil {
		return nil, errors.New("nil server config")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		cfg:     cfg,
		log:     logger.With("component", "server"),
		started: time.Now(),
		reg:     newRegistry(),
		mux:     http.NewServeMux(),
		stun:    stunx.NewManager(stunServersFromConfig(cfg)),
	}
	s.upgrader = websocket.Upgrader{
		ReadBufferSize:  32 * 1024,
		WriteBufferSize: 32 * 1024,
		CheckOrigin:     func(r *http.Request) bool { return true },
	}
	s.routes()
	return s, nil
}

// Run 启动 TURN、STUN 探测与 HTTP/WS 监听，直到 ctx 取消后优雅退出。
func (s *Server) Run(ctx context.Context) error {
	if err := s.startTURN(ctx); err != nil {
		return err
	}
	if s.cfg.ICE.Probe.Enabled {
		probeCtx, cancel := context.WithCancel(ctx)
		s.probeCtx = cancel
		go s.probeLoop(probeCtx)
	}

	ln, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.cfg.Listen, err)
	}
	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()

	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	s.mu.Lock()
	s.httpSrv = srv
	s.mu.Unlock()

	s.log.Info("server listening",
		"listen", s.cfg.Listen,
		"tls", s.cfg.TLS.Enabled,
		"turn", s.cfg.ICE.TURN.Enabled,
		"accessKeyRequired", !s.allowOpen(),
		"version", version.Version,
	)

	errCh := make(chan error, 1)
	go func() {
		var e error
		if s.cfg.TLS.Enabled {
			e = srv.ServeTLS(ln, s.cfg.TLS.CertFile, s.cfg.TLS.KeyFile)
		} else {
			e = srv.Serve(ln)
		}
		if e != nil && !errors.Is(e, http.ErrServerClosed) {
			errCh <- e
		}
	}()

	select {
	case <-ctx.Done():
		return s.Shutdown(context.Background())
	case e := <-errCh:
		return e
	}
}

// Shutdown 优雅停止 HTTP、TURN 与后台探测。
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	httpSrv := s.httpSrv
	s.mu.Unlock()
	if s.probeCtx != nil {
		s.probeCtx()
	}
	if s.turn != nil {
		s.turn.Close()
	}
	if httpSrv != nil {
		shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	}
	return nil
}

// Handler 返回 HTTP 路由（供测试与反向代理复用）。
func (s *Server) Handler() http.Handler {
	return s.withMiddleware(s.mux)
}

func (s *Server) allowOpen() bool {
	return s.cfg.Web.AllowOpen || s.cfg.AccessKey == ""
}

func (s *Server) routes() {
	// Web UI 静态资源（控制端页面）。
	s.mux.Handle("/", http.FileServer(http.FS(web.FS())))

	s.mux.HandleFunc(protocol.WSPath, s.handleWS)
	s.mux.HandleFunc(protocol.APIHealth, s.handleHealth)
	s.mux.HandleFunc("/api/server", s.handleServerInfo)
	s.mux.HandleFunc(protocol.APIIce, s.handleICEConfig)
	s.mux.HandleFunc("/api/stun", s.handleSTUN)
	s.mux.HandleFunc("/api/stun/refresh", s.handleSTUNRefresh)
	s.mux.HandleFunc("/api/devices", s.handleDeviceListAPI)
}

// withMiddleware 统一加安全头与基础防护。
func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) probeLoop(ctx context.Context) {
	interval := time.Duration(s.cfg.ICE.Probe.IntervalSec) * time.Second
	if interval <= 0 {
		interval = 300 * time.Second
	}
	s.probeOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.probeOnce(ctx)
		}
	}
}

func (s *Server) probeOnce(ctx context.Context) {
	servers := s.stun.Servers()
	if len(servers) == 0 {
		return
	}
	opt := stunx.DefaultProbeOptions(s.cfg.ICE.Probe.TimeoutMS, 2, 6)
	results := stunx.ProbeAll(ctx, servers, opt)
	s.stun.SetResults(results)
	if top := stunx.Top(results, s.cfg.ICE.Probe.TopN); len(top) > 0 {
		s.log.Info("stun probe finished", "best", top[0], "reachable", len(top))
	}
}

func stunServersFromConfig(cfg *config.Server) []string {
	if len(cfg.ICE.StunServers) > 0 {
		return stunx.Merge(cfg.ICE.StunServers)
	}
	return stunx.Merge(stunx.DefaultServers)
}
