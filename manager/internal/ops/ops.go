// Package ops thực hiện các thao tác quản lý máy chủ Chat nội bộ trên Windows:
// cài đặt / cập nhật, bật, tắt, tự chạy khi bật máy, sao lưu, gỡ cài đặt.
//
// Tương thích với bộ cài cũ bằng .bat (deploy/windows/cai-dat.ps1): cùng thư mục
// C:\ChatServer, cùng tên tác vụ Task Scheduler và quy tắc tường lửa, nên dùng xen kẽ được.
package ops

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"chatapp/shared/certfp"
)

const (
	TaskName       = "ChatNoiBo-Server"
	FirewallRule   = "Chat noi bo"
	ServerExe      = "chat-server.exe"
	ManagerExe     = "QuanLyMayChu.exe"
	DefaultPort    = 8443
	ShortcutName   = "Máy chủ Chat"
	oldShortcutPat = "Máy chủ Chat - *.lnk" // lối tắt do bộ cài .bat tạo
)

// Runner chạy chương trình ngoài, trả về stdout+stderr.
type Runner interface {
	Run(name string, args ...string) (string, error)
}

// Logger nhận dòng nhật ký thao tác; level: info | ok | warn | error.
type Logger func(level, msg string)

// Ops gom các đường dẫn và công cụ; tạo bằng New.
type Ops struct {
	Dir        string // thư mục cài, mặc định C:\ChatServer
	PackageDir string // thư mục chứa QuanLyMayChu.exe đang chạy (gói cài hoặc thư mục cài)
	Self       string // đường dẫn QuanLyMayChu.exe đang chạy
	Desktop    string // Desktop chung (Public)
	StartMenu  string // Start Menu chung
	Run        Runner
	Log        Logger
	HTTP       *http.Client
	Sleep      func(time.Duration)
}

func (o *Ops) DataDir() string   { return filepath.Join(o.Dir, "data") }
func (o *Ops) Exe() string       { return filepath.Join(o.Dir, ServerExe) }
func (o *Ops) LogFile() string   { return filepath.Join(o.Dir, "server.log") }
func (o *Ops) BackupDir() string { return filepath.Join(o.Dir, "sao-luu") }
func (o *Ops) portFile() string  { return filepath.Join(o.Dir, "port.txt") }

func (o *Ops) logf(level, format string, a ...any) {
	if o.Log != nil {
		o.Log(level, fmt.Sprintf(format, a...))
	}
}

// ---------- trạng thái ----------

// Status là trạng thái máy chủ hiển thị trên giao diện.
type Status struct {
	Installed     bool     `json:"installed"`     // đã có tác vụ tự chạy
	HasData       bool     `json:"hasData"`       // đã có chat.db
	Running       bool     `json:"running"`       // trả lời /api/health
	Autostart     bool     `json:"autostart"`     // tác vụ đang bật
	Port          int      `json:"port"`          //
	Addresses     []string `json:"addresses"`     // địa chỉ để nhập vào ứng dụng
	Fingerprint   string   `json:"fingerprint"`   // mã xác nhận chứng chỉ HTTPS, "" nếu chưa có
	Dir           string   `json:"dir"`           //
	PackageExe    bool     `json:"packageExe"`    // có chat-server.exe cạnh trình quản lý (gói cài)
	FromInstall   bool     `json:"fromInstall"`   // trình quản lý đang chạy từ thư mục cài
	CSVRows       int      `json:"csvRows"`       // số dòng nhân viên trong nhan-vien.csv của gói
	TaskState     string   `json:"taskState"`     // Ready | Running | Disabled | None
	UnsupportedOS bool     `json:"unsupportedOS"` // không phải Windows
}

// Port đọc cổng đã cài (port.txt), mặc định 8443.
func (o *Ops) Port() int {
	b, err := os.ReadFile(o.portFile())
	if err != nil {
		return DefaultPort
	}
	p, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil || p < 1 || p > 65535 {
		return DefaultPort
	}
	return p
}

// localHTTP gọi máy chủ trên chính máy này. Máy chủ dùng chứng chỉ tự ký và chỉ
// được gọi qua 127.0.0.1 để kiểm tra sống/chết, nên bỏ kiểm tra chứng chỉ.
var localHTTP = &http.Client{
	Timeout: 2 * time.Second,
	Transport: &http.Transport{
		Proxy:           nil,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // chỉ 127.0.0.1
	},
}

