package ops

import (
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"chatapp/shared/certfp"
)

// fakeRunner ghi lại lệnh; useradd trả lỗi "đã tồn tại" nếu existing=true.
type fakeRunner struct {
	mu       sync.Mutex
	calls    []string
	existing bool
	onRun    func(name string, args []string)
	started  []string
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, filepath.Base(name)+" "+strings.Join(args, " "))
	f.mu.Unlock()
	if f.onRun != nil {
		f.onRun(name, args)
	}
	if len(args) > 0 && args[0] == "useradd" && f.existing {
		return `lỗi: username "admin" đã tồn tại`, fmt.Errorf("exit status 1")
	}
	return "ok", nil
}

func (f *fakeRunner) Start(name string, args ...string) error {
	f.started = append(f.started, name+" "+strings.Join(args, " "))
	return nil
}

func (f *fakeRunner) has(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

// healthServer giả lập /api/health; trả về cổng và hàm bật/tắt.
func healthServer(t *testing.T) (int, func(bool)) {
	var mu sync.Mutex
	up := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !up {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(srv.Close)
	var port int
	fmt.Sscanf(srv.URL[strings.LastIndex(srv.URL, ":")+1:], "%d", &port)
	return port, func(v bool) { mu.Lock(); up = v; mu.Unlock() }
}

func newOps(t *testing.T, run *fakeRunner) (*Ops, string) {
	root := t.TempDir()
	pkg := filepath.Join(root, "goi-cai")
	os.MkdirAll(pkg, 0o755)
	os.WriteFile(filepath.Join(pkg, ServerExe), []byte("server-binary"), 0o755)
	os.WriteFile(filepath.Join(pkg, ManagerExe), []byte("manager-binary"), 0o755)
	os.WriteFile(filepath.Join(pkg, "nhan-vien.csv"), []byte("\ufeffusername,ten,mat_khau\nlan,Lan,DoiMatKhau1\n\nminh,Minh,DoiMatKhau2\n"), 0o644)
	o := &Ops{
		Dir:        filepath.Join(root, "ChatServer"),
		PackageDir: pkg,
		Self:       filepath.Join(pkg, ManagerExe),
		Desktop:    filepath.Join(root, "Desktop"),
		StartMenu:  filepath.Join(root, "StartMenu"),
		Run:        run,
		Sleep:      func(time.Duration) {},
	}
	return o, root
}

func TestInstall(t *testing.T) {
	port, setUp := healthServer(t)
	run := &fakeRunner{onRun: func(name string, args []string) {
		if name == "schtasks" && args[0] == "/Run" {
			setUp(true)
		}
	}}
	o, _ := newOps(t, run)
	var logs []string
	o.Log = func(level, msg string) { logs = append(logs, level+": "+msg) }

	// lần đầu bắt buộc có quản trị
	if err := o.Install(InstallOptions{Port: port}); err == nil || !strings.Contains(err.Error(), "tên đăng nhập") {
		t.Fatalf("thiếu quản trị: %v", err)
	}
	opt := InstallOptions{Port: port, AdminUser: " Admin ", AdminPass: "MatKhau123", ImportCSV: true, NoSleep: true}
	if err := o.Install(opt); err != nil {
		t.Fatalf("cài: %v\n%s", err, strings.Join(logs, "\n"))
	}
	if b, _ := os.ReadFile(o.Exe()); string(b) != "server-binary" {
		t.Fatal("chưa chép chat-server.exe")
	}
	if b, _ := os.ReadFile(filepath.Join(o.Dir, ManagerExe)); string(b) != "manager-binary" {
		t.Fatal("chưa chép trình quản lý")
	}
	if o.Port() != port {
		t.Fatalf("port.txt = %d", o.Port())
	}
	for _, want := range []string{
		"chat-server.exe useradd -u admin -p MatKhau123 -name Quản trị -admin",
		"chat-server.exe import -csv",
		"netsh advfirewall firewall add rule name=Chat noi bo dir=in action=allow protocol=TCP localport=",
		"schtasks /Create /TN ChatNoiBo-Server /XML",
		"powercfg /change standby-timeout-ac 0",
		"schtasks /Run /TN ChatNoiBo-Server",
	} {
		if !run.has(want) {
			t.Errorf("thiếu lệnh %q\n%s", want, strings.Join(run.calls, "\n"))
		}
	}
	info, err := os.ReadFile(filepath.Join(o.Dir, "thong-tin.txt"))
	if err != nil || !strings.Contains(string(info), "MÁY CHỦ CHAT NỘI BỘ") {
		t.Fatalf("thong-tin.txt: %v", err)
	}

	// cập nhật: đã có dữ liệu -> không bắt tạo quản trị; quản trị trùng -> setadmin
	os.WriteFile(filepath.Join(o.DataDir(), "chat.db"), []byte("db"), 0o644)
	run.calls, run.existing = nil, true
	setUp(false)
	if err := o.Install(InstallOptions{Port: port}); err != nil {
		t.Fatalf("cập nhật: %v", err)
	}
	if run.has("chat-server.exe useradd") {
		t.Error("cập nhật không được tạo quản trị khi không chọn")
	}
	run.calls = nil
	setUp(false)
	if err := o.Install(InstallOptions{Port: port, CreateAdmin: true, AdminUser: "admin", AdminPass: "MatKhau123"}); err != nil {
		t.Fatalf("cập nhật + quản trị trùng: %v", err)
	}
	if !run.has("chat-server.exe setadmin -u admin") {
		t.Errorf("phải cấp quyền khi tài khoản đã có:\n%s", strings.Join(run.calls, "\n"))
	}
}

func TestInstallFromInstalledCopy(t *testing.T) {
	o, _ := newOps(t, &fakeRunner{})
	o.PackageDir = o.Dir
	os.MkdirAll(o.Dir, 0o755)
	os.WriteFile(filepath.Join(o.Dir, ServerExe), []byte("x"), 0o755)
	if err := o.Install(InstallOptions{Port: 8443, AdminUser: "admin", AdminPass: "MatKhau123"}); err == nil {
		t.Fatal("không được cài từ chính thư mục cài")
	}
	if st := o.Status(); st.PackageExe || !st.FromInstall {
		t.Fatalf("status: %+v", st)
	}
}

func TestStatusAndStartStop(t *testing.T) {
	port, setUp := healthServer(t)
	run := &fakeRunner{onRun: func(name string, args []string) {
		if name == "schtasks" && args[0] == "/Run" {
			setUp(true)
		}
		if name == "schtasks" && args[0] == "/End" {
			setUp(false)
		}
	}}
	o, _ := newOps(t, run)
	os.MkdirAll(o.Dir, 0o755)
	os.WriteFile(o.portFile(), []byte(fmt.Sprint(port)), 0o644)

	st := o.Status()
	if st.Running || st.Port != port || !st.PackageExe || st.CSVRows != 2 {
		t.Fatalf("status: %+v", st)
	}
	if err := o.Start(); err != nil || !o.Healthy(port) {
		t.Fatalf("start: %v", err)
	}
	if err := o.Stop(); err != nil || o.Healthy(port) {
		t.Fatalf("stop: %v", err)
	}
	if err := o.SetAutostart(false); err != nil || !run.has("schtasks /Change /TN ChatNoiBo-Server /DISABLE") {
		t.Fatalf("autostart: %v", err)
	}
}

func TestUninstall(t *testing.T) {
	run := &fakeRunner{}
	o, _ := newOps(t, run)
	os.MkdirAll(o.DataDir(), 0o755)
	os.WriteFile(filepath.Join(o.DataDir(), "chat.db"), []byte("db"), 0o644)
	os.WriteFile(o.Exe(), []byte("x"), 0o755)
	os.WriteFile(filepath.Join(o.Dir, ManagerExe), []byte("x"), 0o755)

	// giữ dữ liệu, trình quản lý chạy từ gói: xoá được ngay
	exit, err := o.Uninstall(false)
	if err != nil || exit {
		t.Fatalf("gỡ: %v %v", exit, err)
	}
	if fileExists(o.Exe()) || fileExists(filepath.Join(o.Dir, ManagerExe)) || !fileExists(filepath.Join(o.DataDir(), "chat.db")) {
		t.Fatal("gỡ (giữ dữ liệu) sai")
	}
	if !run.has("schtasks /Delete /TN ChatNoiBo-Server /F") || !run.has("netsh advfirewall firewall delete rule name=Chat noi bo") {
		t.Fatalf("lệnh gỡ:\n%s", strings.Join(run.calls, "\n"))
	}

	// xoá dữ liệu khi trình quản lý chạy từ thư mục cài: hẹn xoá sau khi thoát
	o.Self = filepath.Join(o.Dir, ManagerExe)
	exit, err = o.Uninstall(true)
	if err != nil || !exit || len(run.started) != 1 || !strings.Contains(run.started[0], "rmdir /s /q") {
		t.Fatalf("gỡ + xoá dữ liệu: %v %v %v", exit, err, run.started)
	}
}

func TestTaskXMLAndEncoding(t *testing.T) {
	x := TaskXML(`C:\ChatServer\chat-server.exe`, `C:\ChatServer\data`, `C:\ChatServer\server.log`, 9000)
	for _, want := range []string{"<UserId>S-1-5-18</UserId>", "<BootTrigger>", "<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>",
		"<Count>999</Count>", `serve -addr :9000 -data &quot;C:\ChatServer\data&quot; &gt;&gt; &quot;C:\ChatServer\server.log&quot; 2&gt;&amp;1`} {
		if !strings.Contains(x, want) {
			t.Errorf("TaskXML thiếu %q", want)
		}
	}
	b := utf16File("Máy")
	if b[0] != 0xFF || b[1] != 0xFE || len(b) != 2+3*2 {
		t.Fatalf("utf16File: % x", b)
	}
	// EncodePS: base64 của UTF-16LE
	enc := EncodePS("đ")
	if enc != "EQE=" { // U+0111 -> 11 01
		t.Fatalf("EncodePS = %s", enc)
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		opt InstallOptions
		ok  bool
	}{
		{InstallOptions{Port: 0}, false},
		{InstallOptions{Port: 8443, AdminUser: "ad", AdminPass: "MatKhau123"}, false},
		{InstallOptions{Port: 8443, AdminUser: "Quản trị", AdminPass: "MatKhau123"}, false},
		{InstallOptions{Port: 8443, AdminUser: "admin", AdminPass: "ngan"}, false},
		{InstallOptions{Port: 8443, AdminUser: "admin", AdminPass: "MatKhau123"}, true},
	}
	for i, c := range cases {
		err := c.opt.Validate(true)
		if (err == nil) != c.ok {
			t.Errorf("case %d: %v", i, err)
		}
	}
	o := InstallOptions{Port: 8443, AdminUser: "admin", AdminPass: "MatKhau123", CreateAdmin: true}
	o.Validate(false)
	if o.AdminName != "Quản trị" {
		t.Errorf("tên mặc định: %q", o.AdminName)
	}
}

func TestHealthyHTTPSAndFingerprint(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	var port int
	fmt.Sscanf(srv.URL[strings.LastIndex(srv.URL, ":")+1:], "%d", &port)
	o, _ := newOps(t, &fakeRunner{})
	if !o.Healthy(port) {
		t.Fatal("máy chủ HTTPS tự ký phải được coi là đang chạy")
	}

	if o.Fingerprint() != "" {
		t.Fatal("chưa có chứng chỉ mà vẫn có mã")
	}
	os.MkdirAll(filepath.Dir(o.CertFile()), 0o755)
	os.WriteFile(o.CertFile(), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644)
	if got, want := o.Fingerprint(), certfp.Of(srv.Certificate()); got != want || len(got) != 79 {
		t.Fatalf("Fingerprint = %q, muốn %q", got, want)
	}
}
