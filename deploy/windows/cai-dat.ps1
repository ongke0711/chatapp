# Cài hoặc cập nhật chat-server trên Windows (chạy qua cai-dat.bat, quyền Administrator).
#
#  - Chép chat-server.exe vào C:\ChatServer (dữ liệu ở C:\ChatServer\data, cài lại vẫn giữ).
#  - Tạo tài khoản quản trị và (nếu có nhan-vien.csv cạnh file này) tài khoản nhân viên.
#  - Tạo chứng chỉ HTTPS tự ký (C:\ChatServer\data\tls) và in mã xác nhận cho nhân viên so.
#  - Mở tường lửa cho cổng chat, cho server tự chạy khi bật máy (Task Scheduler, tài khoản SYSTEM).
#  - Chép công cụ quản lý (bật/tắt/khởi động lại/trạng thái) và tạo lối tắt trên Desktop.
#  - Tuỳ chọn: không cho máy tự ngủ (máy ngủ = nhân viên mất kết nối).
#
# File này phải lưu dạng UTF-8 có BOM để Windows PowerShell 5.1 đọc đúng tiếng Việt.

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8   # đọc đúng tiếng Việt do chat-server.exe in ra

$Here       = $PSScriptRoot
# Gói cài: chat-server.exe và nhan-vien.csv ở thư mục gốc, các script .bat dự phòng ở du-phong-bat\.
$Pkg        = if (Test-Path (Join-Path $Here 'chat-server.exe')) { $Here } else { Split-Path -Parent $Here }
$SourceExe  = Join-Path $Pkg 'chat-server.exe'
$InstallDir = 'C:\ChatServer'
$DataDir    = Join-Path $InstallDir 'data'
$Exe        = Join-Path $InstallDir 'chat-server.exe'
$LogFile    = Join-Path $InstallDir 'server.log'
$TaskName   = 'ChatNoiBo-Server'
$RuleName   = 'Chat noi bo'

# Máy chủ chạy HTTPS với chứng chỉ tự ký. Script chỉ gọi /api/health trên chính máy
# này (127.0.0.1) nên bỏ kiểm tra chứng chỉ cho các request của script; bật TLS 1.2
# vì Windows PowerShell 5.1 mặc định có thể chỉ dùng TLS 1.0.
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
[Net.ServicePointManager]::ServerCertificateValidationCallback = { $true }

# Máy chủ có trả lời ở cổng $port không (HTTPS, hoặc HTTP nếu chạy với -http).
function Test-ServerHealth([string]$port) {
    foreach ($scheme in 'https', 'http') {
        try {
            $r = Invoke-WebRequest -UseBasicParsing -TimeoutSec 2 -Uri "$($scheme)://127.0.0.1:$port/api/health"
            if ($r.StatusCode -eq 200) { return $true }
        } catch { }
    }
    return $false
}

# Mã xác nhận chứng chỉ (tạo chứng chỉ tự ký nếu chưa có); nhân viên so mã này
# khi ứng dụng hỏi lúc kết nối lần đầu.
function Get-Fingerprint {
    $ErrorActionPreference = 'Continue'
    $fp = & $Exe cert -data $DataDir 2>$null
    if ($LASTEXITCODE -eq 0 -and $fp) { return ([string]$fp).Trim() }
    return ''
}

function Say($text, $color = 'Gray') { Write-Host $text -ForegroundColor $color }
function Step($text) { Write-Host ''; Write-Host "== $text" -ForegroundColor Cyan }
function Fail($text) { Write-Host ''; Write-Host "LỖI: $text" -ForegroundColor Red; exit 1 }

function Ask($prompt, $default) {
    $v = Read-Host "$prompt [$default]"
    if ([string]::IsNullOrWhiteSpace($v)) { return $default }
    return $v.Trim()
}

function AskYesNo($prompt, $defaultYes = $true) {
    $hint = if ($defaultYes) { 'C/k' } else { 'c/K' }
    $v = Read-Host "$prompt ($hint)"
    if ([string]::IsNullOrWhiteSpace($v)) { return $defaultYes }
    return $v.Trim().ToLower().StartsWith('c') -or $v.Trim().ToLower().StartsWith('y')
}