// Healthy cho biết máy chủ có đang trả lời ở cổng port không (HTTPS, hoặc HTTP
// nếu máy chủ chạy với -http).
func (o *Ops) Healthy(port int) bool {
	c := o.HTTP
	if c == nil {
		c = localHTTP
	}
	for _, scheme := range []string{"https", "http"} {
		resp, err := c.Get(fmt.Sprintf("%s://127.0.0.1:%d/api/health", scheme, port))
		if err != nil {
			continue
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return true
		}
	}
	return false
}

// CertFile là chứng chỉ tự ký chat-server tạo trong thư mục dữ liệu.
func (o *Ops) CertFile() string { return filepath.Join(o.DataDir(), "tls", "server.crt") }

// Fingerprint đọc mã xác nhận chứng chỉ HTTPS của máy chủ ("" nếu chưa có).
// Nhân viên so mã này khi ứng dụng hỏi lúc kết nối lần đầu.
func (o *Ops) Fingerprint() string {
	b, err := os.ReadFile(o.CertFile())
	if err != nil {
		return ""
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return ""
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return ""
	}
	return certfp.Of(c)
}

// TaskState trả về Ready | Running | Disabled | None (chưa có tác vụ).
// Dùng PowerShell vì kết quả không phụ thuộc ngôn ngữ Windows (schtasks thì có).
func (o *Ops) TaskState() string {
	out, err := o.PS(`$t = Get-ScheduledTask -TaskName '` + TaskName + `' -ErrorAction SilentlyContinue; if ($t) { $t.State.ToString() } else { 'None' }`)
	if err != nil {
		return "None"
	}
	s := strings.TrimSpace(out)
	if s == "" {
		return "None"
	}
	return s
}

func (o *Ops) Status() Status {
	st := Status{Dir: o.Dir, Port: o.Port()}
	st.TaskState = o.TaskState()
	st.Installed = st.TaskState != "None"
	st.Autostart = st.Installed && st.TaskState != "Disabled"
	st.HasData = fileExists(filepath.Join(o.DataDir(), "chat.db"))
	st.Running = o.Healthy(st.Port)
	st.Addresses = Addresses(st.Port)
	st.Fingerprint = o.Fingerprint()
	st.PackageExe = o.PackageDir != "" && fileExists(filepath.Join(o.PackageDir, ServerExe))
	st.FromInstall = o.PackageDir != "" && samePath(o.PackageDir, o.Dir)
	if st.FromInstall {
		st.PackageExe = false // đang chạy bản đã cài: không có gói mới để cài
	}
	st.CSVRows = csvRows(filepath.Join(o.PackageDir, "nhan-vien.csv"))
	return st
}

// Addresses liệt kê địa chỉ https:// theo IPv4 trong mạng (bỏ loopback, link-local).
func Addresses(port int) []string {
	out := []string{}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipn.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, fmt.Sprintf("https://%s:%d", ip, port))
		}
	}
	return out
}

func csvRows(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n := 0
	for i, line := range strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || (i == 0 && strings.HasPrefix(strings.ToLower(line), "username")) {
			continue
		}
		n++
	}
	return n
}

// ---------- bật / tắt ----------

// Start chạy tác vụ và chờ máy chủ trả lời.
func (o *Ops) Start() error {
	port := o.Port()
	if o.Healthy(port) {
		o.logf("ok", "Máy chủ đang chạy rồi.")
		return nil
	}
	if _, err := o.Run.Run("schtasks", "/Run", "/TN", TaskName); err != nil {
		return fmt.Errorf("không chạy được tác vụ %s: %w", TaskName, err)
	}
	o.logf("info", "Đang khởi động máy chủ…")
	if !o.waitHealthy(port, true, 20) {
		tail, _ := o.LogTail(1500)
		return fmt.Errorf("máy chủ chưa trả lời sau 20 giây (cổng %d có thể đang bị chương trình khác dùng).\nCuối nhật ký:\n%s", port, tail)
	}
	o.logf("ok", "Đã BẬT máy chủ (cổng %d).", port)
	return nil
}

