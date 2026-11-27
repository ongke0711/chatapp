// chat-server: máy chủ chat nội bộ.
//
//	chat-server [serve] [-addr :8443] [-data ./data] [-max-upload-mb 100] [-tls-cert f -tls-key f]
//	chat-server useradd -u <username> -p <mật khẩu> [-name "Tên hiển thị"] [-data ./data]
//	chat-server passwd  -u <username> -p <mật khẩu mới> [-data ./data]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"chatapp/server/internal/api"
	"chatapp/server/internal/auth"
	"chatapp/server/internal/hub"
	"chatapp/server/internal/store"
	"chatapp/shared/protocol"
)

func main() {
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "useradd":
		err = userAdd(args)
	case "passwd":
		err = passwd(args)
	default:
		err = fmt.Errorf("lệnh không hợp lệ %q (serve | useradd | passwd)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "lỗi:", err)
		os.Exit(1)
	}
}

func openStore(dataDir string) (*store.Store, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	return store.Open(filepath.Join(dataDir, "chat.db"))
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":8443", "địa chỉ lắng nghe")
	dataDir := fs.String("data", "./data", "thư mục dữ liệu (chat.db, uploads/)")
	maxMB := fs.Int64("max-upload-mb", protocol.DefaultMaxUpload>>20, "dung lượng tối đa mỗi file (MB)")
	cert := fs.String("tls-cert", "", "file chứng chỉ TLS (PEM); bỏ trống = HTTP")
	key := fs.String("tls-key", "", "file khóa TLS (PEM)")
	fs.Parse(args)

	st, err := openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	users, err := st.Users(context.Background())
	if err != nil {
		return err
	}
	if len(users) == 0 {
		slog.Warn("chưa có người dùng nào. Tạo tài khoản bằng: chat-server useradd -u admin -p <mật khẩu> -name \"Quản trị\"")
	}

	uploadDir := filepath.Join(*dataDir, "uploads")
	if err := os.MkdirAll(uploadDir, 0o750); err != nil {
		return err
	}
	srv := &api.Server{
		Store:     st,
		Auth:      auth.New(st),
		Hub:       hub.New(),
		UploadDir: uploadDir,
		MaxUpload: *maxMB << 20,
	}
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Dọn phiên hết hạn mỗi giờ.
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := st.PurgeExpiredSessions(ctx); err != nil {
					slog.Error("purge sessions", "err", err)
				}
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		scheme := "http"
		if *cert != "" {
			scheme = "https"
		}
		slog.Info("chat-server đang chạy", "addr", *addr, "scheme", scheme, "data", *dataDir, "maxUploadMB", *maxMB)
		if *cert != "" {
			errCh <- httpSrv.ListenAndServeTLS(*cert, *key)
		} else {
			errCh <- httpSrv.ListenAndServe()
		}
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("đang tắt server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpSrv.Shutdown(shutdownCtx)
	}
	return nil
}

func userFlags(name string, args []string) (dataDir, username, password, display string) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	d := fs.String("data", "./data", "thư mục dữ liệu")
	u := fs.String("u", "", "tên đăng nhập")
	p := fs.String("p", "", "mật khẩu (tối thiểu 8 ký tự)")
	n := fs.String("name", "", "tên hiển thị (useradd)")
	fs.Parse(args)
	return *d, strings.TrimSpace(*u), *p, strings.TrimSpace(*n)
}

func checkPassword(pw string) error {
	if len([]rune(pw)) < 8 {
		return errors.New("mật khẩu phải có ít nhất 8 ký tự")
	}
	return nil
}

func userAdd(args []string) error {
	dataDir, username, password, display := userFlags("useradd", args)
	if username == "" {
		return errors.New("thiếu -u <username>")
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	if display == "" {
		display = username
	}
	st, err := openStore(dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	u, err := st.CreateUser(context.Background(), username, display, hash)
	if errors.Is(err, store.ErrExists) {
		return fmt.Errorf("username %q đã tồn tại", username)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Đã tạo người dùng #%d %s (%s)\n", u.ID, u.Username, u.DisplayName)
	return nil
}

func passwd(args []string) error {
	dataDir, username, password, _ := userFlags("passwd", args)
	if username == "" {
		return errors.New("thiếu -u <username>")
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	st, err := openStore(dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := st.SetPassword(context.Background(), username, hash); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("không tìm thấy username %q", username)
	} else if err != nil {
		return err
	}
	fmt.Println("Đã đổi mật khẩu; các phiên đăng nhập cũ đã bị hủy.")
	return nil
}