function AskPassword($prompt) {
    while ($true) {
        $a = Read-Host $prompt -AsSecureString
        $b = Read-Host 'Nhập lại mật khẩu' -AsSecureString
        $pa = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($a))
        $pb = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($b))
        if ($pa.Length -lt 8) { Say 'Mật khẩu cần ít nhất 8 ký tự, nhập lại.' Yellow; continue }
        if ($pa -ne $pb) { Say 'Hai lần nhập không khớp, nhập lại.' Yellow; continue }
        return $pa
    }
}

# Chạy chat-server.exe với tham số, in kết quả; trả về $true nếu thành công.
function RunServerCmd([string[]]$cmdArgs) {
    # PowerShell 5.1: với 'Stop', dòng stderr của chương trình ngoài (qua 2>&1) bị ném thành lỗi.
    $ErrorActionPreference = 'Continue'
    $out = & $Exe @cmdArgs 2>&1
    $ok = ($LASTEXITCODE -eq 0)
    foreach ($line in $out) { Say "   $line" $(if ($ok) { 'Gray' } else { 'Yellow' }) }
    return $ok
}

function StopServer {
    if (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue) {
        Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    }
    Get-Process -Name 'chat-server' -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $Exe } | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 500
}

Say ''
Say '==============================================' White
Say '   CÀI ĐẶT MÁY CHỦ CHAT NỘI BỘ' White
Say '==============================================' White

if (-not (Test-Path $SourceExe)) { Fail "Không thấy chat-server.exe cạnh file cài đặt ($Here)." }
$firstInstall = -not (Test-Path (Join-Path $DataDir 'chat.db'))
if (-not $firstInstall) { Say "Đã có dữ liệu ở $DataDir — sẽ cập nhật và giữ nguyên tài khoản, tin nhắn." Yellow }

# ---------- 1. cổng ----------
Step '1. Cổng mạng'
$Port = Ask 'Cổng cho máy chủ chat' '8443'
if ($Port -notmatch '^\d+$' -or [int]$Port -lt 1 -or [int]$Port -gt 65535) { Fail "Cổng không hợp lệ: $Port" }

# ---------- 2. chép file ----------
Step '2. Chép chương trình vào C:\ChatServer'
StopServer
New-Item -ItemType Directory -Force -Path $InstallDir, $DataDir | Out-Null
Copy-Item -Force $SourceExe $Exe
Unblock-File -Path $Exe -ErrorAction SilentlyContinue
Say "   Đã chép $Exe"
$Tools = @('QuanLyMayChu.exe', 'quan-ly-may-chu.ps1', 'quan-ly-may-chu.bat', 'bat-may-chu.bat', 'tat-may-chu.bat', 'khoi-dong-lai-may-chu.bat')
foreach ($t in $Tools) {
    $src = Join-Path $Here $t
    if (-not (Test-Path $src)) { $src = Join-Path $Pkg $t }
    if (Test-Path $src) {
        Copy-Item -Force $src (Join-Path $InstallDir $t)
        Unblock-File -Path (Join-Path $InstallDir $t) -ErrorAction SilentlyContinue
    }
}
Set-Content -Path (Join-Path $InstallDir 'port.txt') -Value $Port -Encoding ASCII
Say '   Đã chép công cụ quản lý (bật/tắt/trạng thái máy chủ).'

# ---------- 3. tài khoản quản trị ----------
Step '3. Tài khoản quản trị'
$createAdmin = $true
if (-not $firstInstall) { $createAdmin = AskYesNo 'Tạo thêm tài khoản quản trị?' $false }
if ($createAdmin) {
    while ($true) {
        $adminUser = (Ask 'Tên đăng nhập quản trị (chữ thường, không dấu)' 'admin').ToLower()
        $adminName = Ask 'Tên hiển thị' 'Quản trị'
        $adminPass = AskPassword 'Mật khẩu quản trị (ít nhất 8 ký tự)'
        if (RunServerCmd @('useradd', '-u', $adminUser, '-p', $adminPass, '-name', $adminName, '-admin', '-data', $DataDir)) { break }
        if (AskYesNo "Tài khoản '$adminUser' đã có? Cấp quyền quản trị cho tài khoản đó" $true) {
            if (RunServerCmd @('setadmin', '-u', $adminUser, '-data', $DataDir)) { break }
        }
        Say 'Thử lại với tên khác.' Yellow
    }
}

