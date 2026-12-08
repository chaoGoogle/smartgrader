@echo off
setlocal enabledelayedexpansion
chcp 65001 >nul

set "ROOT=%~dp0"
set "FRONTEND=%ROOT%frontend"
set "BACKEND=%ROOT%backend"
set "WEBDIST=%BACKEND%\internal\server\webdist"
set "RELEASE=%ROOT%release"
set "OUT_EXE=%RELEASE%\SmartGrader.exe"
set "NO_PAUSE=0"
if /I "%~1"=="--no-pause" set "NO_PAUSE=1"

echo [1/4] 检查构建环境...
where go >nul 2>nul
if errorlevel 1 (
    echo [错误] 未找到 go 命令，请先安装 Go 1.24+。
    goto :fail
)
where npm >nul 2>nul
if errorlevel 1 (
    echo [错误] 未找到 npm 命令，请先安装 Node.js 20+。
    goto :fail
)

REM 若未手动设置 Go 缓存，统一指向工作区上级 .gocache，避免 C 盘空间不足导致编译失败
if "%GOMODCACHE%"=="" set "GOMODCACHE=%ROOT%..\.gocache\mod"
if "%GOCACHE%"=="" set "GOCACHE=%ROOT%..\.gocache\build"
if "%GOTMPDIR%"=="" set "GOTMPDIR=%ROOT%..\.gocache\tmp"
if not exist "%GOMODCACHE%" mkdir "%GOMODCACHE%" >nul 2>nul
if not exist "%GOCACHE%" mkdir "%GOCACHE%" >nul 2>nul
if not exist "%GOTMPDIR%" mkdir "%GOTMPDIR%" >nul 2>nul

echo [2/4] 构建 React 生产前端...
pushd "%FRONTEND%"
if not exist "node_modules" (
    call npm install --no-audit --no-fund
    if errorlevel 1 (
        popd
        echo [错误] npm install 失败。
        goto :fail
    )
)
call npm run build
if errorlevel 1 (
    popd
    echo [错误] 前端构建失败。
    goto :fail
)
popd

if not exist "%FRONTEND%\dist\index.html" (
    echo [错误] 未找到 frontend\dist\index.html。
    goto :fail
)

echo [3/4] 内嵌前端并编译前后端一体单文件 EXE...
if not exist "%RELEASE%" mkdir "%RELEASE%"
if exist "%WEBDIST%" rmdir /s /q "%WEBDIST%"
xcopy /E /I /Y /Q "%FRONTEND%\dist" "%WEBDIST%" >nul
if errorlevel 1 (
    echo [错误] 复制前端产物失败。
    goto :fail
)

pushd "%BACKEND%"
set "CGO_ENABLED=0"
set "GOOS=windows"
set "GOARCH=amd64"
go build -tags embed_frontend -trimpath -buildvcs=false -ldflags="-s -w" -o "%OUT_EXE%" ./cmd/server
set "BUILD_ERR=%ERRORLEVEL%"
popd

if exist "%WEBDIST%" rmdir /s /q "%WEBDIST%"
if not "%BUILD_ERR%"=="0" (
    echo [错误] Go 编译失败（exit %BUILD_ERR%）。
    goto :fail
)

echo [4/4] 复制配置模板到发布目录...
copy /Y "%ROOT%.env.example" "%RELEASE%\.env.example" >nul

echo.
echo ============================================================
echo 打包成功！前后端已全部内嵌至单文件：
echo   %OUT_EXE%
echo 直接双击运行后访问：http://localhost:8000
echo ============================================================
if "%NO_PAUSE%"=="0" pause
exit /b 0

:fail
echo.
echo 打包失败，请查看上方错误信息。
if "%NO_PAUSE%"=="0" pause
exit /b 1
