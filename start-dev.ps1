# =============================================================================
# SmartGrader 一键启动开发环境（纯 Go 后端 + React 前端）
#   后端 Go(:8000) + 前端 vite(:5173)，各自独立窗口
#
# 用法：
#   .\start-dev.ps1              启动（自动增量编译 Go 后端、补齐 node_modules / .env；已占端口跳过）
#   .\start-dev.ps1 -Stop        停止前后端
#   .\start-dev.ps1 -NoBrowser   启动后不自动打开浏览器
#   .\start-dev.ps1 -NoBuild     跳过 Go 后端重新编译（仅在已存在二进制时生效）
# =============================================================================
param(
    [switch]$Stop,
    [switch]$NoBrowser,
    [switch]$NoBuild
)

$ErrorActionPreference = "Stop"
$Root = $PSScriptRoot
$Backend = Join-Path $Root "backend"
$Frontend = Join-Path $Root "frontend"
$BackendBin = Join-Path $Backend "smartgrader-server.exe"
$BackendUrl = "http://127.0.0.1:8000"
$FrontendUrl = "http://localhost:5173"

function Test-PortListener([int]$Port) {
    return [bool](Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue)
}

function Wait-Ready([string]$Url, [string]$Name, [int]$TimeoutSec) {
    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    while ((Get-Date) -lt $deadline) {
        try {
            if ($Name -eq "backend") { Invoke-RestMethod -Uri "$Url/api/health" -TimeoutSec 3 | Out-Null }
            else { Invoke-WebRequest -Uri $Url -TimeoutSec 3 -UseBasicParsing | Out-Null }
            return $true
        }
        catch { Start-Sleep -Milliseconds 700 }
    }
    return $false
}

# ---------------------------------------------------------------- 停止模式
if ($Stop) {
    $kill = @()
    $kill += @(Get-NetTCPConnection -LocalPort 8000, 5173 -State Listen -ErrorAction SilentlyContinue).OwningProcess
    $kill += @(Get-CimInstance Win32_Process | Where-Object {
            $_.CommandLine -match "smartgrader-server" -or
            $_.CommandLine -match "cmd/server" -or
            $_.CommandLine -match "node.*vite" -or
            $_.CommandLine -match "npm.*run dev"
        }).ProcessId
    $kill = $kill | Where-Object { $_ -and $_ -ne $PID } | Sort-Object -Unique
    foreach ($p in $kill) { Stop-Process -Id $p -Force -ErrorAction SilentlyContinue }
    Write-Host "[stop] 已停止进程：$($kill -join ', ')"
    exit 0
}

# ---------------------------------------------------------------- 前置补齐
if (-not (Test-Path (Join-Path $Backend ".env"))) {
    Copy-Item (Join-Path $Root ".env.example") (Join-Path $Backend ".env")
    Write-Host "[bootstrap] 已生成 backend/.env（实接本地 LM Studio 可在前端引擎设置页或 .env 修改）"
}
if (-not $NoBuild -or -not (Test-Path $BackendBin)) {
    Write-Host "[bootstrap] 增量编译 Go 后端 smartgrader-server.exe ..."
    Push-Location $Backend
    $env:CGO_ENABLED = "0"
    go build -o $BackendBin ./cmd/server
    Pop-Location
}
if (-not (Test-Path (Join-Path $Frontend "node_modules"))) {
    Write-Host "[bootstrap] npm install ..."
    Push-Location $Frontend
    npm install --no-audit --no-fund
    Pop-Location
}

# ---------------------------------------------------------------- 启动
if (Test-PortListener 8000) {
    Write-Host "[skip] 后端 :8000 已在运行"
}
else {
    Start-Process powershell -ArgumentList "-NoExit", "-Command",
        "`$host.UI.RawUI.WindowTitle='SmartGrader backend (Go)'; Set-Location '$Backend'; .\smartgrader-server.exe"
}
if (Test-PortListener 5173) {
    Write-Host "[skip] 前端 :5173 已在运行"
}
else {
    Start-Process powershell -ArgumentList "-NoExit", "-Command",
        "`$host.UI.RawUI.WindowTitle='SmartGrader frontend'; Set-Location '$Frontend'; npm run dev"
}

# ---------------------------------------------------------------- 等待就绪
$okB = Wait-Ready $BackendUrl "backend" 90
$okF = Wait-Ready $FrontendUrl "frontend" 90

Write-Host ""
Write-Host ("后端  {0}  {1}" -f $BackendUrl, $(if ($okB) { "OK" } else { "!! 未就绪，看 backend 窗口日志" }))
Write-Host ("前端  {0}  {1}" -f $FrontendUrl, $(if ($okF) { "OK" } else { "!! 未就绪，看 frontend 窗口日志" }))
if ($okF -and -not $NoBrowser) { Start-Process $FrontendUrl }
if (-not ($okB -and $okF)) { exit 1 }
