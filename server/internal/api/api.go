// Package api cung cấp REST API và endpoint WebSocket của chat-server.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"chatapp/server/internal/auth"
	"chatapp/server/internal/hub"
	"chatapp/server/internal/store"
	"chatapp/shared/protocol"

	"github.com/coder/websocket"
)

type Server struct {
	Store     *store.Store
	Auth      *auth.Service
	Hub       *hub.Hub
	DataDir   string // thư mục dữ liệu (chat.db); dùng cho sao lưu/phục hồi
	UploadDir string
	MaxUpload int64

	gate sync.RWMutex // xem gateMiddleware

	limitOnce sync.Once
	limiter   *rateLimiter // cho đăng nhập, đăng ký, quên mật khẩu
}

// Handler trả về http.Handler chứa toàn bộ route.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.limitOnce.Do(func() { s.limiter = newRateLimiter(20, time.Minute) })
	// protect: cần đăng nhập. chat: cần đăng nhập và không còn dùng mật khẩu tạm.
	// admin: chỉ quản trị.
	protect := s.Auth.Middleware
	chat := func(h http.HandlerFunc) http.Handler { return protect(requirePasswordOK(h)) }
	admin := func(h http.HandlerFunc) http.Handler { return protect(auth.RequireAdmin(requirePasswordOK(h))) }

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/login", s.limiter.wrap(s.login))
	mux.HandleFunc("POST /api/register", s.limiter.wrap(s.register))
	mux.HandleFunc("POST /api/password-reset", s.limiter.wrap(s.passwordReset))
	mux.Handle("POST /api/logout", protect(http.HandlerFunc(s.logout)))
	mux.Handle("GET /api/me", protect(http.HandlerFunc(s.me)))
	mux.Handle("POST /api/me/password", protect(http.HandlerFunc(s.changePassword)))
	mux.Handle("POST /api/me/avatar", chat(s.uploadAvatar))
	mux.Handle("DELETE /api/me/avatar", chat(s.deleteAvatar))
	mux.Handle("GET /api/avatars/{userId}", chat(s.avatar))

	mux.Handle("GET /api/users", chat(s.users))
	mux.Handle("GET /api/channels", chat(s.channels))
	mux.Handle("POST /api/channels", chat(s.createChannel))
	mux.Handle("PATCH /api/channels/{id}", chat(s.renameChannel))
	mux.Handle("GET /api/channels/{id}/members", chat(s.listMembers))
	mux.Handle("POST /api/channels/{id}/members", chat(s.addMembers))
	mux.Handle("DELETE /api/channels/{id}/members/{userId}", chat(s.removeMember))
	mux.Handle("POST /api/dm/{userId}", chat(s.openDM))
	mux.Handle("GET /api/channels/{id}/messages", chat(s.messages))
	mux.Handle("DELETE /api/messages/{id}", chat(s.deleteMessage))
	mux.Handle("DELETE /api/messages/{id}/attachments/{attId}", chat(s.deleteAttachment))
	mux.Handle("POST /api/files", chat(s.upload))
	mux.Handle("GET /api/files/{id}", chat(s.download))
	mux.Handle("GET /ws", chat(s.ws))

	mux.Handle("GET /api/admin/users", admin(s.adminUsers))
	mux.Handle("GET /api/admin/pending", admin(s.adminPending))
	mux.Handle("POST /api/admin/users", admin(s.adminCreateUser))
	mux.Handle("POST /api/admin/users/{id}/approve", admin(s.adminApprove))
	mux.Handle("POST /api/admin/users/{id}/password", admin(s.adminSetPassword))
	mux.Handle("DELETE /api/admin/users/{id}", admin(s.adminDeleteUser))
	mux.Handle("GET /api/admin/backup", admin(s.adminBackup))
	mux.Handle("POST /api/admin/restore", admin(s.adminRestore))
	return logRequests(s.gateMiddleware(mux))
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, protocol.APIError{Error: msg})
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("internal error", "path", r.URL.Path, "err", err)
	writeErr(w, http.StatusInternalServerError, "lỗi máy chủ")
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap cho phép http.ResponseController và websocket truy cập writer gốc (Hijack).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path != "/ws" {
			slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", rec.status,
				"dur", time.Since(start).Round(time.Millisecond), "remote", r.RemoteAddr)
		}
	})
}

// withOnline gắn trạng thái online cho danh sách user.
func (s *Server) withOnline(users []protocol.User) []protocol.User {
	online := s.Hub.OnlineUsers()
	for i := range users {
		users[i].Online = online[users[i].ID]
	}
	return users
}

// ---------- auth ----------

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req protocol.LoginRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "dữ liệu không hợp lệ")
		return
	}
	token, u, err := s.Auth.Login(r.Context(), req.Username, req.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if errors.Is(err, auth.ErrPending) || errors.Is(err, auth.ErrDisabled) {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.LoginResponse{Token: token, User: u})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.Auth.Logout(r.Context(), auth.BearerToken(r)); err != nil {
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, auth.UserFrom(r.Context()))
}

