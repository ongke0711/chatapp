package ops

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// InstallOptions là lựa chọn của người dùng trên màn hình Cài đặt.
type InstallOptions struct {
	Port        int    `json:"port"`
	CreateAdmin bool   `json:"createAdmin"`
	AdminUser   string `json:"adminUser"`
	AdminName   string `json:"adminName"`
	AdminPass   string `json:"adminPass"`
	ImportCSV   bool   `json:"importCSV"`
	NoSleep     bool   `json:"noSleep"`
}

// Validate kiểm tra lựa chọn trước khi cài.
func (opt *InstallOptions) Validate(firstInstall bool) error {
	if opt.Port < 1 || opt.Port > 65535 {
		return fmt.Errorf("cổng không hợp lệ: %d", opt.Port)
	}
	if firstInstall {
		opt.CreateAdmin = true // lần cài đầu bắt buộc có tài khoản quản trị
	}
	if !opt.CreateAdmin {
		return nil
	}
	opt.AdminUser = strings.ToLower(strings.TrimSpace(opt.AdminUser))
	opt.AdminName = strings.TrimSpace(opt.AdminName)
	if !usernameRe.MatchString(opt.AdminUser) {
		return errors.New("tên đăng nhập quản trị 3–32 ký tự, chỉ gồm chữ thường không dấu, số, dấu . _ -")
	}
	if len([]rune(opt.AdminPass)) < 8 {
		return errors.New("mật khẩu quản trị cần ít nhất 8 ký tự")
	}
	if opt.AdminName == "" {
		opt.AdminName = "Quản trị"
	}
	return nil
}

