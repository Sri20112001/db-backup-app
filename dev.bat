@echo off
rem VaultGuard dev launcher: opens VS Code, then runs the API server, the web
rem client, and the backup agent as split panes in one Windows Terminal tab.
rem Wrapper around scripts\dev-terminals.ps1.
rem
rem Usage (works from any directory):
rem   dev.bat
rem   dev.bat -NoAgent
rem   dev.bat -NoVSCode
rem   dev.bat -DatabaseUrl "postgres://postgres:secret@127.0.0.1:5432/db_backup?sslmode=disable"

powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\dev-terminals.ps1" %*
set "EXIT_CODE=%ERRORLEVEL%"
if not "%EXIT_CODE%"=="0" pause
exit /b %EXIT_CODE%