# ---------- 4. nhân viên từ CSV ----------
Step '4. Tài khoản nhân viên'
$csv = Join-Path $Pkg 'nhan-vien.csv'
if (Test-Path $csv) {
    $rows = @(Get-Content -Path $csv -Encoding UTF8 | Where-Object { $_.Trim() -ne '' }).Count - 1
    if ($rows -gt 0 -and (AskYesNo "Tạo $rows tài khoản từ nhan-vien.csv?" $true)) {
        RunServerCmd @('import', '-csv', $csv, '-data', $DataDir) | Out-Null
    } else {
        Say '   Bỏ qua.'
    }
} else {
    Say '   Không có nhan-vien.csv — nhân viên có thể tự đăng ký trong ứng dụng, quản trị duyệt.'
}

# ---------- 5. tường lửa ----------
Step "5. Mở tường lửa cho cổng $Port"
Get-NetFirewallRule -DisplayName $RuleName -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName $RuleName -Direction Inbound -Protocol TCP -LocalPort ([int]$Port) `
    -Action Allow -Profile Any | Out-Null
Say "   Đã tạo quy tắc '$RuleName'."

# ---------- 6. tự chạy khi bật máy ----------
Step '6. Cho máy chủ tự chạy khi bật máy'
$Fingerprint = Get-Fingerprint   # tạo chứng chỉ HTTPS tự ký trước khi máy chủ chạy
# cmd /c để ghi log ra file; cmd giữ nguyên dấu ngoặc ngoài cùng khi có nhiều cặp ngoặc.
$cmdLine = "/c `"`"$Exe`" serve -addr :$Port -data `"$DataDir`" >> `"$LogFile`" 2>&1`""
$action    = New-ScheduledTaskAction -Execute 'cmd.exe' -Argument $cmdLine -WorkingDirectory $InstallDir
$trigger   = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
$settings  = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable `
    -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Principal $principal `
    -Settings $settings -Description 'Máy chủ Chat nội bộ' -Force | Out-Null
Start-ScheduledTask -TaskName $TaskName
Say "   Đã tạo tác vụ '$TaskName' và khởi động máy chủ."

# ---------- 7. lối tắt, chế độ ngủ ----------
Step '7. Lối tắt trên Desktop và chế độ ngủ'
try {
    $desktop = [Environment]::GetFolderPath('CommonDesktopDirectory')
    $shell = New-Object -ComObject WScript.Shell
    $links = @(
        @{ Name = 'Máy chủ Chat - Quản lý'; Target = 'quan-ly-may-chu.bat'; Icon = 'imageres.dll,109' },
        @{ Name = 'Máy chủ Chat - Bật'; Target = 'bat-may-chu.bat'; Icon = 'imageres.dll,101' },
        @{ Name = 'Máy chủ Chat - Tắt'; Target = 'tat-may-chu.bat'; Icon = 'imageres.dll,100' }
    )
    foreach ($l in $links) {
        $lnk = $shell.CreateShortcut((Join-Path $desktop ($l.Name + '.lnk')))
        $lnk.TargetPath = Join-Path $InstallDir $l.Target
        $lnk.WorkingDirectory = $InstallDir
        $lnk.IconLocation = $l.Icon
        $lnk.Save()
    }
    Say '   Đã tạo lối tắt trên Desktop: Máy chủ Chat - Quản lý / Bật / Tắt.'
} catch { Say "   Không tạo được lối tắt: $_" Yellow }

