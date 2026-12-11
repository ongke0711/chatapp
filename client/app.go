package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"chatapp/client/internal/config"
	chatnet "chatapp/client/internal/net"
	"chatapp/shared/protocol"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Tên sự kiện Go -> frontend (khớp với frontend/src/api.ts).
const (
	evMessageNew   = "message:new"
	evPresence     = "presence"
	evChannelNew   = "channel:new"
	evServerError  = "server:error"
	evConnStatus   = "conn:status"
	evAuthExpired  = "auth:expired"
	evUploadProg   = "upload:progress"
	evFilesDropped = "files:dropped"

	evChannelRemoved = "channel:removed"
	evChannelMembers = "channel:members"
	evAdminPending   = "admin:pending"
	evMessageUpdated = "message:updated"
	evChannelUpdated = "channel:updated"
	evUserUpdated    = "user:updated"
)

// App chứa trạng thái phía Go; các method public được bind cho frontend.
type App struct {
	ctx context.Context

	mu       sync.Mutex
	cfg      config.Config
	client   *chatnet.Client
	stopWS   context.CancelFunc
	notifyOK bool
	// connStatus là trạng thái realtime mới nhất của phiên hiện tại. Frontend hỏi
	// qua ConnStatus() khi vừa mount, vì sự kiện conn:status đầu tiên có thể đã
	// phát trước khi frontend kịp đăng ký nghe (nhất là khi server ở 127.0.0.1).
	connStatus string
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	cfg, err := config.Load()
	if err != nil {
		log.Println("đọc cấu hình:", err)
	}
	a.cfg = cfg

	runtime.OnFileDrop(ctx, func(_, _ int, paths []string) {
		runtime.EventsEmit(ctx, evFilesDropped, paths)
	})

	// Thông báo hệ thống: có thể không khả dụng (vd. bản dev chưa ký trên macOS).
	go func() {
		if err := runtime.InitializeNotifications(ctx); err != nil {
			log.Println("thông báo không khả dụng:", err)
			return
		}
		if !runtime.IsNotificationAvailable(ctx) {
			return
		}
		ok, err := runtime.RequestNotificationAuthorization(ctx)
		if err != nil {
			log.Println("xin quyền thông báo:", err)
		}
		a.mu.Lock()
		a.notifyOK = ok
		a.mu.Unlock()
	}()
}

func (a *App) shutdown(ctx context.Context) {
	a.mu.Lock()
	if a.stopWS != nil {
		a.stopWS()
	}
	a.mu.Unlock()
	runtime.CleanupNotifications(ctx)
}

func (a *App) currentClient() (*chatnet.Client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		return nil, errors.New("chưa đăng nhập")
	}
	return a.client, nil
}

func (a *App) callCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, 20*time.Second)
}

// ---------- phiên đăng nhập ----------

// Settings là thông tin màn hình đăng nhập cần để điền sẵn.
type Settings struct {
	ServerURL string `json:"serverUrl"`
	Username  string `json:"username"`
	HasToken  bool   `json:"hasToken"`
	Profile   string `json:"profile"`
}

func (a *App) GetSettings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	server := a.cfg.ServerURL
	if server == "" {
		server = strings.TrimSpace(defaultServerURL)
	}
	return Settings{ServerURL: server, Username: a.cfg.Username, HasToken: a.cfg.Token != "",
		Profile: os.Getenv("CHATAPP_PROFILE")}
}

// Login đăng nhập, lưu token và mở kết nối realtime.
func (a *App) Login(serverURL, username, password string) (protocol.User, error) {
	ctx, cancel := a.callCtx()
	defer cancel()
	var lr protocol.LoginResponse
	c, err := a.reach(serverURL, "", func(c *chatnet.Client) (err error) {
		lr, err = c.Login(ctx, strings.TrimSpace(username), password)
		return err
	})
	if err != nil {
		return protocol.User{}, err
	}
	a.mu.Lock()
	a.cfg.ServerURL = c.BaseURL()
	a.cfg.Username = lr.User.Username
	a.cfg.Token = lr.Token
	cfg := a.cfg
	a.mu.Unlock()
	if err := config.Save(cfg); err != nil {
		log.Println("lưu cấu hình:", err)
	}
	a.beginSession(c, lr.User)
	return lr.User, nil
}

