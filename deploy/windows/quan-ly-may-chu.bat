@echo off
rem Xem trang thai, bat/tat, tu chay khi bat may, sao luu.
setlocal
cd /d "%~dp0"
net session >nul 2>&1
if %errorlevel% neq 0 (
    powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
    exit /b
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0quan-ly-may-chu.ps1" -Action status
echo.
pause