// Stop dừng tác vụ và tiến trình chat-server.exe của thư mục cài.
func (o *Ops) Stop() error {
	o.Run.Run("schtasks", "/End", "/TN", TaskName) // lỗi = tác vụ không chạy: bỏ qua
	o.PS(`Get-Process -Name 'chat-server' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq '` + psQuote(o.Exe()) + `' } | Stop-Process -Force -ErrorAction SilentlyContinue`)
	if !o.waitHealthy(o.Port(), false, 8) {
		return errors.New("không tắt được máy chủ; hãy thử lại hoặc khởi động lại máy")
	}
	o.logf("ok", "Đã TẮT máy chủ. Nhân viên sẽ thấy \"Mất kết nối\" cho tới khi bật lại.")
	return nil
}

func (o *Ops) Restart() error {
	if err := o.Stop(); err != nil {
		return err
	}
	return o.Start()
}

// SetAutostart bật/tắt việc tự chạy khi bật máy (máy chủ đang chạy không bị ảnh hưởng).
func (o *Ops) SetAutostart(on bool) error {
	flag := "/DISABLE"
	if on {
		flag = "/ENABLE"
	}
	if _, err := o.Run.Run("schtasks", "/Change", "/TN", TaskName, flag); err != nil {
		return fmt.Errorf("không đổi được tác vụ tự chạy: %w", err)
	}
	if on {
		o.logf("ok", "Máy chủ sẽ tự chạy mỗi khi bật máy.")
	} else {
		o.logf("warn", "Đã tắt tự chạy khi bật máy. Máy chủ vẫn chạy tới khi tắt máy hoặc bấm Tắt.")
	}
	return nil
}

func (o *Ops) waitHealthy(port int, want bool, seconds int) bool {
	sleep := o.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	for i := 0; i < seconds; i++ {
		if o.Healthy(port) == want {
			return true
		}
		sleep(time.Second)
	}
	return o.Healthy(port) == want
}

// ---------- sao lưu, nhật ký ----------

// Backup ghi bản sao lưu ra dst (chạy được khi máy chủ đang chạy).
func (o *Ops) Backup(dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	os.Remove(dst) // người dùng đã đồng ý ghi đè trong hộp thoại lưu
	out, err := o.Run.Run(o.Exe(), "backup", "-data", o.DataDir(), "-out", dst)
	if err != nil {
		return fmt.Errorf("sao lưu thất bại: %s", strings.TrimSpace(out))
	}
	o.logf("ok", "Đã sao lưu: %s — nên chép thêm sang ổ khác hoặc USB.", dst)
	return nil
}

// LogTail trả về tối đa max byte cuối của server.log.
func (o *Ops) LogTail(max int64) (string, error) {
	f, err := os.Open(o.LogFile())
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if st.Size() > max {
		f.Seek(st.Size()-max, io.SeekStart)
	}
	b, _ := io.ReadAll(f)
	s := string(b)
	if st.Size() > max {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return s, nil
}

// ---------- tiện ích ----------

// PS chạy một đoạn PowerShell; dùng -EncodedCommand để tiếng Việt không bị lỗi mã hoá.
func (o *Ops) PS(script string) (string, error) {
	script = "[Console]::OutputEncoding = [Text.Encoding]::UTF8\n$ErrorActionPreference = 'Stop'\n" + script
	return o.Run.Run("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", EncodePS(script))
}

// EncodePS mã hoá script cho -EncodedCommand (UTF-16LE, base64).
func EncodePS(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// psQuote thoát dấu ' cho chuỗi PowerShell trong nháy đơn.
func psQuote(s string) string { return strings.ReplaceAll(s, "'", "''") }

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func samePath(a, b string) bool {
	ca, _ := filepath.Abs(a)
	cb, _ := filepath.Abs(b)
	return strings.EqualFold(filepath.Clean(ca), filepath.Clean(cb))
}

// utf16File mã hoá văn bản thành UTF-16LE có BOM (schtasks /XML yêu cầu).
func utf16File(s string) []byte {
	u := utf16.Encode([]rune(s))
	var buf bytes.Buffer
	buf.Write([]byte{0xFF, 0xFE})
	for _, c := range u {
		buf.WriteByte(byte(c))
		buf.WriteByte(byte(c >> 8))
	}
	return buf.Bytes()
}

var usernameRe = regexp.MustCompile(`^[a-z0-9._-]{3,32}$`)
