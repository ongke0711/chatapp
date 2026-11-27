// Package auth xử lý mật khẩu và phiên đăng nhập.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"chatapp/server/internal/store"
	"chatapp/shared/protocol"

	"golang.org/x/crypto/bcrypt"
)

const SessionTTL = 30 * 24 * time.Hour

var (
	ErrInvalidCredentials = errors.New("sai tên đăng nhập hoặc mật khẩu")
	ErrPending            = errors.New("tài khoản đang chờ quản trị duyệt")
	ErrDisabled           = errors.New("tài khoản đã bị vô hiệu hoá, vui lòng liên hệ quản trị")
	ErrShortPassword      = fmt.Errorf("mật khẩu phải có ít nhất %d ký tự", protocol.MinPasswordLen)
)

// CheckPassword kiểm tra mật khẩu đủ điều kiện (dùng chung cho API và CLI).
func CheckPassword(pw string) error {
	if utf8.RuneCountInString(pw) < protocol.MinPasswordLen {
		return ErrShortPassword
	}
	if len(pw) > 72 { // bcrypt chỉ dùng 72 byte đầu
		return errors.New("mật khẩu dài quá 72 byte")
	}
	return nil
}

func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

// TokenHash trả về giá trị lưu trong DB cho token phiên.
func TokenHash(token string) string { return hashToken(token) }

// hashToken: DB chỉ lưu SHA-256 của token, lộ DB không lộ phiên.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type Service struct {
	Store *store.Store
	// dummyHash dùng khi user không tồn tại, để thời gian phản hồi
	// không tiết lộ username nào có thật.
	dummyHash []byte
}

func New(s *store.Store) *Service {
	h, _ := bcrypt.GenerateFromPassword([]byte("dummy-password"), bcrypt.DefaultCost)
	return &Service{Store: s, dummyHash: h}
}

// Login kiểm tra mật khẩu và tạo phiên mới, trả về token.
func (a *Service) Login(ctx context.Context, username, password string) (string, protocol.User, error) {
	u, status, hash, err := a.Store.UserCredentials(ctx, strings.TrimSpace(username))
	if errors.Is(err, store.ErrNotFound) {
		bcrypt.CompareHashAndPassword(a.dummyHash, []byte(password))
		return "", u, ErrInvalidCredentials
	}
	if err != nil {
		return "", u, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", u, ErrInvalidCredentials
	}
	// Báo trạng thái chỉ sau khi mật khẩu đúng, để không lộ tài khoản nào đang chờ duyệt.
	switch status {
	case protocol.StatusPending:
		return "", u, ErrPending
	case protocol.StatusDisabled:
		return "", u, ErrDisabled
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", u, err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	if err := a.Store.CreateSession(ctx, hashToken(token), u.ID, time.Now().Add(SessionTTL)); err != nil {
		return "", u, err
	}
	return token, u, nil
}

// ChangePassword đổi mật khẩu của chính user (cần mật khẩu cũ). Phiên hiện tại
// (token) được giữ, các phiên khác bị hủy; cờ bắt đổi mật khẩu được xoá.
func (a *Service) ChangePassword(ctx context.Context, userID int64, token, oldPw, newPw string) error {
	hash, err := a.Store.PasswordHash(ctx, userID)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(oldPw)) != nil {
		return errors.New("mật khẩu hiện tại không đúng")
	}
	if err := CheckPassword(newPw); err != nil {
		return err
	}
	if oldPw == newPw {
		return errors.New("mật khẩu mới phải khác mật khẩu cũ")
	}
	h, err := HashPassword(newPw)
	if err != nil {
		return err
	}
	return a.Store.UpdatePassword(ctx, userID, h, false, hashToken(token))
}

func (a *Service) Logout(ctx context.Context, token string) error {
	return a.Store.DeleteSession(ctx, hashToken(token))
}

func (a *Service) Authenticate(ctx context.Context, token string) (protocol.User, error) {
	if token == "" {
		return protocol.User{}, store.ErrNotFound
	}
	return a.Store.SessionUser(ctx, hashToken(token))
}

// BearerToken lấy token từ header Authorization.
func BearerToken(r *http.Request) string {
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

type ctxKey struct{}

// UserFrom lấy user đã xác thực từ context (do Middleware gắn vào).
func UserFrom(ctx context.Context) protocol.User {
	u, _ := ctx.Value(ctxKey{}).(protocol.User)
	return u
}

// Middleware yêu cầu token hợp lệ.
func (a *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := a.Authenticate(r.Context(), BearerToken(r))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"chưa đăng nhập hoặc phiên đã hết hạn"}`))
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	})
}

// RequireAdmin (đặt sau Middleware) chỉ cho quản trị đi tiếp.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !UserFrom(r.Context()).IsAdmin {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"error":"chỉ quản trị mới làm được việc này"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
