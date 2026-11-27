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
	a.mu.Lock()
	caFile := a.cfg.CAFile
	a.mu.Unlock()
	c, err := chatnet.New(serverURL, caFile, "")
	if err != nil {
		return protocol.User{}, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	lr, err := c.Login(ctx, strings.TrimSpace(username), password)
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
	a.startSession(c)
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
	c, err := chatnet.New(cfg.ServerURL, cfg.CAFile, cfg.Token)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	u, err := c.Me(ctx)
	if errors.Is(err, chatnet.ErrUnauthorized) {
		a.clearToken()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.startSession(c)
	return &u, nil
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

func (a *App) CreateChannel(name string) (protocol.Channel, error) {
	c, err := a.currentClient()
	if err != nil {
		return protocol.Channel{}, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	return c.CreateChannel(ctx, name)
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
		rest, ok := strings.CutPrefix(r.URL.Path, "/attach/")
		id, err := strconv.ParseInt(rest, 10, 64)
		if !ok || err != nil || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		c, err := a.currentClient()
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		resp, err := c.FetchFile(r.Context(), id, true)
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
