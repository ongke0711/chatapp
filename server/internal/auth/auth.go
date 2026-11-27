// Package auth xử lý mật khẩu và phiên đăng nhập.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"chatapp/server/internal/store"
	"chatapp/shared/protocol"

	"golang.org/x/crypto/bcrypt"
)

const SessionTTL = 30 * 24 * time.Hour

var ErrInvalidCredentials = errors.New("sai tên đăng nhập hoặc mật khẩu")

func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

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
	u, hash, err := a.Store.UserCredentials(ctx, strings.TrimSpace(username))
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
