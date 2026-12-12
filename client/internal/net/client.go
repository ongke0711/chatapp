// Package net là client HTTP + WebSocket tới chat-server.
package net

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"chatapp/shared/protocol"

	"github.com/coder/websocket"
)

// ErrUnauthorized: token không hợp lệ hoặc hết hạn, cần đăng nhập lại.
var ErrUnauthorized = errors.New("phiên đăng nhập đã hết hạn")

// ErrNotConnected: chưa có kết nối realtime tới server.
var ErrNotConnected = errors.New("chưa kết nối tới máy chủ")

// NormalizeURL thêm https:// nếu thiếu và bỏ dấu / cuối.
func NormalizeURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("chưa nhập địa chỉ máy chủ")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("địa chỉ máy chủ không hợp lệ: %q", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

type Client struct {
	base  *url.URL
	http  *http.Client // request ngắn (API)
	bulk  *http.Client // upload/download, không giới hạn thời gian
	mu    sync.Mutex
	token string
	ws    *websocket.Conn
}

// New tạo client. trust quyết định chứng chỉ HTTPS nào được chấp nhận.
func New(serverURL string, trust TrustOptions, token string) (*Client, error) {
	u, err := NormalizeURL(serverURL)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil // mạng nội bộ: bỏ qua proxy hệ thống
	if u.Scheme == "https" {
		cfg, err := tlsConfig(u.Host, u.Hostname(), trust)
		if err != nil {
			return nil, err
		}
		tr.TLSClientConfig = cfg
	}
	return &Client{
		base:  u,
		http:  &http.Client{Transport: tr, Timeout: 20 * time.Second},
		bulk:  &http.Client{Transport: tr},
		token: token,
	}, nil
}

func (c *Client) BaseURL() string { return c.base.String() }

func (c *Client) Token() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

func (c *Client) url(path string) string { return c.base.String() + path }

func (c *Client) newReq(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), body)
	if err != nil {
		return nil, err
	}
	if t := c.Token(); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	return req, nil
}

func decodeErr(resp *http.Response) error {
	if resp.StatusCode == http.StatusUnauthorized && resp.Request.URL.Path != "/api/login" {
		return ErrUnauthorized
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	// Server Go chạy HTTPS trả câu này khi nhận request HTTP thường.
	if resp.StatusCode == http.StatusBadRequest && bytes.Contains(body, []byte("HTTP request to an HTTPS server")) {
		return ErrNeedHTTPS
	}
	var e protocol.APIError
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return errors.New(e.Error)
	}
	return fmt.Errorf("máy chủ trả về %s", resp.Status)
}

