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

echo [1/5] 检查构建环境...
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

echo [2/5] 构建 React 生产前端...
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

echo [3/5] 预压缩前端资源并编译前后端一体单文件 EXE...
if not exist "%RELEASE%" mkdir "%RELEASE%"
if exist "%WEBDIST%" rmdir /s /q "%WEBDIST%"
xcopy /E /I /Y /Q "%FRONTEND%\dist" "%WEBDIST%" >nul
if errorlevel 1 (
    echo [错误] 复制前端产物失败。
    goto :fail
)

REM 使用 Node zlib(level=9) 将嵌入的 .js/.css/.html/.svg/.json 预压缩为 .gz，大幅减小内嵌体积
node -e "const fs=require('fs'),path=require('path'),zlib=require('zlib');const exts=new Set(['.js','.css','.html','.svg','.json']);function walk(d){for(const e of fs.readdirSync(d,{withFileTypes:true})){const p=path.join(d,e.name);if(e.isDirectory())walk(p);else if(exts.has(path.extname(e.name).toLowerCase())){const raw=fs.readFileSync(p);const gz=zlib.gzipSync(raw,{level:9});if(gz.length<raw.length){fs.writeFileSync(p+'.gz',gz);fs.unlinkSync(p);}}}}walk(process.argv[1]);" "%WEBDIST%"
if errorlevel 1 (
    echo [警告] 前端资源预压缩跳过，将按原始文件内嵌。
)

pushd "%BACKEND%"
set "CGO_ENABLED=0"
set "GOOS=windows"
set "GOARCH=amd64"
go build -tags embed_frontend -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "%OUT_EXE%" ./cmd/server
set "BUILD_ERR=%ERRORLEVEL%"
popd

if exist "%WEBDIST%" rmdir /s /q "%WEBDIST%"
if not "%BUILD_ERR%"=="0" (
    echo [错误] Go 编译失败（exit %BUILD_ERR%）。
    goto :fail
)

echo [4/5] 压缩单文件 EXE（检测 UPX）...
set "UPX_BIN="
where upx >nul 2>nul
if not errorlevel 1 set "UPX_BIN=upx"
if "%UPX_BIN%"=="" if exist "%ROOT%tools\upx.exe" set "UPX_BIN=%ROOT%tools\upx.exe"
if not "%UPX_BIN%"=="" (
    echo   使用 UPX 极限压缩: %UPX_BIN%
    "%UPX_BIN%" --best --lzma -q "%OUT_EXE%"
    if errorlevel 1 (
        echo   [提示] --lzma 失败，尝试标准 --best 压缩...
        "%UPX_BIN%" --best -q "%OUT_EXE%"
    )
) else (
    echo   [提示] 未检测到 upx（可安装 upx 或放入 tools\upx.exe，可再压缩约 65%%-70%% 体积）。
)

echo [5/5] 复制配置模板到发布目录...
copy /Y "%ROOT%.env.example" "%RELEASE%\.env.example" >nul

echo.
echo ============================================================
echo 打包成功！前后端已全部内嵌至单文件：
echo   %OUT_EXE%
echo 直接双击运行后访问：http://127.0.0.1:8000（可通过 PORT 环境变量修改端口）
echo ============================================================
if "%NO_PAUSE%"=="0" pause
exit /b 0

:fail
echo.
echo 打包失败，请查看上方错误信息。
if "%NO_PAUSE%"=="0" pause
exit /b 1
