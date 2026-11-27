@echo off
rem Bat (khoi dong) may chu Chat noi bo.
setlocal
cd /d "%~dp0"
net session >nul 2>&1
if %errorlevel% neq 0 (
    powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
    exit /b
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0quan-ly-may-chu.ps1" -Action start
echo.
pause
