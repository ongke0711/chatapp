// Package hub quản lý các kết nối WebSocket đang mở và phát sự kiện.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"chatapp/shared/protocol"

	"github.com/coder/websocket"
)

// Các thông số giữ kết nối. Máy ảo hoặc máy client đang ngủ/App Nap có thể trả pong
// chậm vài chục giây, nên chỉ đóng kết nối khi nhiều lần ping liên tiếp không có hồi âm.
const (
	sendBuffer   = 256
	writeTimeout = 15 * time.Second
	readLimit    = 64 << 10

	DefaultPingInterval = 25 * time.Second
	DefaultPongTimeout  = 30 * time.Second
	DefaultMaxMissed    = 2 // số lần ping liên tiếp không có pong trước khi đóng
)

type keepalive struct {
	interval, timeout time.Duration
	maxMissed         int
}

// SetKeepalive đổi chu kỳ ping, thời gian chờ pong và số lần lỡ tối đa (gọi trước khi phục vụ).
func (h *Hub) SetKeepalive(interval, timeout time.Duration, missed int) {
	h.ka = keepalive{interval, timeout, missed}
}

// Conn là một kết nối của một user (một user có thể mở trên nhiều máy).
type Conn struct {
	UserID int64
	ws     *websocket.Conn
	send   chan []byte
	ka     keepalive
}

type Hub struct {
	mu    sync.RWMutex
	conns map[int64]map[*Conn]struct{}
	ka    keepalive
}

func New() *Hub {
	return &Hub{conns: map[int64]map[*Conn]struct{}{},
		ka: keepalive{DefaultPingInterval, DefaultPongTimeout, DefaultMaxMissed}}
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

// DisconnectAll đóng mọi kết nối (sau khi phục hồi dữ liệu); client tự kết nối lại.
func (h *Hub) DisconnectAll(reason string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, set := range h.conns {
		for c := range set {
			go c.ws.Close(websocket.StatusServiceRestart, reason)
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
	c := &Conn{UserID: userID, ws: ws, send: make(chan []byte, sendBuffer), ka: h.ka}
	ws.SetReadLimit(readLimit)

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go c.writeLoop(ctx, cancel)
	go c.pingLoop(ctx, cancel)
	start := time.Now()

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
			reason := err
			if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
				reason = cause
			}
			slog.Info("ws đóng", "user", userID, "sau", time.Since(start).Round(time.Second), "lý do", closeReason(reason))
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

func closeReason(err error) string {
	if st := websocket.CloseStatus(err); st != -1 {
		return fmt.Sprintf("client đóng (%d)", st)
	}
	return err.Error()
}

func (c *Conn) writeLoop(ctx context.Context, cancel context.CancelCauseFunc) {
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-c.send:
			wctx, wc := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Write(wctx, websocket.MessageText, b)
			wc()
			if err != nil {
				cancel(fmt.Errorf("ghi thất bại: %w", err))
				return
			}
		}
	}
}

// pingLoop chạy riêng để việc chờ pong không chặn việc gửi tin.
func (c *Conn) pingLoop(ctx context.Context, cancel context.CancelCauseFunc) {
	ticker := time.NewTicker(c.ka.interval)
	defer ticker.Stop()
	missed := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, pc := context.WithTimeout(ctx, c.ka.timeout)
			err := c.ws.Ping(pctx)
			pc()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				missed = 0
				continue
			}
			missed++
			slog.Warn("ws không nhận được pong", "user", c.UserID, "lần", missed, "err", err)
			if missed >= c.ka.maxMissed {
				cancel(fmt.Errorf("mất phản hồi ping %d lần liên tiếp", missed))
				c.ws.CloseNow()
				return
			}
		}
	}
}
