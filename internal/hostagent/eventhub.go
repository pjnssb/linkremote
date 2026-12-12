package hostagent

import (
	"encoding/json"
	"sync"
)

// eventHub 是本地控制面板的事件广播总线（WebSocket 订阅）。
type eventHub struct {
	mu      sync.Mutex
	clients map[chan []byte]struct{}
}

func newEventHub() *eventHub {
	return &eventHub{clients: map[chan []byte]struct{}{}}
}

// Broadcast 向所有订阅者广播事件（非阻塞，慢客户端会被丢弃消息）。
func (h *eventHub) Broadcast(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.clients {
		select {
		case ch <- raw:
		default:
		}
	}
}

// Subscribe 返回一个订阅通道。
func (h *eventHub) Subscribe() chan []byte {
	ch := make(chan []byte, 32)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

// Unsubscribe 取消订阅并关闭通道。
func (h *eventHub) Unsubscribe(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.clients[ch]; ok {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}