// RestoreSession dùng token đã lưu để đăng nhập lại khi mở app.
func (a *App) RestoreSession() (*protocol.User, error) {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	if cfg.Token == "" || cfg.ServerURL == "" {
		return nil, nil
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	var u protocol.User
	c, err := a.reach(cfg.ServerURL, cfg.Token, func(c *chatnet.Client) (err error) {
		u, err = c.Me(ctx)
		return err
	})
	if errors.Is(err, chatnet.ErrUnauthorized) {
		a.clearToken()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.rememberURL(c.BaseURL())
	a.beginSession(c, u)
	return &u, nil
}

// beginSession dùng client cho các lệnh REST. Nếu người dùng đang dùng mật khẩu
// tạm thì chưa mở WebSocket (server từ chối cho tới khi đổi mật khẩu).
func (a *App) beginSession(c *chatnet.Client, u protocol.User) {
	if !u.MustChangePassword {
		a.startSession(c)
		return
	}
	a.mu.Lock()
	if a.stopWS != nil {
		a.stopWS()
		a.stopWS = nil
	}
	a.client = c
	a.connStatus = chatnet.StatusOffline
	a.mu.Unlock()
}

func (a *App) startSession(c *chatnet.Client) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	if a.stopWS != nil {
		a.stopWS()
	}
	a.client = c
	a.stopWS = cancel
	a.connStatus = chatnet.StatusConnecting
	a.mu.Unlock()

	go func() {
		err := c.Run(ctx, a.forwardEvent, func(status string) {
			a.mu.Lock()
			current := a.client == c
			if current {
				a.connStatus = status
			}
			a.mu.Unlock()
			if current { // bỏ qua trạng thái của phiên cũ đã bị thay thế
				runtime.EventsEmit(a.ctx, evConnStatus, status)
			}
		})
		if errors.Is(err, chatnet.ErrUnauthorized) {
			a.clearToken()
			runtime.EventsEmit(a.ctx, evAuthExpired)
		}
	}()
}

// forwardEvent chuyển sự kiện từ server sang frontend.
func (a *App) forwardEvent(env protocol.Envelope) {
	var name string
	switch env.Type {
	case protocol.EvMessageNew:
		name = evMessageNew
	case protocol.EvPresence:
		name = evPresence
	case protocol.EvChannelNew:
		name = evChannelNew
	case protocol.EvError:
		name = evServerError
	case protocol.EvChannelRemoved:
		name = evChannelRemoved
	case protocol.EvChannelMembers:
		name = evChannelMembers
	case protocol.EvAdminPending:
		name = evAdminPending
	case protocol.EvMessageUpdated:
		name = evMessageUpdated
	case protocol.EvChannelUpdated:
		name = evChannelUpdated
	case protocol.EvUserUpdated:
		name = evUserUpdated
	default:
		return
	}
	var data any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return
	}
	runtime.EventsEmit(a.ctx, name, data)
}

// ConnStatus trả về trạng thái realtime hiện tại: "connecting", "online",
// "offline", hoặc "" khi chưa đăng nhập.
func (a *App) ConnStatus() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		return ""
	}
	return a.connStatus
}

func (a *App) clearToken() {
	a.mu.Lock()
	a.cfg.Token = ""
	cfg := a.cfg
	a.client = nil
	if a.stopWS != nil {
		a.stopWS()
		a.stopWS = nil
	}
	a.mu.Unlock()
	if err := config.Save(cfg); err != nil {
		log.Println("lưu cấu hình:", err)
	}
}

func (a *App) Logout() error {
	c, err := a.currentClient()
	if err == nil {
		ctx, cancel := a.callCtx()
		defer cancel()
		if err := c.Logout(ctx); err != nil {
			log.Println("logout:", err)
		}
	}
	a.clearToken()
	return nil
}

// ---------- dữ liệu ----------

func (a *App) ListUsers() ([]protocol.User, error) {
	c, err := a.currentClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	return c.Users(ctx)
}

func (a *App) ListChannels() ([]protocol.Channel, error) {
	c, err := a.currentClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	return c.Channels(ctx)
}

func (a *App) CreateChannel(name string, memberIDs []int64) (protocol.Channel, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.Channel, error) {
		return c.CreateChannel(ctx, name, memberIDs)
	})
}

