package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"chatapp/server/internal/auth"
	"chatapp/server/internal/store"
	"chatapp/shared/protocol"
)

// ---------- giới hạn tốc độ cho endpoint công khai ----------

// rateLimiter cho phép tối đa max yêu cầu mỗi window cho một IP.
type rateLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string]*rateHit
}

type rateHit struct {
	start time.Time
	n     int
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	return &rateLimiter{max: max, window: window, hits: map[string]*rateHit{}}
}

func (l *rateLimiter) allow(r *http.Request) bool {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 10000 { // dọn bớt khi quá lớn
		for k, h := range l.hits {
			if now.Sub(h.start) > l.window {
				delete(l.hits, k)
			}
		}
	}
	h := l.hits[ip]
	if h == nil || now.Sub(h.start) > l.window {
		l.hits[ip] = &rateHit{start: now, n: 1}
		return true
	}
	h.n++
	return h.n <= l.max
}

func (l *rateLimiter) wrap(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(r) {
			writeErr(w, http.StatusTooManyRequests, "thử lại quá nhiều lần, vui lòng đợi một phút")
			return
		}
		next(w, r)
	}
}

// ---------- kiểm tra dữ liệu ----------

// validUsername: 3–32 ký tự a-z, 0-9, '.', '_', '-'.
func validUsername(u string) bool {
	if len(u) < 3 || len(u) > 32 {
		return false
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

const usernameRule = "tên đăng nhập 3–32 ký tự, chỉ gồm chữ thường không dấu, số, dấu . _ -"

func cleanDisplayName(name, fallback string) (string, bool) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = fallback
	}
	return name, utf8.RuneCountInString(name) <= 60
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "dữ liệu không hợp lệ")
		return false
	}
	return true
}

// notifyAdmins gửi số việc đang chờ cho mọi quản trị đang online.
func (s *Server) notifyAdmins(ctx context.Context) {
	p, err := s.Store.AdminPending(ctx)
	if err != nil {
		slog.Error("admin pending", "err", err)
		return
	}
	ids, err := s.Store.AdminIDs(ctx)
	if err != nil {
		slog.Error("admin ids", "err", err)
		return
	}
	s.Hub.SendTo(ids, protocol.EvAdminPending, p)
}

// ---------- công khai ----------

// register: người dùng tự tạo tài khoản, chờ quản trị duyệt.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req protocol.RegisterRequest
	if !decode(w, r, &req) {
		return
	}
	s.createAccount(w, r, req.Username, req.DisplayName, req.Password, protocol.StatusPending, false)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request, username, display, password, status string, admin bool) {
	username = strings.ToLower(strings.TrimSpace(username))
	if !validUsername(username) {
		writeErr(w, http.StatusBadRequest, usernameRule)
		return
	}
	display, ok := cleanDisplayName(display, username)
	if !ok {
		writeErr(w, http.StatusBadRequest, "tên hiển thị tối đa 60 ký tự")
		return
	}
	if err := auth.CheckPassword(password); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), username, display, hash, status, admin)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "tên đăng nhập đã có người dùng")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if status == protocol.StatusPending {
		s.notifyAdmins(r.Context())
	} else {
		s.announceGeneral(r.Context())
	}
	writeJSON(w, http.StatusCreated, u)
}

// passwordReset ghi nhận yêu cầu quên mật khẩu. Luôn trả 204 để không lộ
// username nào tồn tại.
func (s *Server) passwordReset(w http.ResponseWriter, r *http.Request) {
	var req protocol.PasswordResetRequest
	if !decode(w, r, &req) {
		return
	}
	ok, err := s.Store.RequestReset(r.Context(), strings.ToLower(strings.TrimSpace(req.Username)))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if ok {
		s.notifyAdmins(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- người dùng đã đăng nhập ----------

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var req protocol.ChangePasswordRequest
	if !decode(w, r, &req) {
		return
	}
	me := auth.UserFrom(r.Context())
	if err := s.Auth.ChangePassword(r.Context(), me.ID, auth.BearerToken(r), req.OldPassword, req.NewPassword); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.internal(w, r, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	me.MustChangePassword = false
	writeJSON(w, http.StatusOK, me)
}

// requirePasswordOK chặn các chức năng chat khi người dùng đang dùng mật khẩu tạm.
func requirePasswordOK(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.UserFrom(r.Context()).MustChangePassword {
			writeErr(w, http.StatusForbidden, "bạn cần đổi mật khẩu tạm trước khi tiếp tục")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// announceGeneral báo thành viên #general rằng danh sách thành viên thay đổi
// (client tải lại danh sách người dùng).
func (s *Server) announceGeneral(ctx context.Context) {
	id, err := s.Store.GeneralID(ctx)
	if err != nil {
		slog.Error("general id", "err", err)
		return
	}
	s.announceMembers(ctx, id)
}

// ---------- quản trị ----------

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.AdminUsers(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	online := s.Hub.OnlineUsers()
	for i := range users {
		users[i].Online = online[users[i].ID]
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) adminPending(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.AdminPending(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req protocol.AdminCreateUserRequest
	if !decode(w, r, &req) {
		return
	}
	s.createAccount(w, r, req.Username, req.DisplayName, req.Password, protocol.StatusActive, req.IsAdmin)
}

func (s *Server) adminApprove(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id không hợp lệ")
		return
	}
	err := s.Store.ApproveUser(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "không tìm thấy tài khoản")
		return
	case errors.Is(err, store.ErrNotPending):
		writeErr(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.announceGeneral(r.Context())
	s.notifyAdmins(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// adminSetPassword đặt mật khẩu tạm; người dùng phải đổi ở lần đăng nhập tới.
func (s *Server) adminSetPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id không hợp lệ")
		return
	}
	var req protocol.SetPasswordRequest
	if !decode(w, r, &req) {
		return
	}
	if err := auth.CheckPassword(req.Password); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// Tự đặt cho chính mình thì không bắt đổi lại và giữ phiên hiện tại.
	self := id == auth.UserFrom(r.Context()).ID
	keep := ""
	if self {
		keep = auth.TokenHash(auth.BearerToken(r))
	}
	if err := s.Store.UpdatePassword(r.Context(), id, hash, !self, keep); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "không tìm thấy tài khoản")
		return
	} else if err != nil {
		s.internal(w, r, err)
		return
	}
	if !self {
		s.Hub.Disconnect(id, "mật khẩu đã được quản trị đặt lại")
	}
	s.notifyAdmins(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// adminDeleteUser: từ chối tài khoản chờ duyệt, hoặc vô hiệu hoá tài khoản đang dùng.
func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id không hợp lệ")
		return
	}
	if id == auth.UserFrom(r.Context()).ID {
		writeErr(w, http.StatusBadRequest, "không thể tự xoá tài khoản của mình")
		return
	}
	removed, left, err := s.Store.DeleteUser(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "không tìm thấy tài khoản")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if !removed {
		s.Hub.Disconnect(id, "tài khoản đã bị vô hiệu hoá")
		for _, ch := range left {
			s.announceMembers(r.Context(), ch)
		}
	}
	s.notifyAdmins(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