func (c *Client) doJSON(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := c.newReq(ctx, method, path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ce *CertError
		if errors.As(err, &ce) {
			return ce
		}
		if strings.Contains(err.Error(), "server gave HTTP response to HTTPS client") {
			return fmt.Errorf("máy chủ %s chưa bật HTTPS: dùng địa chỉ bắt đầu bằng http:// hoặc cập nhật máy chủ", c.base.Host)
		}
		return fmt.Errorf("không kết nối được máy chủ %s: %w", c.base.Host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeErr(resp)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// ---------- REST ----------

func (c *Client) Login(ctx context.Context, username, password string) (protocol.LoginResponse, error) {
	var lr protocol.LoginResponse
	err := c.doJSON(ctx, "POST", "/api/login", protocol.LoginRequest{Username: username, Password: password}, &lr)
	if err == nil {
		c.mu.Lock()
		c.token = lr.Token
		c.mu.Unlock()
	}
	return lr, err
}

func (c *Client) Logout(ctx context.Context) error {
	err := c.doJSON(ctx, "POST", "/api/logout", nil, nil)
	c.mu.Lock()
	c.token = ""
	c.mu.Unlock()
	return err
}

func (c *Client) Me(ctx context.Context) (protocol.User, error) {
	var u protocol.User
	return u, c.doJSON(ctx, "GET", "/api/me", nil, &u)
}

func (c *Client) Users(ctx context.Context) ([]protocol.User, error) {
	var out []protocol.User
	return out, c.doJSON(ctx, "GET", "/api/users", nil, &out)
}

func (c *Client) Channels(ctx context.Context) ([]protocol.Channel, error) {
	var out []protocol.Channel
	return out, c.doJSON(ctx, "GET", "/api/channels", nil, &out)
}

func (c *Client) CreateChannel(ctx context.Context, name string, memberIDs []int64) (protocol.Channel, error) {
	var ch protocol.Channel
	return ch, c.doJSON(ctx, "POST", "/api/channels", protocol.CreateChannelRequest{Name: name, MemberIDs: memberIDs}, &ch)
}

// Health kiểm tra địa chỉ có đúng là chat-server đang chạy không.
func (c *Client) Health(ctx context.Context) error {
	var out map[string]string
	if err := c.doJSON(ctx, "GET", "/api/health", nil, &out); err != nil {
		return err
	}
	if out["status"] != "ok" {
		return errors.New("địa chỉ này không phải máy chủ chat")
	}
	return nil
}

// ---------- tài khoản ----------

func (c *Client) Register(ctx context.Context, req protocol.RegisterRequest) error {
	return c.doJSON(ctx, "POST", "/api/register", req, nil)
}

func (c *Client) RequestPasswordReset(ctx context.Context, username string) error {
	return c.doJSON(ctx, "POST", "/api/password-reset", protocol.PasswordResetRequest{Username: username}, nil)
}

func (c *Client) ChangePassword(ctx context.Context, oldPw, newPw string) (protocol.User, error) {
	var u protocol.User
	return u, c.doJSON(ctx, "POST", "/api/me/password",
		protocol.ChangePasswordRequest{OldPassword: oldPw, NewPassword: newPw}, &u)
}

// ---------- thành viên nhóm ----------

func (c *Client) Members(ctx context.Context, channelID int64) ([]int64, error) {
	var out protocol.MembersRequest
	return out.UserIDs, c.doJSON(ctx, "GET", fmt.Sprintf("/api/channels/%d/members", channelID), nil, &out)
}

func (c *Client) AddMembers(ctx context.Context, channelID int64, userIDs []int64) (protocol.Channel, error) {
	var ch protocol.Channel
	return ch, c.doJSON(ctx, "POST", fmt.Sprintf("/api/channels/%d/members", channelID),
		protocol.MembersRequest{UserIDs: userIDs}, &ch)
}

func (c *Client) RemoveMember(ctx context.Context, channelID, userID int64) error {
	return c.doJSON(ctx, "DELETE", fmt.Sprintf("/api/channels/%d/members/%d", channelID, userID), nil, nil)
}

// ---------- quản trị ----------

func (c *Client) AdminUsers(ctx context.Context) ([]protocol.AdminUser, error) {
	var out []protocol.AdminUser
	return out, c.doJSON(ctx, "GET", "/api/admin/users", nil, &out)
}

func (c *Client) AdminPending(ctx context.Context) (protocol.AdminPending, error) {
	var out protocol.AdminPending
	return out, c.doJSON(ctx, "GET", "/api/admin/pending", nil, &out)
}

func (c *Client) AdminCreateUser(ctx context.Context, req protocol.AdminCreateUserRequest) (protocol.User, error) {
	var u protocol.User
	return u, c.doJSON(ctx, "POST", "/api/admin/users", req, &u)
}

func (c *Client) ApproveUser(ctx context.Context, id int64) error {
	return c.doJSON(ctx, "POST", fmt.Sprintf("/api/admin/users/%d/approve", id), nil, nil)
}

func (c *Client) AdminSetPassword(ctx context.Context, id int64, password string) error {
	return c.doJSON(ctx, "POST", fmt.Sprintf("/api/admin/users/%d/password", id), protocol.SetPasswordRequest{Password: password}, nil)
}

func (c *Client) DeleteUser(ctx context.Context, id int64) error {
	return c.doJSON(ctx, "DELETE", fmt.Sprintf("/api/admin/users/%d", id), nil, nil)
}

func (c *Client) OpenDM(ctx context.Context, userID int64) (protocol.Channel, error) {
	var ch protocol.Channel
	return ch, c.doJSON(ctx, "POST", fmt.Sprintf("/api/dm/%d", userID), nil, &ch)
}

func (c *Client) Messages(ctx context.Context, channelID, before int64, limit int) ([]protocol.Message, error) {
	var out []protocol.Message
	path := fmt.Sprintf("/api/channels/%d/messages?limit=%d", channelID, limit)
	if before > 0 {
		path += fmt.Sprintf("&before=%d", before)
	}
	return out, c.doJSON(ctx, "GET", path, nil, &out)
}

// ---------- files ----------

type progressReader struct {
	r        io.Reader
	sent     int64
	total    int64
	last     time.Time
	progress func(sent, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.sent += int64(n)
	if p.progress != nil && (time.Since(p.last) > 100*time.Millisecond || err == io.EOF) {
		p.last = time.Now()
		p.progress(min(p.sent, p.total), p.total)
	}
	return n, err
}

// Upload tải file đính kèm lên server (stream, không đọc hết vào RAM).
func (c *Client) Upload(ctx context.Context, path string, progress func(sent, total int64)) (protocol.Attachment, error) {
	var att protocol.Attachment
	if name := filepath.Base(path); !protocol.ExtAllowed(name) {
		return att, fmt.Errorf("loại file không được phép: %s", filepath.Ext(name))
	}
	return att, c.postFile(ctx, "/api/files", path, progress, &att)
}

// UploadAvatar đặt ảnh đại diện từ file ảnh.
func (c *Client) UploadAvatar(ctx context.Context, path string) (protocol.User, error) {
	var u protocol.User
	return u, c.postFile(ctx, "/api/me/avatar", path, nil, &u)
}

func (c *Client) RemoveAvatar(ctx context.Context) (protocol.User, error) {
	var u protocol.User
	return u, c.doJSON(ctx, "DELETE", "/api/me/avatar", nil, &u)
}

// RestoreResult là kết quả phục hồi dữ liệu.
type RestoreResult struct {
	BackupCreatedAt time.Time `json:"backupCreatedAt"`
	PreviousDataDir string    `json:"previousDataDir"`
}

// AdminRestore gửi file sao lưu lên để phục hồi.
func (c *Client) AdminRestore(ctx context.Context, path string, progress func(sent, total int64)) (RestoreResult, error) {
	var out RestoreResult
	return out, c.postFile(ctx, "/api/admin/restore", path, progress, &out)
}

// AdminBackup tải bản sao lưu về dst và kiểm tra file zip đọc được.
func (c *Client) AdminBackup(ctx context.Context, dst string) error {
	if err := c.getToFile(ctx, "/api/admin/backup", dst); err != nil {
		return err
	}
	zr, err := zip.OpenReader(dst)
	if err != nil {
		os.Remove(dst)
		return errors.New("bản sao lưu tải về bị lỗi, hãy thử lại")
	}
	return zr.Close()
}

// postFile gửi file dạng multipart (field "file") và giải mã JSON trả về vào out.
func (c *Client) postFile(ctx context.Context, apiPath, path string, progress func(sent, total int64), out any) error {
	name := filepath.Base(path)
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.IsDir() {
		return errors.New("không gửi được thư mục, hãy nén thành .zip")
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		fw, err := mw.CreateFormFile("file", name)
		if err == nil {
			_, err = io.Copy(fw, f)
		}
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
	}()

	body := &progressReader{r: pr, total: st.Size(), progress: progress}
	req, err := c.newReq(ctx, "POST", apiPath, body)
	if err != nil {
		pr.Close()
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.bulk.Do(req)
	if err != nil {
		return fmt.Errorf("gửi file thất bại: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeErr(resp)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Download tải file đính kèm về dst.
func (c *Client) Download(ctx context.Context, id int64, dst string) error {
	return c.getToFile(ctx, fmt.Sprintf("/api/files/%d", id), dst)
}

// getToFile tải apiPath về dst (ghi file tạm rồi đổi tên).
func (c *Client) getToFile(ctx context.Context, apiPath, dst string) error {
	resp, err := c.Fetch(ctx, apiPath)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("tải file thất bại: %w", err)
	}
	return os.Rename(tmp, dst)
}

// FetchFile mở luồng tải file đính kèm; caller phải đóng resp.Body.
func (c *Client) FetchFile(ctx context.Context, id int64, inline bool) (*http.Response, error) {
	path := fmt.Sprintf("/api/files/%d", id)
	if inline {
		path += "?inline=1"
	}
	return c.Fetch(ctx, path)
}

// Fetch mở luồng GET apiPath (không giới hạn thời gian); caller phải đóng resp.Body.
func (c *Client) Fetch(ctx context.Context, apiPath string) (*http.Response, error) {
	req, err := c.newReq(ctx, "GET", apiPath, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.bulk.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, decodeErr(resp)
	}
	return resp, nil
}

// ---------- tin nhắn, nhóm ----------

func (c *Client) DeleteMessage(ctx context.Context, id int64) (protocol.Message, error) {
	var m protocol.Message
	return m, c.doJSON(ctx, "DELETE", fmt.Sprintf("/api/messages/%d", id), nil, &m)
}

func (c *Client) DeleteAttachment(ctx context.Context, messageID, attachmentID int64) (protocol.Message, error) {
	var m protocol.Message
	return m, c.doJSON(ctx, "DELETE", fmt.Sprintf("/api/messages/%d/attachments/%d", messageID, attachmentID), nil, &m)
}

func (c *Client) RenameChannel(ctx context.Context, id int64, name string) (protocol.Channel, error) {
	var ch protocol.Channel
	return ch, c.doJSON(ctx, "PATCH", fmt.Sprintf("/api/channels/%d", id), protocol.RenameChannelRequest{Name: name}, &ch)
}

// ---------- realtime ----------

// Status của kết nối realtime.
const (
	StatusConnecting = "connecting"
	StatusOnline     = "online"
	StatusOffline    = "offline"
)

// Run giữ kết nối WebSocket, tự kết nối lại với backoff tới khi ctx hủy
// hoặc token hết hạn (trả về ErrUnauthorized).
//
// Khi rớt kết nối, client thử lại ngay rồi giãn dần tới tối đa 10 giây; trạng thái
// "offline" chỉ báo ra nếu kết nối lại không thành công trong vài giây, để giao diện
// không nhấp nháy "Mất kết nối" khi mạng chập chờn.
func (c *Client) Run(ctx context.Context, onEvent func(protocol.Envelope), onStatus func(string)) error {
	backoff := 500 * time.Millisecond
	var offlineTimer *time.Timer
	stopOffline := func() {
		if offlineTimer != nil {
			offlineTimer.Stop()
			offlineTimer = nil
		}
	}
	defer stopOffline()
	onStatus(StatusConnecting)
	for {
		err := c.runOnce(ctx, onEvent, func() {
			backoff = 500 * time.Millisecond
			stopOffline()
			onStatus(StatusOnline)
		})
		if ctx.Err() != nil {
			onStatus(StatusOffline)
			return ctx.Err()
		}
		if errors.Is(err, ErrUnauthorized) {
			onStatus(StatusOffline)
			return err
		}
		if err != nil {
			log.Printf("realtime: mất kết nối: %v", err)
		}
		if offlineTimer == nil {
			onStatus(StatusConnecting)
			offlineTimer = time.AfterFunc(4*time.Second, func() { onStatus(StatusOffline) })
		}
		select {
		case <-ctx.Done():
			onStatus(StatusOffline)
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 10*time.Second)
	}
}

// Ping từ phía client giữ cho NAT/tường lửa không cắt kết nối "rảnh" và phát hiện
// sớm kết nối đã chết (máy chủ tắt, đổi mạng, máy ngủ dậy).
const (
	clientPingInterval = 20 * time.Second
	clientPongTimeout  = 25 * time.Second
	clientMaxMissed    = 2
)

func keepAlive(ctx context.Context, conn *websocket.Conn) {
	t := time.NewTicker(clientPingInterval)
	defer t.Stop()
	missed := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, clientPongTimeout)
			err := conn.Ping(pctx)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				missed = 0
				continue
			}
			missed++
			if missed >= clientMaxMissed {
				log.Printf("realtime: máy chủ không phản hồi ping %d lần, kết nối lại", missed)
				conn.CloseNow()
				return
			}
		}
	}
}

func (c *Client) runOnce(ctx context.Context, onEvent func(protocol.Envelope), onConnected func()) error {
	wsURL := *c.base
	if wsURL.Scheme == "https" {
		wsURL.Scheme = "wss"
	} else {
		wsURL.Scheme = "ws"
	}
	wsURL.Path += "/ws"
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, resp, err := websocket.Dial(dctx, wsURL.String(), &websocket.DialOptions{
		HTTPClient: c.http,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token()}},
	})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return ErrUnauthorized
		}
		return err
	}
	conn.SetReadLimit(4 << 20)
	c.mu.Lock()
	c.ws = conn
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.ws = nil
		c.mu.Unlock()
		conn.CloseNow()
	}()
	onConnected()
	kctx, stopKA := context.WithCancel(ctx)
	defer stopKA()
	go keepAlive(kctx, conn)
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) == nil {
			onEvent(env)
		}
	}
}

// Send gửi một gói tin qua WebSocket hiện tại.
func (c *Client) Send(ctx context.Context, typ string, v any) error {
	env, err := protocol.NewEnvelope(typ, v)
	if err != nil {
		return err
	}
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.ws
	c.mu.Unlock()
	if conn == nil {
		return ErrNotConnected
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}