// withClient gọi f với client hiện tại và timeout chuẩn.
func withClient[T any](a *App, f func(context.Context, *chatnet.Client) (T, error)) (T, error) {
	c, err := a.currentClient()
	if err != nil {
		var zero T
		return zero, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	return f(ctx, c)
}

func (a *App) withClientErr(f func(context.Context, *chatnet.Client) error) error {
	_, err := withClient(a, func(ctx context.Context, c *chatnet.Client) (struct{}, error) {
		return struct{}{}, f(ctx, c)
	})
	return err
}

// ---------- máy chủ, đăng ký, mật khẩu ----------

// trust trả về cấu hình tin chứng chỉ cho serverURL (CA nội bộ + mã đã ghim).
func (a *App) trust(serverURL string) chatnet.TrustOptions {
	a.mu.Lock()
	defer a.mu.Unlock()
	opt := chatnet.TrustOptions{CAFile: a.cfg.CAFile}
	if u, err := chatnet.NormalizeURL(serverURL); err == nil {
		opt.Pin = a.cfg.Pins[strings.ToLower(u.Host)]
	}
	return opt
}

// reach tạo client tới serverURL rồi gọi f. Nếu địa chỉ còn là http:// mà máy
// chủ đã chuyển sang HTTPS (cài đặt cũ được cập nhật), tự thử lại bằng https://.
func (a *App) reach(serverURL, token string, f func(*chatnet.Client) error) (*chatnet.Client, error) {
	c, err := chatnet.New(serverURL, a.trust(serverURL), token)
	if err != nil {
		return nil, err
	}
	err = f(c)
	if errors.Is(err, chatnet.ErrNeedHTTPS) {
		secure := httpsURL(c.BaseURL())
		if c, err = chatnet.New(secure, a.trust(secure), token); err != nil {
			return nil, err
		}
		err = f(c)
	}
	return c, err
}

func httpsURL(u string) string { return "https://" + strings.TrimPrefix(u, "http://") }

// rememberURL lưu địa chỉ đã chuẩn hoá (vd. sau khi tự chuyển sang https://).
func (a *App) rememberURL(u string) {
	a.mu.Lock()
	if a.cfg.ServerURL == u {
		a.mu.Unlock()
		return
	}
	a.cfg.ServerURL = u
	cfg := a.cfg
	a.mu.Unlock()
	if err := config.Save(cfg); err != nil {
		log.Println("lưu cấu hình:", err)
	}
}

// CheckServer kiểm tra địa chỉ máy chủ có kết nối được không.
func (a *App) CheckServer(serverURL string) error {
	ctx, cancel := a.callCtx()
	defer cancel()
	_, err := a.reach(serverURL, "", func(c *chatnet.Client) error { return c.Health(ctx) })
	return err
}

// SaveServerURL kiểm tra rồi lưu địa chỉ máy chủ mặc định; trả về địa chỉ đã chuẩn hoá.
func (a *App) SaveServerURL(serverURL string) (string, error) {
	ctx, cancel := a.callCtx()
	defer cancel()
	c, err := a.reach(serverURL, "", func(c *chatnet.Client) error { return c.Health(ctx) })
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	if a.cfg.ServerURL != c.BaseURL() && httpsURL(a.cfg.ServerURL) != c.BaseURL() {
		a.cfg.Token = "" // đổi máy chủ: phiên cũ không còn giá trị
	}
	a.cfg.ServerURL = c.BaseURL()
	cfg := a.cfg
	a.mu.Unlock()
	return c.BaseURL(), config.Save(cfg)
}

// ServerCert là kết quả kiểm tra bảo mật của một địa chỉ máy chủ.
type ServerCert struct {
	URL         string `json:"url"`         // địa chỉ đã chuẩn hoá (có thể đã chuyển sang https://)
	HTTPS       bool   `json:"https"`       // false: máy chủ chạy HTTP không mã hoá
	Fingerprint string `json:"fingerprint"` // mã xác nhận để so với máy chủ
	Trusted     bool   `json:"trusted"`     // đã tin (theo CA hoặc đã xác nhận mã)
	Changed     bool   `json:"changed"`     // đã xác nhận một mã khác trước đây
}

// ServerCertificate cho biết máy chủ có dùng HTTPS không và chứng chỉ đã được
// tin chưa, để giao diện hỏi người dùng xác nhận mã trước khi lưu địa chỉ.
func (a *App) ServerCertificate(serverURL string) (ServerCert, error) {
	u, err := chatnet.NormalizeURL(serverURL)
	if err != nil {
		return ServerCert{}, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	target := u.String()
	if u.Scheme == "http" {
		c, err := chatnet.New(target, chatnet.TrustOptions{}, "")
		if err != nil {
			return ServerCert{}, err
		}
		err = c.Health(ctx)
		if !errors.Is(err, chatnet.ErrNeedHTTPS) {
			if err != nil {
				return ServerCert{}, err
			}
			return ServerCert{URL: target, Trusted: true}, nil
		}
		target = httpsURL(target)
	}
	info, err := chatnet.InspectCert(ctx, target, a.trust(target))
	if err != nil {
		return ServerCert{}, err
	}
	return ServerCert{URL: target, HTTPS: true, Fingerprint: info.Fingerprint,
		Trusted: info.Trusted, Changed: info.Changed}, nil
}

// TrustServer ghim mã xác nhận chứng chỉ của serverURL (https) sau khi người
// dùng đã so mã với máy chủ. Từ chối nếu máy chủ lúc này trả về mã khác.
func (a *App) TrustServer(serverURL, fingerprint string) error {
	u, err := chatnet.NormalizeURL(serverURL)
	if err != nil {
		return err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	info, err := chatnet.InspectCert(ctx, u.String(), chatnet.TrustOptions{})
	if err != nil {
		return err
	}
	if chatnet.NormalizeFingerprint(info.Fingerprint) != chatnet.NormalizeFingerprint(fingerprint) {
		return errors.New("mã xác nhận của máy chủ vừa thay đổi, hãy kiểm tra lại")
	}
	a.mu.Lock()
	if a.cfg.Pins == nil {
		a.cfg.Pins = map[string]string{}
	}
	a.cfg.Pins[strings.ToLower(u.Host)] = info.Fingerprint
	cfg := a.cfg
	a.mu.Unlock()
	return config.Save(cfg)
}

func (a *App) Register(serverURL, username, displayName, password string) error {
	ctx, cancel := a.callCtx()
	defer cancel()
	_, err := a.reach(serverURL, "", func(c *chatnet.Client) error {
		return c.Register(ctx, protocol.RegisterRequest{
			Username: strings.TrimSpace(username), DisplayName: displayName, Password: password})
	})
	return err
}

func (a *App) RequestPasswordReset(serverURL, username string) error {
	ctx, cancel := a.callCtx()
	defer cancel()
	_, err := a.reach(serverURL, "", func(c *chatnet.Client) error {
		return c.RequestPasswordReset(ctx, strings.TrimSpace(username))
	})
	return err
}

// ChangePassword đổi mật khẩu của mình. Nếu đang dùng mật khẩu tạm thì sau khi
// đổi xong mới mở kết nối realtime.
func (a *App) ChangePassword(oldPassword, newPassword string) (protocol.User, error) {
	c, err := a.currentClient()
	if err != nil {
		return protocol.User{}, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	u, err := c.ChangePassword(ctx, oldPassword, newPassword)
	if err != nil {
		return u, err
	}
	a.mu.Lock()
	needWS := a.stopWS == nil
	a.mu.Unlock()
	if needWS {
		a.startSession(c)
	}
	return u, nil
}

// ---------- thành viên nhóm ----------

func (a *App) ListMembers(channelID int64) ([]int64, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) ([]int64, error) {
		return c.Members(ctx, channelID)
	})
}

func (a *App) AddMembers(channelID int64, userIDs []int64) (protocol.Channel, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.Channel, error) {
		return c.AddMembers(ctx, channelID, userIDs)
	})
}

