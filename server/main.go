// chat-server: máy chủ chat nội bộ.
//
//	chat-server [serve] [-addr :8443] [-data ./data] [-max-upload-mb 100] [-tls-cert f -tls-key f | -http]
//	chat-server cert     [-renew] [-data ./data]               (in mã xác nhận chứng chỉ tự ký)
//	chat-server useradd  -u <username> -p <mật khẩu> [-name "Tên hiển thị"] [-admin] [-data ./data]
//	chat-server passwd   -u <username> -p <mật khẩu mới> [-data ./data]
//	chat-server setadmin -u <username> [-off] [-data ./data]
//	chat-server import   -csv nhan-vien.csv [-data ./data]   (cột: username,tên hiển thị,mật khẩu)
//	chat-server backup   [-out file.zip] [-data ./data]
//	chat-server restore  -in file.zip [-data ./data]          (dừng server trước)
package main

import (
	"bufio"
	"context"
	"encoding/csv"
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
	"chatapp/server/internal/backup"
	"chatapp/server/internal/hub"
	"chatapp/server/internal/store"
	"chatapp/server/internal/tlscert"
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
	case "setadmin":
		err = setAdmin(args)
	case "import":
		err = importCSV(args)
	case "backup":
		err = backupCmd(args)
	case "restore":
		err = restoreCmd(args)
	case "cert":
		err = certCmd(args)
	default:
		err = fmt.Errorf("lệnh không hợp lệ %q (serve | useradd | passwd | setadmin | import | backup | restore | cert)", cmd)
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
	cert := fs.String("tls-cert", "", "file chứng chỉ TLS (PEM); bỏ trống = tự tạo chứng chỉ tự ký trong <data>/tls")
	key := fs.String("tls-key", "", "file khóa TLS (PEM)")
	plain := fs.Bool("http", false, "chạy HTTP không mã hoá (chỉ nên dùng khi thử nghiệm)")
	fs.Parse(args)

	certFile, keyFile, fingerprint, err := tlsFiles(*dataDir, *cert, *key, *plain)
	if err != nil {
		return err
	}

	st, err := openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	users, err := st.Users(context.Background())
	if err != nil {
		return err
	}
	admins, err := st.CountAdmins(context.Background())
	if err != nil {
		return err
	}
	switch {
	case len(users) == 0:
		slog.Warn("chưa có người dùng nào. Tạo tài khoản quản trị bằng: chat-server useradd -u admin -p <mật khẩu> -name \"Quản trị\" -admin")
	case admins == 0:
		slog.Warn("chưa có tài khoản quản trị nào. Cấp quyền bằng: chat-server setadmin -u <username>")
	}

	uploadDir := filepath.Join(*dataDir, "uploads")
	if err := os.MkdirAll(uploadDir, 0o750); err != nil {
		return err
	}
	srv := &api.Server{
		Store:     st,
		Auth:      auth.New(st),
		Hub:       hub.New(),
		DataDir:   *dataDir,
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
				srv.WithStore(func() {
					if err := st.PurgeExpiredSessions(ctx); err != nil {
						slog.Error("purge sessions", "err", err)
					}
				})
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		if *plain {
			slog.Warn("chat-server đang chạy HTTP KHÔNG mã hoá", "addr", *addr, "data", *dataDir, "maxUploadMB", *maxMB)
			errCh <- httpSrv.ListenAndServe()
			return
		}
		slog.Info("chat-server đang chạy", "addr", *addr, "scheme", "https", "data", *dataDir, "maxUploadMB", *maxMB,
			"cert", certFile, "fingerprint", fingerprint)
		errCh <- httpSrv.ListenAndServeTLS(certFile, keyFile)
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

type userOpts struct {
	dataDir, username, password, display string
	admin, off                           bool
	csv                                  string
}

func userFlags(name string, args []string) userOpts {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	d := fs.String("data", "./data", "thư mục dữ liệu")
	u := fs.String("u", "", "tên đăng nhập")
	p := fs.String("p", "", "mật khẩu (tối thiểu 8 ký tự)")
	n := fs.String("name", "", "tên hiển thị (useradd)")
	a := fs.Bool("admin", false, "cấp quyền quản trị (useradd)")
	off := fs.Bool("off", false, "bỏ quyền quản trị (setadmin)")
	c := fs.String("csv", "", "file CSV danh sách nhân viên (import)")
	fs.Parse(args)
	return userOpts{dataDir: *d, username: strings.ToLower(strings.TrimSpace(*u)), password: *p,
		display: strings.TrimSpace(*n), admin: *a, off: *off, csv: *c}
}

// addUser tạo một tài khoản active; trả lỗi dễ hiểu cho người dùng.
func addUser(st *store.Store, username, password, display string, admin bool) (protocol.User, error) {
	if username == "" {
		return protocol.User{}, errors.New("thiếu tên đăng nhập")
	}
	if err := auth.CheckPassword(password); err != nil {
		return protocol.User{}, err
	}
	if display == "" {
		display = username
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return protocol.User{}, err
	}
	u, err := st.CreateUser(context.Background(), username, display, hash, protocol.StatusActive, admin)
	if errors.Is(err, store.ErrExists) {
		return u, fmt.Errorf("username %q đã tồn tại", username)
	}
	return u, err
}

func userAdd(args []string) error {
	o := userFlags("useradd", args)
	if o.username == "" {
		return errors.New("thiếu -u <username>")
	}
	st, err := openStore(o.dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	u, err := addUser(st, o.username, o.password, o.display, o.admin)
	if err != nil {
		return err
	}
	role := ""
	if u.IsAdmin {
		role = ", quản trị"
	}
	fmt.Printf("Đã tạo người dùng #%d %s (%s%s)\n", u.ID, u.Username, u.DisplayName, role)
	return nil
}

func setAdmin(args []string) error {
	o := userFlags("setadmin", args)
	if o.username == "" {
		return errors.New("thiếu -u <username>")
	}
	st, err := openStore(o.dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.SetAdmin(context.Background(), o.username, !o.off); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("không tìm thấy username %q", o.username)
	} else if err != nil {
		return err
	}
	if o.off {
		fmt.Printf("Đã bỏ quyền quản trị của %s.\n", o.username)
	} else {
		fmt.Printf("%s giờ là quản trị (đăng nhập lại để thấy menu Quản trị).\n", o.username)
	}
	return nil
}

// importCSV tạo hàng loạt tài khoản từ file CSV (UTF-8, có thể có BOM).
// Dòng đầu được bỏ qua nếu ô đầu tiên là "username" (dòng tiêu đề).
func importCSV(args []string) error {
	o := userFlags("import", args)
	if o.csv == "" {
		return errors.New("thiếu -csv <file>")
	}
	f, err := os.Open(o.csv)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	if b, _ := br.Peek(3); string(b) == "\xef\xbb\xbf" {
		br.Discard(3)
	}
	r := csv.NewReader(br)
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	rows, err := r.ReadAll()
	if err != nil {
		return fmt.Errorf("đọc CSV: %w", err)
	}
	st, err := openStore(o.dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	created, failed := 0, 0
	for i, row := range rows {
		if len(row) == 0 || (len(row) == 1 && strings.TrimSpace(row[0]) == "") {
			continue
		}
		if i == 0 && strings.EqualFold(strings.TrimSpace(row[0]), "username") {
			continue // dòng tiêu đề
		}
		if len(row) < 3 {
			fmt.Printf("  dòng %d: cần 3 cột username,tên hiển thị,mật khẩu\n", i+1)
			failed++
			continue
		}
		username := strings.ToLower(strings.TrimSpace(row[0]))
		u, err := addUser(st, username, strings.TrimSpace(row[2]), strings.TrimSpace(row[1]), false)
		if err != nil {
			fmt.Printf("  dòng %d (%s): %v\n", i+1, username, err)
			failed++
			continue
		}
		// Mật khẩu trong CSV là mật khẩu tạm (file mẫu còn nằm trong gói cài):
		// bắt nhân viên đổi ở lần đăng nhập đầu.
		if err := st.RequirePasswordChange(context.Background(), u.ID); err != nil {
			return err
		}
		fmt.Printf("  đã tạo #%d %s (%s), phải đổi mật khẩu khi đăng nhập lần đầu\n", u.ID, u.Username, u.DisplayName)
		created++
	}
	fmt.Printf("Xong: tạo %d tài khoản, %d dòng lỗi.\n", created, failed)
	return nil
}

func passwd(args []string) error {
	o := userFlags("passwd", args)
	username, password := o.username, o.password
	if username == "" {
		return errors.New("thiếu -u <username>")
	}
	if err := auth.CheckPassword(password); err != nil {
		return err
	}
	st, err := openStore(o.dataDir)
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

func backupCmd(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dataDir := fs.String("data", "./data", "thư mục dữ liệu")
	out := fs.String("out", "", "file sao lưu (mặc định chat-backup-<thời gian>.zip)")
	fs.Parse(args)
	if *out == "" {
		*out = backup.FileName(time.Now())
	}
	st, err := openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	if err := backup.Write(context.Background(), st, filepath.Join(*dataDir, "uploads"), *dataDir, f); err != nil {
		f.Close()
		os.Remove(*out)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println("Đã sao lưu vào", *out)
	return nil
}

func restoreCmd(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	dataDir := fs.String("data", "./data", "thư mục dữ liệu")
	in := fs.String("in", "", "file sao lưu (.zip)")
	fs.Parse(args)
	if *in == "" {
		return errors.New("thiếu -in <file.zip>")
	}
	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		return err
	}
	staging := filepath.Join(*dataDir, fmt.Sprintf(".restore-staging-%d", time.Now().UnixNano()))
	defer os.RemoveAll(staging)
	m, err := backup.Stage(context.Background(), *in, staging)
	if err != nil {
		return err
	}
	old, err := backup.Swap(*dataDir, staging)
	if err != nil {
		return err
	}
	fmt.Printf("Đã phục hồi bản sao lưu lúc %s. Dữ liệu cũ được giữ ở %s\n", m.CreatedAt.Local().Format("02/01/2006 15:04"), old)
	fmt.Println("Lưu ý: nếu server đang chạy, hãy khởi động lại server.")
	return nil
}

// tlsFiles chọn chứng chỉ cho serve: file người dùng chỉ định, hoặc chứng chỉ tự
// ký trong <data>/tls (tạo nếu chưa có). plain=true: chạy HTTP, không cần chứng chỉ.
func tlsFiles(dataDir, cert, key string, plain bool) (certFile, keyFile, fingerprint string, err error) {
	if plain {
		if cert != "" || key != "" {
			return "", "", "", errors.New("-http không dùng cùng -tls-cert/-tls-key")
		}
		return "", "", "", nil
	}
	if (cert == "") != (key == "") {
		return "", "", "", errors.New("-tls-cert và -tls-key phải đi cùng nhau")
	}
	if cert == "" {
		var created bool
		cert, key, created, err = tlscert.Ensure(filepath.Join(dataDir, "tls"))
		if err != nil {
			return "", "", "", fmt.Errorf("tạo chứng chỉ tự ký: %w", err)
		}
		if created {
			slog.Info("đã tạo chứng chỉ tự ký", "cert", cert)
		}
	}
	c, err := tlscert.Load(cert)
	if err != nil {
		return "", "", "", err
	}
	return cert, key, tlscert.Fingerprint(c), nil
}

// certCmd in mã xác nhận (fingerprint) của chứng chỉ tự ký, tạo nếu chưa có.
// -renew tạo khoá mới: mọi client sẽ phải xác nhận lại.
func certCmd(args []string) error {
	fs := flag.NewFlagSet("cert", flag.ExitOnError)
	dataDir := fs.String("data", "./data", "thư mục dữ liệu")
	renew := fs.Bool("renew", false, "tạo chứng chỉ và khoá mới (client phải xác nhận lại)")
	certPath := fs.String("tls-cert", "", "in mã xác nhận của file chứng chỉ này thay cho chứng chỉ tự ký")
	fs.Parse(args)

	path := *certPath
	if path == "" {
		dir := filepath.Join(*dataDir, "tls")
		if *renew {
			if err := tlscert.Generate(dir); err != nil {
				return err
			}
		} else if _, _, _, err := tlscert.Ensure(dir); err != nil {
			return err
		}
		path, _ = tlscert.Paths(dir)
	}
	c, err := tlscert.Load(path)
	if err != nil {
		return err
	}
	fmt.Println(tlscert.Fingerprint(c))
	return nil
}
