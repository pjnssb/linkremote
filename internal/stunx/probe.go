package stunx

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"linkremote/internal/protocol"
)

// 常量来自 RFC 5389 / 8489。
const (
	stunBindingRequest    = 0x0001
	stunBindingResponse   = 0x0101
	stunMagicCookie       = 0x2112A442
	attrMappedAddress     = 0x0001
	attrXorMappedAddress  = 0x0020
	attrXorMappedAddress6 = 0x0020
)

// ProbeOptions 是探测参数。
type ProbeOptions struct {
	Timeout     time.Duration
	Samples     int
	Concurrency int
}

// DefaultProbeOptions 默认：800ms 超时、3 次采样、并发 8。
func DefaultProbeOptions(timeoutMS, samples, concurrency int) ProbeOptions {
	if timeoutMS <= 0 {
		timeoutMS = 800
	}
	if samples <= 0 {
		samples = 3
	}
	if concurrency <= 0 {
		concurrency = 8
	}
	return ProbeOptions{Timeout: time.Duration(timeoutMS) * time.Millisecond, Samples: samples, Concurrency: concurrency}
}

// ProbeAll 并发探测所有服务器，返回结果（按延迟排序）。
func ProbeAll(ctx context.Context, servers []string, opt ProbeOptions) []protocol.StunResult {
	if opt.Timeout <= 0 {
		opt.Timeout = 800 * time.Millisecond
	}
	if opt.Samples <= 0 {
		opt.Samples = 3
	}
	if opt.Concurrency <= 0 {
		opt.Concurrency = 8
	}
	if len(servers) == 0 {
		servers = DefaultServers
	}
	results := make([]protocol.StunResult, len(servers))
	sem := make(chan struct{}, opt.Concurrency)
	var wg sync.WaitGroup
	for i, srv := range servers {
		wg.Add(1)
		go func(i int, srv string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[i] = protocol.StunResult{URL: srv, Error: "context canceled"}
				return
			}
			results[i] = ProbeOne(ctx, srv, opt)
		}(i, srv)
	}
	wg.Wait()
	return SortByRTT(results)
}

// ProbeOne 对单个 STUN 服务器做多次绑定请求并返回中位 RTT。
// 同时返回 XOR-MAPPED-ADDRESS 中的公网映射地址（用于展示与路径优化）。
func ProbeOne(ctx context.Context, server string, opt ProbeOptions) protocol.StunResult {
	res := protocol.StunResult{URL: server}
	addr, err := DialAddr(server)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	var rtts []float64
	var mapped string
	for i := 0; i < opt.Samples; i++ {
		if err := ctx.Err(); err != nil {
			break
		}
		rtt, m, err := binding(addr, opt.Timeout)
		if err != nil {
			res.Error = err.Error()
			continue
		}
		rtts = append(rtts, rtt)
		if m != "" {
			mapped = m
		}
	}
	res.Samples = len(rtts)
	if len(rtts) == 0 {
		res.Reachable = false
		return res
	}
	res.Reachable = true
	// 取中位数，避免单次抖动。
	sortFloats(rtts)
	res.RTTMs = rtts[len(rtts)/2]
	_ = mapped
	return res
}

// ProbeMapped 探测并返回公网映射地址（如 1.2.3.4:54321）。
func ProbeMapped(ctx context.Context, server string, timeout time.Duration) (string, float64, error) {
	addr, err := DialAddr(server)
	if err != nil {
		return "", 0, err
	}
	start := time.Now()
	mapped, _, err := bindingMapped(addr, timeout)
	if err != nil {
		return "", 0, err
	}
	return mapped, float64(time.Since(start).Microseconds()) / 1000, nil
}

// DialAddr 把 "stun:host:port" 解析为 UDP 地址。
func DialAddr(server string) (string, error) {
	n, err := Normalize(server)
	if err != nil {
		return "", err
	}
	return stringsTrimPrefixStun(n), nil
}

func stringsTrimPrefixStun(s string) string {
	const p = "stun:"
	if len(s) >= len(p) && s[:len(p)] == p {
		return s[len(p):]
	}
	return s
}

func sortFloats(v []float64) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}

func binding(addr string, timeout time.Duration) (float64, string, error) {
	mapped, rtt, err := bindingMapped(addr, timeout)
	return rtt, mapped, err
}

func bindingMapped(addr string, timeout time.Duration) (string, float64, error) {
	conn, err := net.Dial("udp", addr)
	if err != nil {
		return "", 0, err
	}
	defer conn.Close()
	tid := newTransactionID()
	req := buildBindingRequest(tid)
	start := time.Now()
	if _, err := conn.Write(req); err != nil {
		return "", 0, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	if err != nil {
		return "", 0, err
	}
	rtt := float64(time.Since(start).Microseconds()) / 1000
	mapped, err := parseBindingResponse(buf[:n], tid)
	if err != nil {
		return "", rtt, err
	}
	return mapped, rtt, nil
}

func newTransactionID() [12]byte {
	var id [12]byte
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		// 退化方案：用当前时间填充（仅用于探测，不影响安全）。
		binary.BigEndian.PutUint64(buf[:8], uint64(time.Now().UnixNano()))
	}
	copy(id[:], buf)
	return id
}

func buildBindingRequest(tid [12]byte) []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b[0:2], stunBindingRequest)
	binary.BigEndian.PutUint16(b[2:4], 0)
	binary.BigEndian.PutUint32(b[4:8], stunMagicCookie)
	copy(b[8:20], tid[:])
	return b
}

func parseBindingResponse(b []byte, tid [12]byte) (string, error) {
	if len(b) < 20 {
		return "", errors.New("stun response too short")
	}
	if binary.BigEndian.Uint16(b[0:2]) != stunBindingResponse {
		return "", fmt.Errorf("unexpected stun type 0x%04x", binary.BigEndian.Uint16(b[0:2]))
	}
	if binary.BigEndian.Uint32(b[4:8]) != stunMagicCookie {
		return "", errors.New("bad stun magic cookie")
	}
	if [12]byte(b[8:20]) != tid {
		return "", errors.New("transaction id mismatch")
	}
	length := int(binary.BigEndian.Uint16(b[2:4]))
	if 20+length > len(b) {
		return "", errors.New("truncated stun attributes")
	}
	p := b[20 : 20+length]
	var family byte
	var port int
	var ip net.IP
	for len(p) >= 4 {
		typ := binary.BigEndian.Uint16(p[0:2])
		alen := int(binary.BigEndian.Uint16(p[2:4]))
		if 4+alen > len(p) {
			break
		}
		v := p[4 : 4+alen]
		switch typ {
		case attrXorMappedAddress, attrMappedAddress:
			if alen >= 8 {
				family = v[1]
				xport := binary.BigEndian.Uint16(v[2:4])
				if typ == attrXorMappedAddress {
					xport ^= 0x2112
				}
				port = int(xport)
				ipb := append([]byte(nil), v[4:8]...)
				if typ == attrXorMappedAddress {
					ipb[0] ^= 0x21
					ipb[1] ^= 0x12
					ipb[2] ^= 0xa4
					ipb[3] ^= 0x42
				}
				ip = net.IP(ipb)
			}
		}
		p = p[4+alen:]
		if alen%4 != 0 {
			break
		}
	}
	if ip == nil {
		return "", nil
	}
	_ = family
	return net.JoinHostPort(ip.String(), fmt.Sprint(port)), nil
}