Say '   Khi máy chủ ngủ (sleep), mọi nhân viên sẽ bị mất kết nối.'
if (AskYesNo 'Không cho máy này tự ngủ khi cắm điện (khuyên dùng cho máy chủ)?' $true) {
    powercfg /change standby-timeout-ac 0 | Out-Null
    powercfg /change hibernate-timeout-ac 0 | Out-Null
    try {
        # Không cho Windows tắt card mạng để tiết kiệm điện (card mạng ảo có thể không hỗ trợ: bỏ qua).
        Get-NetAdapter -Physical -ErrorAction SilentlyContinue | ForEach-Object {
            Set-NetAdapterPowerManagement -Name $_.Name -AllowComputerToTurnOffDevice Disabled -ErrorAction SilentlyContinue
        }
    } catch { }
    Say '   Đã tắt chế độ ngủ khi cắm điện.' Green
}

# ---------- 8. kiểm tra ----------
Step '8. Kiểm tra'
$ok = $false
for ($i = 0; $i -lt 15; $i++) {
    if (Test-ServerHealth $Port) { $ok = $true; break }
    Start-Sleep -Seconds 1
}
if (-not $ok) {
    Say "   Máy chủ chưa trả lời. Xem log: $LogFile" Yellow
    if (Test-Path $LogFile) { Get-Content $LogFile -Tail 15 -Encoding UTF8 | ForEach-Object { Say "   $_" Yellow } }
    Fail 'Máy chủ không khởi động được (cổng có thể đang bị chương trình khác dùng).'
}
Say '   Máy chủ đang chạy.' Green

$ips = Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
    Where-Object { $_.IPAddress -notlike '127.*' -and $_.IPAddress -notlike '169.254.*' } |
    Select-Object -ExpandProperty IPAddress
$addrs = @($ips | ForEach-Object { "https://$($_):$Port" })

$info = @(
    'MÁY CHỦ CHAT NỘI BỘ'
    "Cài lúc:        $(Get-Date -Format 'dd/MM/yyyy HH:mm')"
    "Thư mục:        $InstallDir"
    "Dữ liệu:        $DataDir   (sao lưu thư mục này)"
    "Log:            $LogFile"
    'Địa chỉ nhập vào ứng dụng (nút Cài đặt ở màn hình đăng nhập):'
) + ($addrs | ForEach-Object { "    $_" }) + @(
    'Mã xác nhận (ứng dụng hỏi khi kết nối lần đầu, nhân viên so mã này rồi bấm Tin cậy):'
    "    $Fingerprint"
    ''
    'Bật / tắt / khởi động lại / xem trạng thái máy chủ:'
    '    lối tắt "Máy chủ Chat - Quản lý" trên Desktop (hoặc C:\ChatServer\quan-ly-may-chu.bat).'
    '    Máy chủ tự chạy mỗi khi bật máy (bật/tắt tính năng này ở mục 4 trong Quản lý).'
    'Sao lưu: ứng dụng -> Quản trị -> Sao lưu, hoặc mục 5 trong Quản lý (lưu ở C:\ChatServer\sao-luu).'
    'Thêm tài khoản: đăng nhập ứng dụng bằng tài khoản quản trị -> Quản trị -> Tạo tài khoản.'
    'Gỡ cài đặt: chạy go-cai-dat.bat.'
)
$info | Set-Content -Path (Join-Path $InstallDir 'thong-tin.txt') -Encoding UTF8

Say ''
Say '==============================================' Green
Say '   CÀI ĐẶT XONG' Green
Say '==============================================' Green
Say 'Trên máy nhân viên, mở ứng dụng Chat nội bộ, bấm nút Cài đặt (bánh răng) và nhập địa chỉ:' White
$addrs | ForEach-Object { Say "    $_" White }
Say 'Lần đầu kết nối, ứng dụng hiện mã xác nhận. Nhân viên so với mã này rồi bấm "Tin cậy":' White
Say "    $Fingerprint" Green
Say "Thông tin này được lưu ở $InstallDir\thong-tin.txt"
Say 'Bật/tắt máy chủ: dùng lối tắt "Máy chủ Chat - Quản lý" trên Desktop.' White
