# Quản lý máy chủ Chat nội bộ đã cài ở C:\ChatServer (chạy qua các file .bat cùng thư mục).
#
#   quan-ly-may-chu.ps1 -Action start      bật máy chủ
#   quan-ly-may-chu.ps1 -Action stop       tắt máy chủ
#   quan-ly-may-chu.ps1 -Action restart    khởi động lại
#   quan-ly-may-chu.ps1 -Action status     xem trạng thái + menu (bật/tắt, tự chạy, sao lưu, xem log)
#
# File này phải lưu dạng UTF-8 có BOM để Windows PowerShell 5.1 đọc đúng tiếng Việt.
param([ValidateSet('start', 'stop', 'restart', 'status')][string]$Action = 'status')

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8

$InstallDir = 'C:\ChatServer'
$DataDir    = Join-Path $InstallDir 'data'
$Exe        = Join-Path $InstallDir 'chat-server.exe'
$LogFile    = Join-Path $InstallDir 'server.log'
$PortFile   = Join-Path $InstallDir 'port.txt'
$BackupDir  = Join-Path $InstallDir 'sao-luu'
$TaskName   = 'ChatNoiBo-Server'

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

if (-not (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue)) {
    Say "Chưa cài máy chủ (không thấy tác vụ '$TaskName'). Hãy chạy cai-dat.bat trước." Red
    exit 1
}
$Port = if (Test-Path $PortFile) { (Get-Content $PortFile -TotalCount 1).Trim() } else { '8443' }

function Test-Health { return Test-ServerHealth $Port }

function Wait-Health([bool]$want, [int]$seconds = 15) {
    for ($i = 0; $i -lt $seconds; $i++) {
        if ((Test-Health) -eq $want) { return $true }
        Start-Sleep -Seconds 1
    }
    return $false
}

function Start-Server {
    if (Test-Health) { Say 'Máy chủ đang chạy rồi.' Green; return }
    Start-ScheduledTask -TaskName $TaskName
    if (Wait-Health $true) { Say "Đã BẬT máy chủ (cổng $Port)." Green }
    else {
        Say "Máy chủ chưa trả lời sau 15 giây. 15 dòng log cuối ($LogFile):" Yellow
        if (Test-Path $LogFile) { Get-Content $LogFile -Tail 15 -Encoding UTF8 | ForEach-Object { Say "   $_" Yellow } }
    }
}

function Stop-Server {
    Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    Get-Process -Name 'chat-server' -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $Exe } | Stop-Process -Force -ErrorAction SilentlyContinue
    if (Wait-Health $false 5) { Say 'Đã TẮT máy chủ. Nhân viên sẽ thấy "Mất kết nối" cho tới khi bật lại.' Yellow }
    else { Say 'Không tắt được máy chủ, hãy thử lại hoặc khởi động lại máy.' Red }
}

function Show-Status {
    $task = Get-ScheduledTask -TaskName $TaskName
    $running = Test-Health
    $auto = $task.State -ne 'Disabled'
    Say ''
    Say '=========== MÁY CHỦ CHAT NỘI BỘ ===========' White
    if ($running) { Say "  Trạng thái : ĐANG CHẠY (cổng $Port)" Green } else { Say '  Trạng thái : ĐANG TẮT' Red }
    if ($auto) { Say '  Tự chạy khi bật máy : CÓ' Green } else { Say '  Tự chạy khi bật máy : KHÔNG' Yellow }
    $ips = Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.IPAddress -notlike '127.*' -and $_.IPAddress -notlike '169.254.*' } |
        Select-Object -ExpandProperty IPAddress
    foreach ($ip in $ips) { Say "  Địa chỉ cho ứng dụng : https://$($ip):$Port" }
    $fp = Get-Fingerprint
    if ($fp) { Say "  Mã xác nhận : $fp" }
    Say "  Dữ liệu    : $DataDir"
    Say '==========================================' White
    return $auto
}

function Backup-Now {
    New-Item -ItemType Directory -Force -Path $BackupDir | Out-Null
    $out = Join-Path $BackupDir ("chat-backup-{0}.zip" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))
    $ErrorActionPreference = 'Continue'
    & $Exe backup -data $DataDir -out $out 2>&1 | ForEach-Object { Say "   $_" }
    if ($LASTEXITCODE -eq 0) { Say "Đã sao lưu: $out (nên chép sang ổ khác/USB)." Green } else { Say 'Sao lưu thất bại.' Red }
}

switch ($Action) {
    'start'   { Start-Server; exit 0 }
    'stop'    { Stop-Server; exit 0 }
    'restart' { Stop-Server; Start-Server; exit 0 }
}

while ($true) {
    $auto = Show-Status
    Say ''
    Say '  1. Bật máy chủ'
    Say '  2. Tắt máy chủ'
    Say '  3. Khởi động lại máy chủ'
    if ($auto) { Say '  4. TẮT tự chạy khi bật máy' } else { Say '  4. BẬT tự chạy khi bật máy' }
    Say '  5. Sao lưu dữ liệu ngay'
    Say '  6. Xem 30 dòng log cuối'
    Say '  0. Thoát'
    $c = Read-Host 'Chọn'
    switch ($c) {
        '1' { Start-Server }
        '2' { Stop-Server }
        '3' { Stop-Server; Start-Server }
        '4' {
            if ($auto) { Disable-ScheduledTask -TaskName $TaskName | Out-Null; Say 'Đã tắt tự chạy. Máy chủ vẫn chạy tới khi tắt máy.' Yellow }
            else { Enable-ScheduledTask -TaskName $TaskName | Out-Null; Say 'Đã bật tự chạy khi bật máy.' Green }
        }
        '5' { Backup-Now }
        '6' { if (Test-Path $LogFile) { Get-Content $LogFile -Tail 30 -Encoding UTF8 | ForEach-Object { Say "   $_" } } else { Say 'Chưa có log.' } }
        '0' { exit 0 }
        default { }
    }
}