// ---------- users & channels ----------

func (s *Server) users(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.Users(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.withOnline(users))
}

func (s *Server) channels(w http.ResponseWriter, r *http.Request) {
	chs, err := s.Store.Channels(r.Context(), auth.UserFrom(r.Context()).ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, chs)
}

const channelNameRule = "tên nhóm 1–40 ký tự, không chứa #, /, \\"

// normalizeChannelName bỏ dấu # ở đầu, gộp khoảng trắng; tên 1–40 ký tự (có dấu, có khoảng trắng),
// không chứa #, /, \\ hay ký tự điều khiển.
func normalizeChannelName(raw string) (string, bool) {
	name := strings.Join(strings.Fields(strings.TrimPrefix(strings.TrimSpace(raw), "#")), " ")
	if n := utf8.RuneCountInString(name); n < 1 || n > 40 {
		return "", false
	}
	for _, r := range name {
		if r == '#' || r == '/' || r == '\\' || r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return name, true
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request) {
	var req protocol.CreateChannelRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "dữ liệu không hợp lệ")
		return
	}
	name, ok := normalizeChannelName(req.Name)
	if !ok {
		writeErr(w, http.StatusBadRequest, channelNameRule)
		return
	}
	if len(req.MemberIDs) > 500 {
		writeErr(w, http.StatusBadRequest, "quá nhiều thành viên")
		return
	}
	me := auth.UserFrom(r.Context())
	ch, err := s.Store.CreateGroupChannel(r.Context(), name, me.ID, req.MemberIDs)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "đã có nhóm tên này")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// Báo các thành viên khác có nhóm mới.
	members, err := s.Store.ChannelMembers(r.Context(), ch.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	others := members[:0:0]
	for _, id := range members {
		if id != me.ID {
			others = append(others, id)
		}
	}
	s.Hub.SendTo(others, protocol.EvChannelNew, ch)
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) openDM(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	peerID, ok := pathID(r, "userId")
	if !ok {
		writeErr(w, http.StatusBadRequest, "userId không hợp lệ")
		return
	}
	if st, err := s.Store.UserStatus(r.Context(), peerID); errors.Is(err, store.ErrNotFound) || (err == nil && st != protocol.StatusActive) {
		writeErr(w, http.StatusNotFound, "không tìm thấy người dùng")
		return
	} else if err != nil {
		s.internal(w, r, err)
		return
	}
	ch, created, err := s.Store.GetOrCreateDM(r.Context(), me.ID, peerID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if created && peerID != me.ID {
		// Người kia thấy kênh DM mới với PeerID là mình.
		s.Hub.SendTo([]int64{peerID}, protocol.EvChannelNew,
			protocol.Channel{ID: ch.ID, Type: protocol.ChannelDM, PeerID: me.ID})
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) requireMember(w http.ResponseWriter, r *http.Request, channelID int64) bool {
	ok, err := s.Store.IsMember(r.Context(), channelID, auth.UserFrom(r.Context()).ID)
	if err != nil {
		s.internal(w, r, err)
		return false
	}
	if !ok {
		writeErr(w, http.StatusForbidden, "bạn không thuộc kênh này")
		return false
	}
	return true
}

func (s *Server) messages(w http.ResponseWriter, r *http.Request) {
	chID, ok := pathID(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id kênh không hợp lệ")
		return
	}
	if !s.requireMember(w, r, chID) {
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	msgs, err := s.Store.Messages(r.Context(), chID, before, limit)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, msgs)
}

// ---------- files ----------

// sanitizeName giữ lại phần tên file, bỏ đường dẫn và ký tự điều khiển.
func sanitizeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == "/" {
		return ""
	}
	if utf8.RuneCountInString(name) > 200 {
		ext := filepath.Ext(name)
		name = string([]rune(name)[:200-utf8.RuneCountInString(ext)]) + ext
	}
	return name
}

func randomID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// upload nhận multipart với field "file"; trả về Attachment chưa gắn tin nhắn.
// Client gửi tin nhắn kèm attachmentIds sau khi upload xong.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	// Dư 1 MB cho phần header multipart.
	r.Body = http.MaxBytesReader(w, r.Body, s.MaxUpload+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "cần multipart/form-data")
		return
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			writeErr(w, http.StatusBadRequest, "thiếu field \"file\"")
			return
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "dữ liệu upload lỗi")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		s.saveUpload(w, r, me.ID, part)
		return
	}
}

