package hostagent

import (
	"context"
	"net"
	"strings"
	"time"

	"linkremote/internal/protocol"
	"linkremote/internal/version"
)

// Discovery 通过 UDP 广播把本机设备信息发到局域网，供桌面端 / Android 原生端发现。
// 浏览器无法读取 UDP 广播，因此浏览器用户仍通过扫码 / 手输地址连接。
type Discovery struct {
	agent *Agent
	conn  *net.UDPConn
	port  int
	stop  chan struct{}
}

func newDiscovery(a *Agent) *Discovery {
	port := a.Config().Discovery.Port
	if port <= 0 {
		port = protocol.DefaultDiscovery
	}
	return &Discovery{agent: a, port: port, stop: make(chan struct{})}
}

// Start 启动广播与监听。
func (d *Discovery) Start(ctx context.Context) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: d.port})
	if err != nil {
		d.agent.Log().Warn("局域网发现端口绑定失败（可能被占用）", "port", d.port, "error", err)
		return
	}
	d.conn = conn
	interval := time.Duration(d.agent.Config().Discovery.IntervalSec) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				d.Stop()
				return
			case <-d.stop:
				return
			case <-ticker.C:
				d.broadcast()
			}
		}
	}()
	// 响应其他设备的探测请求（"LINKREMOTE?" 文本）。
	go func() {
		buf := make([]byte, 1024)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				select {
				case <-d.stop:
					return
				default:
				}
				continue
			}
			if n > 0 && addr != nil && strings.Contains(strings.ToUpper(string(buf[:n])), "LINKREMOTE") {
				beacon := d.beacon()
				if raw, err := marshalBeacon(beacon); err == nil {
					_, _ = conn.WriteToUDP(raw, addr)
				}
			}
		}
	}()
	d.agent.Log().Info("局域网发现已启动", "port", d.port)
}

// Stop 停止广播。
func (d *Discovery) Stop() {
	select {
	case <-d.stop:
		return
	default:
		close(d.stop)
	}
	if d.conn != nil {
		_ = d.conn.Close()
	}
}

func (d *Discovery) beacon() protocol.Beacon {
	port := portOfAddr(d.agent.Config().Direct.Listen)
	if port == 0 {
		port = 64410
	}
	return protocol.Beacon{
		Svc:          "linkremote",
		Version:      protocol.Version,
		DeviceID:     d.agent.DeviceID(),
		Name:         d.agent.HostName(),
		OS:           "Windows",
		AppVersion:   version.Version,
		HTTPPort:     port,
		DirectWSPath: protocol.DirectWSPath,
		TS:           time.Now().UnixMilli(),
	}
}

func (d *Discovery) broadcast() {
	if d.conn == nil {
		return
	}
	beacon := d.beacon()
	raw, err := marshalBeacon(beacon)
	if err != nil {
		return
	}
	// 全局广播 + 常见网段定向广播（部分路由器/防火墙只放行其一）。
	// beacon 同时发到查询端口与专用监听端口：控制器只监听 64402，避免本机 host 占用 64401。
	dests := []*net.UDPAddr{
		{IP: net.IPv4bcast, Port: d.port},
		{IP: net.IPv4bcast, Port: protocol.DefaultDiscoveryBeacon},
		{IP: net.IPv4(255, 255, 255, 255), Port: d.port},
		{IP: net.IPv4(255, 255, 255, 255), Port: protocol.DefaultDiscoveryBeacon},
	}
	for _, dst := range dests {
		_, _ = d.conn.WriteToUDP(raw, dst)
	}
}

func marshalBeacon(b protocol.Beacon) ([]byte, error) {
	return jsonBytes(b), nil
}
