// Package stunx 提供公共 STUN 服务器列表、在线列表拉取与延迟探测。
//
// 设计目标：
//   - 默认内置一批公共 STUN 服务器，离线 / 无自建服务器时也能用；
//   - 可配置在线列表 URL（例如公共 gist），运行时拉取合并；
//   - 并发探测每个服务器的 UDP 往返延迟，自动选择延迟最低的前 N 个；
//   - 解析 STUN Binding 响应中的映射地址，用于展示公网 IPv4 / IPv6。
package stunx

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"linkremote/internal/protocol"
)

// DefaultServers 是内置公共 STUN 服务器（来自公开 STUN 列表，去掉不可用项）。
var DefaultServers = []string{
	"stun:stun.l.google.com:19302",
	"stun:stun1.l.google.com:19302",
	"stun:stun2.l.google.com:19302",
	"stun:stun3.l.google.com:19302",
	"stun:stun4.l.google.com:19302",
	"stun:stun.cloudflare.com:3478",
	"stun:stun.stunprotocol.org:3478",
	"stun:stun.sipgate.net:10000",
	"stun:stun.voip.blackberry.com:3478",
	"stun:stun.voipbuster.com:1234",
	"stun:stun.ekiga.net:3478",
	"stun:stun.ideasip.com:3478",
	"stun:stun.schlund.de:3478",
	"stun:stun.callwithus.com:3478",
	"stun:stun.counterpath.com:3478",
	"stun:stun.internetcalls.com:3478",
	"stun:stun.ipfire.org:3478",
	"stun:stun.softjoys.com:3478",
	"stun:stun.t-online.de:3478",
	"stun:stun.voxgratia.org:3478",
	"stun:stun.voipia.net:3478",
	"stun:stun.xten.com:3478",
}

var stunURLRe = regexp.MustCompile(`stun\s*:\s*[A-Za-z0-9._\-\[\]:]+`)

// Normalize 把各种写法统一成 "stun:host:port"。
func Normalize(server string) (string, error) {
	s := strings.TrimSpace(server)
	s = strings.TrimPrefix(s, "stun:")
	s = strings.TrimPrefix(s, "STUN:")
	if s == "" {
		return "", fmt.Errorf("empty stun server")
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		if strings.Contains(s, ":") && !strings.HasPrefix(s, "[") {
			return "", fmt.Errorf("invalid stun server %q: %w", server, err)
		}
		s = s + ":3478"
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		return "", fmt.Errorf("invalid stun server %q: %w", server, err)
	}
	return "stun:" + s, nil
}

// Merge 合并多组服务器并去重（忽略非法项）。
func Merge(groups ...[]string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		for _, s := range g {
			n, err := Normalize(s)
			if err != nil || seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// FetchList 从在线列表 URL 拉取 STUN 服务器（解析纯文本与 markdown 代码块中的 stun:xxx）。
func FetchList(ctx context.Context, url string, timeout time.Duration) ([]string, error) {
	if strings.TrimSpace(url) == "" {
		return nil, fmt.Errorf("empty list url")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LinkRemote/1.0")
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("stun list http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, err
	}
	return ParseList(string(body)), nil
}

// ParseList 解析文本中的 STUN 服务器地址；也接受每行一个 host:port 的格式。
func ParseList(text string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		n, err := Normalize(raw)
		if err != nil || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	for _, m := range stunURLRe.FindAllString(text, -1) {
		add(m)
	}
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		l = strings.Trim(l, "-* ` \t\r")
		if l == "" || strings.HasPrefix(l, "#") || strings.Contains(l, "stun:") || strings.Contains(l, " ") {
			continue
		}
		if strings.Contains(l, ":") {
			add(l)
		}
	}
	return out
}

// SortByRTT 按延迟从低到高排序（不可达的排最后）。
func SortByRTT(results []protocol.StunResult) []protocol.StunResult {
	out := make([]protocol.StunResult, len(results))
	copy(out, results)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Reachable != out[j].Reachable {
			return out[i].Reachable
		}
		return out[i].RTTMs < out[j].RTTMs
	})
	return out
}

// Top 返回可达且延迟最低的前 n 个服务器 URL。
func Top(results []protocol.StunResult, n int) []string {
	sorted := SortByRTT(results)
	if n <= 0 {
		n = 4
	}
	out := make([]string, 0, n)
	for _, r := range sorted {
		if !r.Reachable {
			continue
		}
		out = append(out, r.URL)
		if len(out) >= n {
			break
		}
	}
	return out
}

// Manager 缓存探测结果并提供自动选择（被控端 Agent 使用）。
type Manager struct {
	mu        sync.RWMutex
	servers   []string
	results   []protocol.StunResult
	updatedAt time.Time
}

// NewManager 创建查询管理器。
func NewManager(servers []string) *Manager {
	return &Manager{servers: Merge(servers)}
}

// SetServers 更新服务器列表（同时清空旧结果）。
func (m *Manager) SetServers(servers []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.servers = Merge(servers)
	m.results = nil
}

// Servers 返回当前列表。
func (m *Manager) Servers() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]string(nil), m.servers...)
}

// Results 返回最近一次探测结果。
func (m *Manager) Results() []protocol.StunResult {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]protocol.StunResult(nil), m.results...)
}

// SetResults 保存探测结果。
func (m *Manager) SetResults(r []protocol.StunResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = append([]protocol.StunResult(nil), r...)
	m.updatedAt = time.Now()
}

// UpdatedAt 返回最近探测时间。
func (m *Manager) UpdatedAt() time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.updatedAt
}
