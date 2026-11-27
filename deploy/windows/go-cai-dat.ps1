# Gỡ chat-server khỏi Windows: dừng và xoá tác vụ tự chạy, xoá quy tắc tường lửa,
# hỏi có xoá dữ liệu (tài khoản, tin nhắn, file đính kèm) hay không.
# File này phải lưu dạng UTF-8 có BOM.

$ErrorActionPreference = 'Stop'
$InstallDir = 'C:\ChatServer'
$Exe        = Join-Path $InstallDir 'chat-server.exe'
$TaskName   = 'ChatNoiBo-Server'
$RuleName   = 'Chat noi bo'

Write-Host ''
Write-Host '=== GỠ CÀI ĐẶT MÁY CHỦ CHAT NỘI BỘ ===' -ForegroundColor White

if (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue) {
    Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
    Write-Host "Đã xoá tác vụ '$TaskName'."
}
Get-Process -Name 'chat-server' -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -eq $Exe } | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 500

$desktop = [Environment]::GetFolderPath('CommonDesktopDirectory')
Get-ChildItem -Path $desktop -Filter 'Máy chủ Chat - *.lnk' -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue
Write-Host 'Đã xoá lối tắt trên Desktop.'

Get-NetFirewallRule -DisplayName $RuleName -ErrorAction SilentlyContinue | Remove-NetFirewallRule
Write-Host "Đã xoá quy tắc tường lửa '$RuleName'."

if (Test-Path $InstallDir) {
    $v = Read-Host 'Xoá luôn DỮ LIỆU (mọi tài khoản, tin nhắn, file đính kèm)? Gõ XOA để xoá, Enter để giữ lại'
    if ($v -ceq 'XOA') {
        Remove-Item -Recurse -Force $InstallDir
        Write-Host "Đã xoá $InstallDir." -ForegroundColor Yellow
    } else {
        Remove-Item -Force $Exe -ErrorAction SilentlyContinue
        foreach ($t in @('quan-ly-may-chu.ps1', 'quan-ly-may-chu.bat', 'bat-may-chu.bat', 'tat-may-chu.bat', 'khoi-dong-lai-may-chu.bat', 'port.txt')) {
            Remove-Item -Force (Join-Path $InstallDir $t) -ErrorAction SilentlyContinue
        }
        Write-Host "Đã giữ dữ liệu ở $InstallDir\data (cài lại sẽ dùng tiếp)." -ForegroundColor Green
    }
}
Write-Host 'Gỡ cài đặt xong.' -ForegroundColor Green
