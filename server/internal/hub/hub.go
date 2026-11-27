// Package hub quản lý các kết nối WebSocket đang mở và phát sự kiện.
package hub

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"chatapp/shared/protocol"

	"github.com/coder/websocket"
)

const (
	sendBuffer   = 64
	writeTimeout = 10 * time.Second
	pingInterval = 30 * time.Second
	readLimit    = 64 << 10
)

// Conn là một kết nối của một user (một user có thể mở trên nhiều máy).
type Conn struct {
	UserID int64
	ws     *websocket.Conn
	send   chan []byte
}

type Hub struct {
	mu    sync.RWMutex
	conns map[int64]map[*Conn]struct{}
}

func New() *Hub {
	return &Hub{conns: map[int64]map[*Conn]struct{}{}}
}

// OnlineUsers trả về tập user đang online.
func (h *Hub) OnlineUsers() map[int64]bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[int64]bool, len(h.conns))
	for id := range h.conns {
		out[id] = true
	}
	return out
}

func (h *Hub) add(c *Conn) (first bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set, ok := h.conns[c.UserID]
	if !ok {
		set = map[*Conn]struct{}{}
		h.conns[c.UserID] = set
	}
	set[c] = struct{}{}
	return !ok
}

func (h *Hub) remove(c *Conn) (last bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.conns[c.UserID]
	delete(set, c)
	if len(set) == 0 {
		delete(h.conns, c.UserID)
		return true
	}
	return false
}

// SendTo gửi sự kiện tới mọi kết nối của các user chỉ định.
func (h *Hub) SendTo(userIDs []int64, typ string, v any) {
	b, err := marshal(typ, v)
	if err != nil {
		slog.Error("hub marshal", "err", err)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, uid := range userIDs {
		for c := range h.conns[uid] {
			c.enqueue(b)
		}
	}
}

// Broadcast gửi sự kiện tới tất cả kết nối.
func (h *Hub) Broadcast(typ string, v any) {
	b, err := marshal(typ, v)
	if err != nil {
		slog.Error("hub marshal", "err", err)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, set := range h.conns {
		for c := range set {
			c.enqueue(b)
		}
	}
}

// Disconnect đóng mọi kết nối của user (tài khoản bị vô hiệu hoá hoặc bị đặt
// lại mật khẩu). Client nhận lỗi xác thực khi kết nối lại và về màn hình đăng nhập.
func (h *Hub) Disconnect(userID int64, reason string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.conns[userID] {
		go c.ws.Close(websocket.StatusPolicyViolation, reason)
	}
}

func (c *Conn) enqueue(b []byte) {
	select {
	case c.send <- b:
	default:
		// Client quá chậm: đóng kết nối; client sẽ tự kết nối lại và tải lại lịch sử.
		go c.ws.Close(websocket.StatusPolicyViolation, "client quá chậm")
	}
}

// SendSelf gửi riêng cho kết nối này.
func (c *Conn) SendSelf(typ string, v any) {
	if b, err := marshal(typ, v); err == nil {
		c.enqueue(b)
	}
}

func marshal(typ string, v any) ([]byte, error) {
	env, err := protocol.NewEnvelope(typ, v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(env)
}

// Serve chạy vòng đọc/ghi cho một kết nối tới khi đóng.
// onMessage được gọi tuần tự cho mỗi Envelope client gửi lên.
func (h *Hub) Serve(ctx context.Context, ws *websocket.Conn, userID int64, onMessage func(context.Context, *Conn, protocol.Envelope)) {
	c := &Conn{UserID: userID, ws: ws, send: make(chan []byte, sendBuffer)}
	ws.SetReadLimit(readLimit)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go c.writeLoop(ctx, cancel)

	if h.add(c) {
		h.Broadcast(protocol.EvPresence, protocol.Presence{UserID: userID, Online: true})
	}
	defer func() {
		if h.remove(c) {
			h.Broadcast(protocol.EvPresence, protocol.Presence{UserID: userID, Online: false})
		}
		ws.CloseNow()
	}()

	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			c.SendSelf(protocol.EvError, protocol.ErrorEvent{Message: "gói tin không hợp lệ"})
			continue
		}
		onMessage(ctx, c, env)
	}
}

func (c *Conn) writeLoop(ctx context.Context, cancel context.CancelFunc) {
	defer cancel()
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-c.send:
			wctx, wc := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Write(wctx, websocket.MessageText, b)
			wc()
			if err != nil {
				return
			}
		case <-ticker.C:
			pctx, pc := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Ping(pctx)
			pc()
			if err != nil {
				return
			}
		}
	}
}
