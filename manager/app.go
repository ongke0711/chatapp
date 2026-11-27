package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sync"
	"time"

	"chatapp/manager/internal/ops"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// LogLine là một dòng nhật ký thao tác gửi lên giao diện (sự kiện "log").
type LogLine struct {
	Level string `json:"level"`
	Text  string `json:"text"`
	Time  string `json:"time"`
}

type App struct {
	ctx  context.Context
	ops  *ops.Ops
	busy sync.Mutex
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	o := &ops.Ops{
		Dir:        `C:\ChatServer`,
		PackageDir: filepath.Dir(self),
		Self:       self,
		Desktop:    filepath.Join(os.Getenv("PUBLIC"), "Desktop"),
		StartMenu:  filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`),
		Run:        ops.ExecRunner{},
	}
	if goruntime.GOOS != "windows" {
		// Chạy thử giao diện trên máy phát triển: thư mục tạm, không đụng hệ thống.
		o.Dir = filepath.Join(os.TempDir(), "ChatServer-dev")
		o.Desktop, o.StartMenu = "", ""
	}
	o.Log = func(level, msg string) {
		runtime.EventsEmit(ctx, "log", LogLine{Level: level, Text: msg, Time: time.Now().Format("15:04:05")})
	}
	a.ops = o
}

// run chạy một thao tác dài; chỉ một thao tác tại một thời điểm.
func (a *App) run(f func() error) error {
	if !a.busy.TryLock() {
		return errors.New("đang có thao tác khác chạy, vui lòng chờ")
	}
	defer a.busy.Unlock()
	if goruntime.GOOS != "windows" {
		return errors.New("trình quản lý chỉ chạy trên Windows")
	}
	err := f()
	if err != nil {
		a.ops.Log("error", err.Error())
	}
	return err
}

// Status trả về trạng thái hiện tại (gọi định kỳ từ giao diện).
func (a *App) Status() ops.Status {
	st := a.ops.Status()
	st.UnsupportedOS = goruntime.GOOS != "windows"
	return st
}

// Healthy chỉ kiểm tra máy chủ có trả lời không (nhanh, dùng để làm mới liên tục).
func (a *App) Healthy() bool { return a.ops.Healthy(a.ops.Port()) }

func (a *App) Install(opt ops.InstallOptions) error {
	return a.run(func() error { return a.ops.Install(opt) })
}

func (a *App) Start() error   { return a.run(a.ops.Start) }
func (a *App) Stop() error    { return a.run(a.ops.Stop) }
func (a *App) Restart() error { return a.run(a.ops.Restart) }

func (a *App) SetAutostart(on bool) error {
	return a.run(func() error { return a.ops.SetAutostart(on) })
}

// Backup hỏi nơi lưu rồi sao lưu; trả về đường dẫn (rỗng nếu huỷ).
func (a *App) Backup() (string, error) {
	os.MkdirAll(a.ops.BackupDir(), 0o755)
	dst, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Lưu bản sao lưu",
		DefaultDirectory: a.ops.BackupDir(),
		DefaultFilename:  "chat-backup-" + time.Now().Format("20060102-150405") + ".zip",
		Filters:          []runtime.FileFilter{{DisplayName: "Bản sao lưu (.zip)", Pattern: "*.zip"}},
	})
	if err != nil || dst == "" {
		return "", err
	}
	if filepath.Ext(dst) == "" {
		dst += ".zip"
	}
	return dst, a.run(func() error { return a.ops.Backup(dst) })
}

// ReadLog trả về phần cuối nhật ký máy chủ.
func (a *App) ReadLog() string {
	s, err := a.ops.LogTail(64 << 10)
	if err != nil {
		return "(chưa có nhật ký: " + a.ops.LogFile() + ")"
	}
	return s
}

// Open mở thư mục cài / dữ liệu / sao lưu trong Explorer, hoặc nhật ký bằng Notepad.
func (a *App) Open(what string) error {
	var cmd *exec.Cmd
	switch what {
	case "install":
		cmd = exec.Command("explorer", a.ops.Dir)
	case "data":
		cmd = exec.Command("explorer", a.ops.DataDir())
	case "backup":
		os.MkdirAll(a.ops.BackupDir(), 0o755)
		cmd = exec.Command("explorer", a.ops.BackupDir())
	case "log":
		cmd = exec.Command("notepad", a.ops.LogFile())
	default:
		return errors.New("không rõ mục cần mở")
	}
	return cmd.Start()
}

// Uninstall gỡ máy chủ; nếu trình quản lý đang chạy từ thư mục cài thì tự đóng để dọn dẹp.
func (a *App) Uninstall(deleteData bool) error {
	return a.run(func() error {
		mustExit, err := a.ops.Uninstall(deleteData)
		if err == nil && mustExit {
			go func() {
				time.Sleep(2500 * time.Millisecond)
				runtime.Quit(a.ctx)
			}()
		}
		return err
	})
}
