@echo off
rem SPDX-License-Identifier: GPL-3.0-or-later
setlocal DisableDelayedExpansion
call :build
set "BUILD_STATUS=%ERRORLEVEL%"
if not "%BUILD_STATUS%"=="0" echo Build failed. See the error above. 1>&2
if defined CI exit /b %BUILD_STATUS%
if defined OTZ_NO_PAUSE exit /b %BUILD_STATUS%

rem Explorer passes this batch file to a temporary cmd.exe /c, including with Windows Terminal.
setlocal EnableDelayedExpansion
set "OTZ_BUILD_CMDLINE=!cmdcmdline!"
powershell.exe -NoProfile -NonInteractive -Command ^
    "if ($env:OTZ_BUILD_CMDLINE -notmatch '^\s*(?:\x22[^\x22]+\x22|\S+)\s+(?:/[a-z]+(?::\S+)?\s+)*/c\s+.*?\bbuild\.bat(?:\x22|\s|$)') { exit 1 };" ^
    "$cmdId = (Get-CimInstance Win32_Process -Filter ('ProcessId=' + $PID)).ParentProcessId;" ^
    "$launcherId = (Get-CimInstance Win32_Process -Filter ('ProcessId=' + $cmdId)).ParentProcessId;" ^
    "$launcher = Get-Process -Id $launcherId -ErrorAction SilentlyContinue;" ^
    "if ($launcher.ProcessName -eq 'explorer') { exit 0 }; exit 1" >nul 2>&1
if not errorlevel 1 pause
exit /b %BUILD_STATUS%

:build
echo [1/2] Checking Go toolchain...
where go >nul 2>&1
if errorlevel 1 (
    echo Install Go from https://go.dev/dl/ and run this script again. 1>&2
    exit /b 1
)

pushd "%~dp0" || exit /b 1
set "CGO_ENABLED=0"
set "GOOS=windows"
if not defined VERSION set "VERSION=dev"
echo [2/2] Compiling otz.exe with OTZ icon (pure Go, CGO_ENABLED=0)...
go build -ldflags="-X github.com/bitebait/otz/internal/enums.SoftwareVersion=%VERSION%" -o "otz.exe" "./cmd/otz" || goto :failed
echo Done! Built .\otz.exe. Run .\otz.exe or double-click it to start OTZ.
popd
exit /b 0

:failed
popd
exit /b 1