// Install cài mới hoặc cập nhật máy chủ từ gói cài (thư mục chứa trình quản lý).
// Dữ liệu cũ trong C:\ChatServer\data luôn được giữ.
func (o *Ops) Install(opt InstallOptions) error {
	src := filepath.Join(o.PackageDir, ServerExe)
	if !fileExists(src) {
		return fmt.Errorf("không thấy %s cạnh %s — hãy chạy trình quản lý trong thư mục gói cài đã giải nén", ServerExe, ManagerExe)
	}
	if samePath(o.PackageDir, o.Dir) {
		return fmt.Errorf("đây là bản đã cài; để cập nhật, hãy chạy %s trong thư mục gói cài mới đã giải nén", ManagerExe)
	}
	first := !fileExists(filepath.Join(o.DataDir(), "chat.db"))
	if err := opt.Validate(first); err != nil {
		return err
	}
	if first {
		o.logf("info", "Cài mới vào %s.", o.Dir)
	} else {
		o.logf("info", "Đã có dữ liệu ở %s — cập nhật và giữ nguyên tài khoản, tin nhắn.", o.DataDir())
	}

	// 1. dừng bản đang chạy (nếu có) để chép đè file
	o.logf("info", "1/8 Dừng máy chủ cũ (nếu có)…")
	o.Run.Run("schtasks", "/End", "/TN", TaskName)
	o.PS(`Get-Process -Name 'chat-server' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq '` + psQuote(o.Exe()) + `' } | Stop-Process -Force -ErrorAction SilentlyContinue`)
	o.sleep(time.Second)

	// 2. chép chương trình
	o.logf("info", "2/8 Chép chương trình vào %s…", o.Dir)
	if err := os.MkdirAll(o.DataDir(), 0o755); err != nil {
		return err
	}
	if err := copyFile(src, o.Exe()); err != nil {
		return fmt.Errorf("chép %s: %w (máy chủ cũ có thể vẫn đang chạy, hãy thử lại)", ServerExe, err)
	}
	if o.Self != "" && !samePath(o.PackageDir, o.Dir) {
		if err := copyFile(o.Self, filepath.Join(o.Dir, ManagerExe)); err != nil {
			o.logf("warn", "Không chép được %s: %v", ManagerExe, err)
		}
	}
	// Bỏ dấu "tải từ Internet" để Windows không hỏi lại khi chạy.
	for _, f := range []string{o.Exe(), filepath.Join(o.Dir, ManagerExe)} {
		os.Remove(f + ":Zone.Identifier")
	}
	if err := os.WriteFile(o.portFile(), []byte(fmt.Sprint(opt.Port)), 0o644); err != nil {
		return err
	}

	// 3. quản trị
	if opt.CreateAdmin {
		o.logf("info", "3/8 Tạo tài khoản quản trị %q…", opt.AdminUser)
		out, err := o.Run.Run(o.Exe(), "useradd", "-u", opt.AdminUser, "-p", opt.AdminPass, "-name", opt.AdminName, "-admin", "-data", o.DataDir())
		switch {
		case err == nil:
			o.logf("ok", "   %s", strings.TrimSpace(out))
		case strings.Contains(out, "đã tồn tại"):
			if out, err := o.Run.Run(o.Exe(), "setadmin", "-u", opt.AdminUser, "-data", o.DataDir()); err != nil {
				return fmt.Errorf("cấp quyền quản trị: %s", strings.TrimSpace(out))
			}
			o.logf("warn", "   Tài khoản %q đã có: đã cấp quyền quản trị, mật khẩu giữ nguyên như cũ.", opt.AdminUser)
		default:
			return fmt.Errorf("tạo tài khoản quản trị: %s", strings.TrimSpace(out))
		}
	} else {
		o.logf("info", "3/8 Giữ nguyên tài khoản quản trị hiện có.")
	}

	// 4. nhân viên
	csv := filepath.Join(o.PackageDir, "nhan-vien.csv")
	if opt.ImportCSV && fileExists(csv) {
		o.logf("info", "4/8 Tạo tài khoản nhân viên từ nhan-vien.csv…")
		out, _ := o.Run.Run(o.Exe(), "import", "-csv", csv, "-data", o.DataDir())
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			o.logf("info", "   %s", strings.TrimSpace(line))
		}
	} else {
		o.logf("info", "4/8 Bỏ qua tạo tài khoản nhân viên (nhân viên có thể tự đăng ký, quản trị duyệt).")
	}

	// 5. tường lửa
	o.logf("info", "5/8 Mở tường lửa cho cổng %d…", opt.Port)
	o.Run.Run("netsh", "advfirewall", "firewall", "delete", "rule", "name="+FirewallRule)
	if out, err := o.Run.Run("netsh", FirewallArgs(opt.Port)...); err != nil {
		o.logf("warn", "   Không mở được tường lửa: %s", strings.TrimSpace(out))
	}

	// 6. tự chạy khi bật máy (tạo trước chứng chỉ HTTPS tự ký để in mã xác nhận)
	o.logf("info", "6/8 Tạo chứng chỉ HTTPS, cho máy chủ tự chạy khi bật máy (Task Scheduler)…")
	if out, err := o.Run.Run(o.Exe(), "cert", "-data", o.DataDir()); err != nil {
		o.logf("warn", "   Không tạo được chứng chỉ HTTPS (máy chủ sẽ tự tạo khi chạy): %s", strings.TrimSpace(out))
	}
	xmlPath := filepath.Join(os.TempDir(), "chatnoibo-task.xml")
	if err := os.WriteFile(xmlPath, utf16File(TaskXML(o.Exe(), o.DataDir(), o.LogFile(), opt.Port)), 0o644); err != nil {
		return err
	}
	defer os.Remove(xmlPath)
	if out, err := o.Run.Run("schtasks", "/Create", "/TN", TaskName, "/XML", xmlPath, "/F"); err != nil {
		return fmt.Errorf("tạo tác vụ tự chạy: %s", strings.TrimSpace(out))
	}

	// 7. chế độ ngủ, lối tắt
	if opt.NoSleep {
		o.logf("info", "7/8 Tắt chế độ ngủ khi cắm điện, tạo lối tắt…")
		o.Run.Run("powercfg", "/change", "standby-timeout-ac", "0")
		o.Run.Run("powercfg", "/change", "hibernate-timeout-ac", "0")
		o.PS(`Get-NetAdapter -Physical -ErrorAction SilentlyContinue | ForEach-Object { Set-NetAdapterPowerManagement -Name $_.Name -AllowComputerToTurnOffDevice Disabled -ErrorAction SilentlyContinue }`)
	} else {
		o.logf("info", "7/8 Tạo lối tắt…")
	}
	if err := o.createShortcuts(); err != nil {
		o.logf("warn", "   Không tạo được lối tắt: %v", err)
	}

	// 8. chạy và kiểm tra
	o.logf("info", "8/8 Khởi động máy chủ…")
	if err := o.Start(); err != nil {
		return err
	}
	o.writeInfo(opt.Port)
	o.logf("ok", "CÀI ĐẶT XONG. Trên máy nhân viên, nhập một trong các địa chỉ sau vào ứng dụng:")
	for _, a := range Addresses(opt.Port) {
		o.logf("ok", "   %s", a)
	}
	if fp := o.Fingerprint(); fp != "" {
		o.logf("ok", "Lần đầu kết nối, ứng dụng hiện mã xác nhận; nhân viên so với mã này rồi bấm Tin cậy:")
		o.logf("ok", "   %s", fp)
	}
	return nil
}