// RemoveMember bớt một người khỏi nhóm (truyền id của mình để rời nhóm).
func (a *App) RemoveMember(channelID, userID int64) error {
	return a.withClientErr(func(ctx context.Context, c *chatnet.Client) error {
		return c.RemoveMember(ctx, channelID, userID)
	})
}

// ---------- quản trị ----------

func (a *App) AdminUsers() ([]protocol.AdminUser, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) ([]protocol.AdminUser, error) {
		return c.AdminUsers(ctx)
	})
}

func (a *App) AdminPending() (protocol.AdminPending, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.AdminPending, error) {
		return c.AdminPending(ctx)
	})
}

func (a *App) AdminCreateUser(username, displayName, password string, isAdmin bool) (protocol.User, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.User, error) {
		return c.AdminCreateUser(ctx, protocol.AdminCreateUserRequest{
			Username: strings.TrimSpace(username), DisplayName: displayName, Password: password, IsAdmin: isAdmin})
	})
}

func (a *App) ApproveUser(id int64) error {
	return a.withClientErr(func(ctx context.Context, c *chatnet.Client) error { return c.ApproveUser(ctx, id) })
}

func (a *App) AdminSetPassword(id int64, password string) error {
	return a.withClientErr(func(ctx context.Context, c *chatnet.Client) error { return c.AdminSetPassword(ctx, id, password) })
}

