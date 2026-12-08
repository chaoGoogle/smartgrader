@echo off
setlocal enabledelayedexpansion
chcp 65001 >nul

REM =============================================================================
REM SmartGrader 一键启动开发环境（纯 Go 后端 + React 前端，仅开发启动，不打包）
REM   后端 Go(:8000) + 前端 vite(:5173)，各自独立窗口
REM
REM 用法：
REM   start-dev.bat                启动（自动编译 Go 后端、补齐 node_modules / .env；已占端口跳过）
REM   start-dev.bat stop           停止前后端
REM   start-dev.bat --no-browser   启动后不自动打开浏览器
REM =============================================================================

set "ROOT=%~dp0"
set "FRONTEND=%ROOT%frontend"
set "BACKEND=%ROOT%backend"
set "BACKEND_BIN=%BACKEND%\smartgrader-server.exe"
set "BACKEND_URL=http://127.0.0.1:8000"
set "FRONTEND_URL=http://localhost:5173"
set "ACTION=start"
set "OPEN_BROWSER=1"

if /I "%~1"=="stop" set "ACTION=stop"
if /I "%~1"=="--no-browser" set "OPEN_BROWSER=0"

REM ---------------------------------------------------------------- 停止模式
if "%ACTION%"=="stop" (
    echo [stop] 正在停止前后端进程...
    for /f "tokens=5" %%p in ('netstat -ano ^| findstr /R /C:":8000 .*LISTENING" /C:":5173 .*LISTENING"') do (
        taskkill /F /PID %%p >nul 2>nul
    )
    taskkill /F /IM smartgrader-server.exe /T >nul 2>nul
    echo [stop] 已停止监听 :8000 / :5173 的进程。
    exit /b 0
)

where npm >nul 2>nul
if errorlevel 1 (
    echo [错误] 未找到 npm 命令，请先安装 Node.js 20+。
    goto :fail
)

REM ---------------------------------------------------------------- 前置补齐
if not exist "%BACKEND%\.env" (
    copy /Y "%ROOT%.env.example" "%BACKEND%\.env" >nul
    echo [bootstrap] 已生成 backend\.env（真实调用本地 LM Studio；演示可勾选离线仿真）
)

if not exist "%BACKEND_BIN%" (
    where go >nul 2>nul
    if errorlevel 1 (
        echo [错误] 未找到 go 命令，无法编译后端，请先安装 Go 1.24+。
        goto :fail
    )
    REM 若未手动设置 Go 缓存，统一指向工作区上级 .gocache，避免 C 盘空间不足导致编译失败
    if "%GOMODCACHE%"=="" set "GOMODCACHE=%ROOT%..\.gocache\mod"
    if "%GOCACHE%"=="" set "GOCACHE=%ROOT%..\.gocache\build"
    if "%GOTMPDIR%"=="" set "GOTMPDIR=%ROOT%..\.gocache\tmp"
    if not exist "%GOMODCACHE%" mkdir "%GOMODCACHE%" >nul 2>nul
    if not exist "%GOCACHE%" mkdir "%GOCACHE%" >nul 2>nul
    if not exist "%GOTMPDIR%" mkdir "%GOTMPDIR%" >nul 2>nul
    echo [bootstrap] 编译 Go 后端 smartgrader-server.exe ...
    pushd "%BACKEND%"
    set "CGO_ENABLED=0"
    go build -o "%BACKEND_BIN%" ./cmd/server
    set "BUILD_ERR=!ERRORLEVEL!"
    popd
    if not "!BUILD_ERR!"=="0" (
        echo [错误] Go 编译失败（exit !BUILD_ERR!）。
        goto :fail
    )
)

if not exist "%FRONTEND%\node_modules" (
    echo [bootstrap] npm install ...
    pushd "%FRONTEND%"
    call npm install --no-audit --no-fund
    set "NPM_ERR=!ERRORLEVEL!"
    popd
    if not "!NPM_ERR!"=="0" (
        echo [错误] npm install 失败。
        goto :fail
    )
)

REM ---------------------------------------------------------------- 启动
call :port_listening 8000
if not errorlevel 1 (
    echo [skip] 后端 :8000 已在运行
) else (
    start "SmartGrader backend (Go)" /D "%BACKEND%" cmd /k smartgrader-server.exe
)

call :port_listening 5173
if not errorlevel 1 (
    echo [skip] 前端 :5173 已在运行
) else (
    start "SmartGrader frontend" /D "%FRONTEND%" cmd /k npm run dev
)

REM ---------------------------------------------------------------- 等待就绪
call :wait_ready "%BACKEND_URL%/api/health"
set "OK_BACKEND=%ERRORLEVEL%"
set "BACKEND_STATUS=未就绪"
if "%OK_BACKEND%"=="0" set "BACKEND_STATUS=OK"

call :wait_ready "%FRONTEND_URL%"
set "OK_FRONTEND=%ERRORLEVEL%"
set "FRONTEND_STATUS=未就绪"
if "%OK_FRONTEND%"=="0" set "FRONTEND_STATUS=OK"

echo.
echo 后端  %BACKEND_URL%  %BACKEND_STATUS%
echo 前端  %FRONTEND_URL%  %FRONTEND_STATUS%
if not "%OK_BACKEND%"=="0" echo   !! 后端未就绪，请看 backend 窗口日志
if not "%OK_FRONTEND%"=="0" echo   !! 前端未就绪，请看 frontend 窗口日志

if "%OPEN_BROWSER%"=="1" if "%OK_FRONTEND%"=="0" start "" "%FRONTEND_URL%"

if not "%OK_BACKEND%"=="0" exit /b 1
if not "%OK_FRONTEND%"=="0" exit /b 1
exit /b 0

REM ---------------------------------------------------------------- 子过程
:port_listening
netstat -ano | findstr /R /C:":%~1 .*LISTENING" >nul
exit /b %ERRORLEVEL%

:wait_ready
set "tries=0"
:wait_loop
curl -s -f -o nul --max-time 3 "%~1"
if not errorlevel 1 exit /b 0
set /a tries+=1
if !tries! geq 90 exit /b 1
timeout /t 1 /nobreak >nul
goto :wait_loop

:fail
echo.
echo 启动失败，请查看上方错误信息。
exit /b 1
