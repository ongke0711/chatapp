// Package net là client HTTP + WebSocket tới chat-server.
package net

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// NormalizeURL thêm http:// nếu thiếu và bỏ dấu / cuối.
func NormalizeURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("chưa nhập địa chỉ máy chủ")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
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

// New tạo client. caFile (tùy chọn) là CA nội bộ dạng PEM.
func New(serverURL, caFile, token string) (*Client, error) {
	u, err := NormalizeURL(serverURL)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil // mạng nội bộ: bỏ qua proxy hệ thống
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("đọc CA: %w", err)
		}
		pool, _ := x509.SystemCertPool()
		if pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("file CA không hợp lệ")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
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
	var e protocol.APIError
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&e) == nil && e.Error != "" {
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

// Upload tải file lên server (stream, không đọc hết vào RAM).
func (c *Client) Upload(ctx context.Context, path string, progress func(sent, total int64)) (protocol.Attachment, error) {
	var att protocol.Attachment
	name := filepath.Base(path)
	if !protocol.ExtAllowed(name) {
		return att, fmt.Errorf("loại file không được phép: %s", filepath.Ext(name))
	}
	f, err := os.Open(path)
	if err != nil {
		return att, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return att, err
	}
	if st.IsDir() {
		return att, errors.New("không gửi được thư mục, hãy nén thành .zip")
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
	req, err := c.newReq(ctx, "POST", "/api/files", body)
	if err != nil {
		pr.Close()
		return att, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.bulk.Do(req)
	if err != nil {
		return att, fmt.Errorf("upload thất bại: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return att, decodeErr(resp)
	}
	return att, json.NewDecoder(resp.Body).Decode(&att)
}

// Download tải file đính kèm về dst (ghi file tạm rồi đổi tên).
func (c *Client) Download(ctx context.Context, id int64, dst string) error {
	resp, err := c.FetchFile(ctx, id, false)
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

// FetchFile mở luồng tải file; caller phải đóng resp.Body.
func (c *Client) FetchFile(ctx context.Context, id int64, inline bool) (*http.Response, error) {
	path := fmt.Sprintf("/api/files/%d", id)
	if inline {
		path += "?inline=1"
	}
	req, err := c.newReq(ctx, "GET", path, nil)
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

// ---------- realtime ----------

// Status của kết nối realtime.
const (
	StatusConnecting = "connecting"
	StatusOnline     = "online"
	StatusOffline    = "offline"
)

// Run giữ kết nối WebSocket, tự kết nối lại với backoff tới khi ctx hủy
// hoặc token hết hạn (trả về ErrUnauthorized).
func (c *Client) Run(ctx context.Context, onEvent func(protocol.Envelope), onStatus func(string)) error {
	backoff := time.Second
	for {
		onStatus(StatusConnecting)
		err := c.runOnce(ctx, onEvent, func() {
			backoff = time.Second
			onStatus(StatusOnline)
		})
		onStatus(StatusOffline)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrUnauthorized) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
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