func (a *App) DeleteUser(id int64) error {
	return a.withClientErr(func(ctx context.Context, c *chatnet.Client) error { return c.DeleteUser(ctx, id) })
}

func (a *App) OpenDM(userID int64) (protocol.Channel, error) {
	c, err := a.currentClient()
	if err != nil {
		return protocol.Channel{}, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	return c.OpenDM(ctx, userID)
}

// History lấy tin nhắn cũ hơn before (0 = mới nhất).
func (a *App) History(channelID, before int64) ([]protocol.Message, error) {
	c, err := a.currentClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	return c.Messages(ctx, channelID, before, 50)
}

func (a *App) SendMessage(channelID int64, text string, attachmentIDs []int64, clientRef string) error {
	c, err := a.currentClient()
	if err != nil {
		return err
	}
	return c.Send(a.ctx, protocol.EvMessageSend, protocol.SendMessage{
		ChannelID: channelID, Text: text, AttachmentIDs: attachmentIDs, ClientRef: clientRef,
	})
}

// DeleteMessage xoá tin nhắn (người gửi trong 60 phút, quản trị mọi lúc).
func (a *App) DeleteMessage(id int64) (protocol.Message, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.Message, error) {
		return c.DeleteMessage(ctx, id)
	})
}

// DeleteAttachment bỏ một file khỏi tin nhắn.
func (a *App) DeleteAttachment(messageID, attachmentID int64) (protocol.Message, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.Message, error) {
		return c.DeleteAttachment(ctx, messageID, attachmentID)
	})
}

func (a *App) RenameChannel(id int64, name string) (protocol.Channel, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.Channel, error) {
		return c.RenameChannel(ctx, id, name)
	})
}

// ---------- ảnh đại diện ----------

// PickAndSetAvatar mở hộp thoại chọn ảnh rồi đặt làm ảnh đại diện.
// Trả về user mới, hoặc nil nếu người dùng hủy.
func (a *App) PickAndSetAvatar() (*protocol.User, error) {
	c, err := a.currentClient()
	if err != nil {
		return nil, err
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Chọn ảnh đại diện",
		Filters: []runtime.FileFilter{{DisplayName: "Ảnh", Pattern: "*.png;*.jpg;*.jpeg;*.gif;*.webp"}},
	})
	if err != nil || path == "" {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	u, err := c.UploadAvatar(ctx, path)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (a *App) RemoveAvatar() (protocol.User, error) {
	return withClient(a, func(ctx context.Context, c *chatnet.Client) (protocol.User, error) {
		return c.RemoveAvatar(ctx)
	})
}

// ---------- sao lưu / phục hồi (quản trị) ----------

// AdminBackup hỏi nơi lưu rồi tải bản sao lưu; trả về đường dẫn (rỗng nếu hủy).
func (a *App) AdminBackup() (string, error) {
	c, err := a.currentClient()
	if err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	dst, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Lưu bản sao lưu",
		DefaultFilename:  "chat-backup-" + time.Now().Format("20060102-150405") + ".zip",
		DefaultDirectory: home,
		Filters:          []runtime.FileFilter{{DisplayName: "Bản sao lưu (.zip)", Pattern: "*.zip"}},
	})
	if err != nil || dst == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(dst), ".zip") {
		dst += ".zip"
	}
	if err := c.AdminBackup(a.ctx, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// PickBackupFile mở hộp thoại chọn file sao lưu (.zip); rỗng nếu hủy.
func (a *App) PickBackupFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Chọn bản sao lưu để phục hồi",
		Filters: []runtime.FileFilter{{DisplayName: "Bản sao lưu (.zip)", Pattern: "*.zip"}},
	})
}