// FirewallArgs là tham số netsh mở cổng TCP cho máy chủ.
func FirewallArgs(port int) []string {
	return []string{"advfirewall", "firewall", "add", "rule", "name=" + FirewallRule, "dir=in", "action=allow",
		"protocol=TCP", fmt.Sprintf("localport=%d", port), "profile=any"}
}

// TaskXML tạo định nghĩa tác vụ: chạy khi bật máy bằng tài khoản SYSTEM, không giới hạn
// thời gian, tự chạy lại mỗi phút nếu lỗi; ghi log ra server.log (cmd /c để chuyển hướng).
func TaskXML(exe, dataDir, logFile string, port int) string {
	args := fmt.Sprintf(`/c ""%s" serve -addr :%d -data "%s" >> "%s" 2>&1"`, exe, port, dataDir, logFile)
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Máy chủ Chat nội bộ</Description>
  </RegistrationInfo>
  <Triggers>
    <BootTrigger>
      <Enabled>true</Enabled>
    </BootTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-18</UserId>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>cmd.exe</Command>
      <Arguments>` + xmlEscape(args) + `</Arguments>
      <WorkingDirectory>` + xmlEscape(filepath.Dir(exe)) + `</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// createShortcuts tạo lối tắt "Máy chủ Chat" trên Desktop chung và Start Menu, xoá lối tắt cũ của bộ cài .bat.
func (o *Ops) createShortcuts() error {
	target := filepath.Join(o.Dir, ManagerExe)
	var b strings.Builder
	b.WriteString("$sh = New-Object -ComObject WScript.Shell\n")
	for _, dir := range []string{o.Desktop, o.StartMenu} {
		if dir == "" {
			continue
		}
		fmt.Fprintf(&b, "Get-ChildItem -LiteralPath '%s' -Filter '%s' -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue\n",
			psQuote(dir), psQuote(oldShortcutPat))
		fmt.Fprintf(&b, "$l = $sh.CreateShortcut('%s'); $l.TargetPath = '%s'; $l.WorkingDirectory = '%s'; $l.Description = 'Bật, tắt, sao lưu máy chủ Chat nội bộ'; $l.Save()\n",
			psQuote(filepath.Join(dir, ShortcutName+".lnk")), psQuote(target), psQuote(o.Dir))
	}
	out, err := o.PS(b.String())
	if err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(out))
	}
	o.logf("info", "   Đã tạo lối tắt \"%s\" trên Desktop và Start Menu.", ShortcutName)
	return nil
}

func (o *Ops) writeInfo(port int) {
	lines := []string{
		"MÁY CHỦ CHAT NỘI BỘ",
		"Cài lúc:   " + time.Now().Format("02/01/2006 15:04"),
		"Thư mục:   " + o.Dir,
		"Dữ liệu:   " + o.DataDir(),
		"Nhật ký:   " + o.LogFile(),
		"Địa chỉ nhập vào ứng dụng (nút Cài đặt ở màn hình đăng nhập):",
	}
	for _, a := range Addresses(port) {
		lines = append(lines, "    "+a)
	}
	if fp := o.Fingerprint(); fp != "" {
		lines = append(lines, "Mã xác nhận (ứng dụng hỏi khi kết nối lần đầu, nhân viên so mã này rồi bấm Tin cậy):", "    "+fp)
	}
	lines = append(lines, "",
		"Bật / tắt / sao lưu / gỡ cài đặt: mở lối tắt \""+ShortcutName+"\" trên Desktop ("+filepath.Join(o.Dir, ManagerExe)+").",
		"Máy chủ tự chạy mỗi khi bật máy, không cần đăng nhập Windows.")
	os.WriteFile(filepath.Join(o.Dir, "thong-tin.txt"), []byte("\ufeff"+strings.Join(lines, "\r\n")+"\r\n"), 0o644)
}

