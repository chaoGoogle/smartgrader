# =============================================================================
# SmartGrader 一键启动开发环境
#   后端 uvicorn(:8000, --reload) + 前端 vite(:5173)，各自独立窗口
#
# 用法：
#   .\start-dev.ps1              启动（venv / node_modules / .env 缺失时自动补齐；已占端口跳过）
#   .\start-dev.ps1 -Stop        停止前后端
#   .\start-dev.ps1 -NoBrowser   启动后不自动打开浏览器
# 双击入口：start-dev.cmd（停止：start-dev.cmd -Stop）
# =============================================================================
param(
    [switch]$Stop,
    [switch]$NoBrowser
)

$ErrorActionPreference = "Stop"
$Root = $PSScriptRoot
$Backend = Join-Path $Root "backend"
$Frontend = Join-Path $Root "frontend"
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
            $_.CommandLine -match "uvicorn app\.main:app" -or
            $_.CommandLine -match "node.*vite" -or
            $_.CommandLine -match "npm.*run dev"
        }).ProcessId
    $kill = $kill | Where-Object { $_ -and $_ -ne $PID } | Sort-Object -Unique
    foreach ($p in $kill) { Stop-Process -Id $p -Force -ErrorAction SilentlyContinue }
    Write-Host "[stop] 已停止进程：$($kill -join ', ')"
    exit 0
}

# ---------------------------------------------------------------- 前置补齐
$py = if (Get-Command py -ErrorAction SilentlyContinue) { "py" } else { "python" }

if (-not (Test-Path (Join-Path $Backend ".venv\Scripts\python.exe"))) {
    Write-Host "[bootstrap] 创建 backend venv 并安装依赖（首次较慢）..."
    & $py -m venv (Join-Path $Backend ".venv")
    & (Join-Path $Backend ".venv\Scripts\python.exe") -m pip install -q -r (Join-Path $Backend "requirements.txt")
}
if (-not (Test-Path (Join-Path $Backend ".env"))) {
    Copy-Item (Join-Path $Root ".env.example") (Join-Path $Backend ".env")
    Write-Host "[bootstrap] 已生成 backend/.env（实接 LM Studio 改 LLM_MOCK_MODE=false）"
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
        "`$host.UI.RawUI.WindowTitle='SmartGrader backend'; Set-Location '$Backend'; .venv\Scripts\python -m uvicorn app.main:app --reload --port 8000"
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