func (s *Server) saveUpload(w http.ResponseWriter, r *http.Request, uploaderID int64, part *multipart.Part) {
	defer part.Close()
	name := sanitizeName(part.FileName())
	if name == "" {
		writeErr(w, http.StatusBadRequest, "thiếu tên file")
		return
	}
	if !protocol.ExtAllowed(name) {
		writeErr(w, http.StatusUnsupportedMediaType, "loại file không được phép: "+filepath.Ext(name))
		return
	}
	now := time.Now()
	rel := filepath.Join(now.Format("2006"), now.Format("01"), randomID())
	full := filepath.Join(s.UploadDir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		s.internal(w, r, err)
		return
	}
	f, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	n, err := io.Copy(f, io.LimitReader(part, s.MaxUpload+1))
	closeErr := f.Close()
	if err == nil && n > s.MaxUpload {
		err = &http.MaxBytesError{Limit: s.MaxUpload}
	}
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(full)
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge,
				fmt.Sprintf("file vượt quá giới hạn %d MB", s.MaxUpload>>20))
			return
		}
		writeErr(w, http.StatusBadRequest, "upload bị gián đoạn")
		return
	}
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	att, err := s.Store.CreateAttachment(r.Context(), uploaderID, name, n, ctype, filepath.ToSlash(rel))
	if err != nil {
		os.Remove(full)
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, att)
}

// contentDisposition tạo header theo RFC 6266/5987 để tên file tiếng Việt hiển thị đúng.
func contentDisposition(kind, name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r > 0x7e || r < 0x20 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, kind, ascii, url.PathEscape(name))
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id không hợp lệ")
		return
	}
	af, err := s.Store.AttachmentFile(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "không tìm thấy file")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// Quyền: người upload, hoặc thành viên kênh chứa tin nhắn.
	if af.UploaderID != me.ID {
		if af.ChannelID == 0 {
			writeErr(w, http.StatusForbidden, "không có quyền tải file này")
			return
		}
		if !s.requireMember(w, r, af.ChannelID) {
			return
		}
	}
	f, err := os.Open(filepath.Join(s.UploadDir, filepath.FromSlash(af.Path)))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.internal(w, r, err)
		return
	}
	kind := "attachment"
	if af.IsImage && r.URL.Query().Get("inline") == "1" {
		kind = "inline"
	}
	w.Header().Set("Content-Type", af.Mime)
	w.Header().Set("Content-Disposition", contentDisposition(kind, af.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// ---------- websocket ----------

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Client desktop kết nối từ phía Go (không phải trình duyệt) nên không gửi Origin;
		// nếu có Origin lạ thì từ chối để chặn trang web khác dùng ké phiên.
		OriginPatterns: []string{},
	})
	if err != nil {
		return
	}
	releaseGate(r) // kết nối sống lâu: không giữ khoá đọc
	s.Hub.Serve(context.WithoutCancel(r.Context()), conn, me.ID, func(ctx context.Context, c *hub.Conn, env protocol.Envelope) {
		s.gate.RLock()
		defer s.gate.RUnlock()
		s.onWSMessage(ctx, c, env)
	})
}

func (s *Server) onWSMessage(ctx context.Context, c *hub.Conn, env protocol.Envelope) {
	switch env.Type {
	case protocol.EvMessageSend:
		var req protocol.SendMessage
		if err := json.Unmarshal(env.Data, &req); err != nil {
			c.SendSelf(protocol.EvError, protocol.ErrorEvent{Message: "tin nhắn không hợp lệ"})
			return
		}
		if err := s.sendMessage(ctx, c.UserID, req); err != nil {
			c.SendSelf(protocol.EvError, protocol.ErrorEvent{Message: err.Error(), ClientRef: req.ClientRef})
		}
	default:
		c.SendSelf(protocol.EvError, protocol.ErrorEvent{Message: "loại gói tin không hỗ trợ: " + env.Type})
	}
}

type userError string

func (e userError) Error() string { return string(e) }

func (s *Server) sendMessage(ctx context.Context, senderID int64, req protocol.SendMessage) error {
	text := strings.TrimSpace(req.Text)
	if text == "" && len(req.AttachmentIDs) == 0 {
		return userError("tin nhắn trống")
	}
	if utf8.RuneCountInString(text) > protocol.MaxMessageLen {
		return userError(fmt.Sprintf("tin nhắn dài quá %d ký tự", protocol.MaxMessageLen))
	}
	if len(req.AttachmentIDs) > 10 {
		return userError("tối đa 10 file mỗi tin nhắn")
	}
	ok, err := s.Store.IsMember(ctx, req.ChannelID, senderID)
	if err != nil {
		slog.Error("ismember", "err", err)
		return userError("lỗi máy chủ")
	}
	if !ok {
		return userError("bạn không thuộc kênh này")
	}
	msg, err := s.Store.CreateMessage(ctx, req.ChannelID, senderID, text, req.AttachmentIDs)
	if errors.Is(err, store.ErrBadAttachment) {
		return userError(err.Error())
	}
	if err != nil {
		slog.Error("create message", "err", err)
		return userError("lỗi máy chủ")
	}
	members, err := s.Store.ChannelMembers(ctx, req.ChannelID)
	if err != nil {
		slog.Error("members", "err", err)
		return nil
	}
	s.Hub.SendTo(members, protocol.EvMessageNew, msg)
	return nil
}