// ---------- gỡ cài đặt ----------

// Uninstall gỡ máy chủ. deleteData=true xoá cả tài khoản, tin nhắn, file.
// Trả về true nếu trình quản lý đang chạy từ thư mục cài: người gọi phải thoát ngay
// để lệnh dọn dẹp chạy sau (Windows không xoá được file .exe đang chạy).
func (o *Ops) Uninstall(deleteData bool) (mustExit bool, err error) {
	o.logf("info", "Dừng máy chủ…")
	o.Run.Run("schtasks", "/End", "/TN", TaskName)
	o.PS(`Get-Process -Name 'chat-server' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq '` + psQuote(o.Exe()) + `' } | Stop-Process -Force -ErrorAction SilentlyContinue`)
	o.sleep(time.Second)

	if _, err := o.Run.Run("schtasks", "/Delete", "/TN", TaskName, "/F"); err == nil {
		o.logf("info", "Đã xoá tác vụ tự chạy.")
	}
	o.Run.Run("netsh", "advfirewall", "firewall", "delete", "rule", "name="+FirewallRule)
	o.logf("info", "Đã xoá quy tắc tường lửa.")

	var ps strings.Builder
	for _, dir := range []string{o.Desktop, o.StartMenu} {
		if dir == "" {
			continue
		}
		for _, pat := range []string{ShortcutName + ".lnk", oldShortcutPat} {
			fmt.Fprintf(&ps, "Get-ChildItem -LiteralPath '%s' -Filter '%s' -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue\n",
				psQuote(dir), psQuote(pat))
		}
	}
	o.PS(ps.String())
	o.logf("info", "Đã xoá lối tắt.")

	selfInDir := o.Self != "" && samePath(filepath.Dir(o.Self), o.Dir)
	if deleteData {
		if selfInDir {
			mustExit = true
			o.deleteLater(o.Dir, true)
			o.logf("warn", "Thư mục %s (kể cả dữ liệu) sẽ bị xoá ngay sau khi đóng trình quản lý.", o.Dir)
		} else if err := os.RemoveAll(o.Dir); err != nil {
			return false, fmt.Errorf("xoá %s: %w", o.Dir, err)
		} else {
			o.logf("warn", "Đã xoá %s (kể cả dữ liệu).", o.Dir)
		}
	} else {
		for _, f := range []string{ServerExe, "port.txt", "thong-tin.txt",
			"quan-ly-may-chu.ps1", "quan-ly-may-chu.bat", "bat-may-chu.bat", "tat-may-chu.bat", "khoi-dong-lai-may-chu.bat"} {
			os.Remove(filepath.Join(o.Dir, f))
		}
		mgr := filepath.Join(o.Dir, ManagerExe)
		if selfInDir {
			mustExit = true
			o.deleteLater(mgr, false)
		} else {
			os.Remove(mgr)
		}
		o.logf("ok", "Đã giữ dữ liệu ở %s (cài lại sẽ dùng tiếp).", o.DataDir())
	}
	o.logf("ok", "Gỡ cài đặt xong.")
	return mustExit, nil
}

// deleteLater xoá file/thư mục sau khi tiến trình hiện tại thoát (chờ ~3 giây).
func (o *Ops) deleteLater(path string, dir bool) {
	cmd := fmt.Sprintf(`ping -n 4 127.0.0.1 >nul & del /f /q "%s"`, path)
	if dir {
		cmd = fmt.Sprintf(`ping -n 4 127.0.0.1 >nul & rmdir /s /q "%s"`, path)
	}
	if starter, ok := o.Run.(interface{ Start(string, ...string) error }); ok {
		starter.Start("cmd", "/c", cmd)
	}
}

func (o *Ops) sleep(d time.Duration) {
	if o.Sleep != nil {
		o.Sleep(d)
		return
	}
	time.Sleep(d)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	os.Remove(dst)
	return os.Rename(tmp, dst)
}
