# =============================================================================
# SmartGrader 单文件 EXE 打包脚本（内置 React 前端 + 纯 Go 后端）
#
# 用法：
#   .\build-exe.ps1                 打包 release\SmartGrader.exe（自动构建前端并内嵌）
#   .\build-exe.ps1 -SkipFrontend   跳过前端 npm run build（复用已有 frontend/dist）
#   .\build-exe.ps1 -OutName foo    自定义输出文件名（默认 SmartGrader）
# 双击入口：build-exe.cmd
# =============================================================================
param(
    [switch]$SkipFrontend,
    [string]$OutName = "SmartGrader"
)

$ErrorActionPreference = "Stop"
$Root = $PSScriptRoot
$Frontend = Join-Path $Root "frontend"
$Backend = Join-Path $Root "backend"
$WebDist = Join-Path $Backend "internal\server\webdist"
$ReleaseDir = Join-Path $Root "release"
$OutExe = Join-Path $ReleaseDir "$OutName.exe"

Write-Host "[1/4] 检查构建环境..."
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "未找到 go 命令，请先安装 Go 1.24+。"
}
if (-not $SkipFrontend -and -not (Get-Command npm -ErrorAction SilentlyContinue)) {
    throw "未找到 npm 命令，请先安装 Node.js 20+（或使用 -SkipFrontend）。"
}

# 若 C 盘可用空间低于 1GB，自动将 Go 缓存定向到当前工作区所在磁盘，防止解压/编译 OOS
$cDrive = Get-PSDrive C -ErrorAction SilentlyContinue
if ($cDrive -and ($cDrive.Free -lt 1GB)) {
    $cacheRoot = Join-Path (Split-Path $Root -Parent) ".gocache"
    $env:GOMODCACHE = Join-Path $cacheRoot "mod"
    $env:GOCACHE = Join-Path $cacheRoot "build"
    $env:GOTMPDIR = Join-Path $cacheRoot "tmp"
    New-Item -ItemType Directory -Force -Path $env:GOMODCACHE, $env:GOCACHE, $env:GOTMPDIR | Out-Null
    Write-Host "[info] 检测到 C 盘空间紧张，已将 Go 缓存切换至 $cacheRoot"
}

if (-not $SkipFrontend) {
    Write-Host "[2/4] 构建 React 生产前端..."
    Push-Location $Frontend
    try {
        if (-not (Test-Path (Join-Path $Frontend "node_modules"))) {
            npm install --no-audit --no-fund
        }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "前端构建失败（exit $LASTEXITCODE）" }
    }
    finally { Pop-Location }
}
else {
    Write-Host "[2/4] 跳过前端构建，复用 frontend/dist..."
}

$FrontDist = Join-Path $Frontend "dist"
if (-not (Test-Path (Join-Path $FrontDist "index.html"))) {
    throw "未找到 $FrontDist\index.html，请先构建前端。"
}

Write-Host "[3/4] 复制前端产物到内嵌目录并编译单文件 EXE..."
New-Item -ItemType Directory -Force -Path $ReleaseDir | Out-Null
if (Test-Path $WebDist) { Remove-Item -Recurse -Force $WebDist }
Copy-Item -Recurse -Force $FrontDist $WebDist

try {
    Push-Location $Backend
    try {
        $env:CGO_ENABLED = "0"
        $env:GOOS = "windows"
        $env:GOARCH = "amd64"
        go build -tags embed_frontend -trimpath -ldflags="-s -w" -o $OutExe ./cmd/server
        if ($LASTEXITCODE -ne 0) { throw "Go 编译失败（exit $LASTEXITCODE）" }
    }
    finally { Pop-Location }
}
finally {
    if (Test-Path $WebDist) { Remove-Item -Recurse -Force $WebDist }
}

Write-Host "[4/4] 生成发布目录配置模板..."
Copy-Item -Force (Join-Path $Root ".env.example") (Join-Path $ReleaseDir ".env.example")

$sizeMB = [math]::Round((Get-Item $OutExe).Length / 1MB, 2)
Write-Host ""
Write-Host "打包完成！"
Write-Host "  可执行文件：$OutExe ($sizeMB MB)"
Write-Host "  直接运行：双击或执行 $OutExe 后访问 http://localhost:8000"
Write-Host "  自定义配置：复制 .env.example 为同目录 .env 后修改（默认离线 Mock 模式，免配置即可运行）"
