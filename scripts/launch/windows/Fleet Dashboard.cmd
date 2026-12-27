@echo off
setlocal DisableDelayedExpansion
set "bin=%~dp0"
if exist "%~dp0bin\amd64\fleet-agent.exe" (
  set "bin=%~dp0bin\amd64\"
  if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "bin=%~dp0bin\arm64\"
  if /i "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "bin=%~dp0bin\arm64\"
)
if not exist "%bin%fleet-agent.exe" (
  echo Use Extract All on the downloaded ZIP, then open Fleet Dashboard in the extracted folder.
  pause
  exit /b 1
)
"%bin%fleet-agent.exe" dashboard
if errorlevel 1 (
  pause
  exit /b 1
)