// AdminRestore gửi file sao lưu lên máy chủ để phục hồi; tiến trình phát qua upload:progress (key "restore").
func (a *App) AdminRestore(path string) (chatnet.RestoreResult, error) {
	c, err := a.currentClient()
	if err != nil {
		return chatnet.RestoreResult{}, err
	}
	return c.AdminRestore(a.ctx, path, func(sent, total int64) {
		runtime.EventsEmit(a.ctx, evUploadProg, UploadProgress{Key: "restore", Sent: sent, Total: total})
	})
}

// ---------- file ----------

// PickFiles mở hộp thoại chọn nhiều file.
func (a *App) PickFiles() ([]string, error) {
	exts := make([]string, 0, len(protocol.AllowedExtensions))
	for e := range protocol.AllowedExtensions {
		exts = append(exts, "*"+e)
	}
	sort.Strings(exts)
	return runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Chọn file đính kèm",
		Filters: []runtime.FileFilter{
			{DisplayName: "File được phép", Pattern: strings.Join(exts, ";")},
		},
	})
}

// UploadProgress được phát trong lúc upload.
type UploadProgress struct {
	Key   string `json:"key"`
	Sent  int64  `json:"sent"`
	Total int64  `json:"total"`
}

// UploadFile tải một file lên server; key do frontend đặt để theo dõi tiến trình.
func (a *App) UploadFile(key, path string) (protocol.Attachment, error) {
	c, err := a.currentClient()
	if err != nil {
		return protocol.Attachment{}, err
	}
	return c.Upload(a.ctx, path, func(sent, total int64) {
		runtime.EventsEmit(a.ctx, evUploadProg, UploadProgress{Key: key, Sent: sent, Total: total})
	})
}

// DownloadAttachment hỏi nơi lưu rồi tải file; trả về đường dẫn đã lưu
// (rỗng nếu người dùng hủy).
func (a *App) DownloadAttachment(id int64, name string) (string, error) {
	c, err := a.currentClient()
	if err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	dst, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Lưu file",
		DefaultFilename:  filepath.Base(name),
		DefaultDirectory: filepath.Join(home, "Downloads"),
	})
	if err != nil || dst == "" {
		return "", err
	}
	if err := c.Download(a.ctx, id, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// RevealInFolder mở thư mục chứa file trong Finder/Explorer.
func (a *App) RevealInFolder(path string) error {
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer", "/select,", path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	return cmd.Start()
}

// ---------- thông báo ----------

// Notify hiện thông báo hệ thống (frontend quyết định khi nào gọi).
func (a *App) Notify(title, body string) {
	a.mu.Lock()
	ok := a.notifyOK
	a.mu.Unlock()
	if !ok {
		return
	}
	err := runtime.SendNotification(a.ctx, runtime.NotificationOptions{
		ID:    strconv.FormatInt(time.Now().UnixNano(), 10),
		Title: title,
		Body:  body,
	})
	if err != nil {
		log.Println("gửi thông báo:", err)
	}
}

// ---------- xem trước ảnh ----------

// attachmentHandler phục vụ /attach/{id} cho thẻ <img> trong WebView bằng
// cách proxy tới server kèm token (WebView không cần biết token).
func (a *App) attachmentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var apiPath string
		if rest, ok := strings.CutPrefix(r.URL.Path, "/attach/"); ok {
			if id, err := strconv.ParseInt(rest, 10, 64); err == nil {
				apiPath = fmt.Sprintf("/api/files/%d?inline=1", id)
			}
		} else if rest, ok := strings.CutPrefix(r.URL.Path, "/avatar/"); ok {
			// /avatar/{userId}?v=<avatarVer>: v chỉ để WebView không dùng ảnh cache cũ.
			if id, err := strconv.ParseInt(rest, 10, 64); err == nil {
				apiPath = fmt.Sprintf("/api/avatars/%d", id)
			}
		}
		if apiPath == "" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		c, err := a.currentClient()
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		resp, err := c.Fetch(r.Context(), apiPath)
		if err != nil {
			http.Error(w, fmt.Sprint(err), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for _, h := range []string{"Content-Type", "Content-Length", "Cache-Control"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		io.Copy(w, resp.Body)
	})
}
