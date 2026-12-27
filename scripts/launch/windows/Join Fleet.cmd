@echo off
setlocal
set "bin=%~dp0"
if exist "%~dp0bin\amd64\fleet-agent.exe" (
  set "bin=%~dp0bin\amd64\"
  if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "bin=%~dp0bin\arm64\"
  if /i "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "bin=%~dp0bin\arm64\"
)
"%bin%fleet-agent.exe" join
if errorlevel 1 (
  pause
  exit /b 1
)
