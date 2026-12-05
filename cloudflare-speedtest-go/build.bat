@echo off
setlocal enabledelayedexpansion

echo Building Cloudflare Speed Test...
echo.

REM Check Node.js (required to build the web UI)
where node >nul 2>&1
if errorlevel 1 (
    echo Error: Node.js is not installed or not in PATH
    echo The web UI must be built before the Go binary can embed it.
    pause
    exit /b 1
)

REM Check Go
go version >nul 2>&1
if errorlevel 1 (
    echo Error: Go is not installed or not in PATH
    pause
    exit /b 1
)

REM Build the web UI into static\ (embedded by go:embed)
echo [1/2] Building web UI...
pushd "%~dp0..\web"
call npm install --no-audit --no-fund
if errorlevel 1 (
    popd
    echo Web install failed!
    pause
    exit /b 1
)
call npm run build
if errorlevel 1 (
    popd
    echo Web build failed!
    pause
    exit /b 1
)
popd

REM Cross-compile settings
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0

REM Create bin directory
if not exist "bin" mkdir bin

REM Build the binary (stripped)
echo [2/2] Building Go binary...
go build -trimpath -ldflags="-s -w -X main.Version=1.0" -o bin\cloudflare-speedtest.exe .

if errorlevel 1 (
    echo Build failed!
    pause
    exit /b 1
)

echo Build completed: bin\cloudflare-speedtest.exe
pause
