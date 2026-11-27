@echo off
rem Go cai dat may chu Chat noi bo (can quyen Administrator).
setlocal
cd /d "%~dp0"
net session >nul 2>&1
if %errorlevel% neq 0 (
    echo Can quyen Administrator. Dang xin quyen...
    powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
    exit /b
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0go-cai-dat.ps1"
echo.
pause
