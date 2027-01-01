# CSCAN local dev: one-shot launcher for the full local stack
$ProjectRoot = $PSScriptRoot

$logDir = Join-Path $ProjectRoot "log"
if (-not (Test-Path $logDir)) {
    New-Item -ItemType Directory -Path $logDir | Out-Null
}
$ts = Get-Date -Format "yyyyMMdd-HHmmss"

$apiLog = Join-Path $logDir "api-$ts.log"
$workerLog = Join-Path $logDir "worker-$ts.log"
$webLog = Join-Path $logDir "web-$ts.log"

$services = @()
$dependenciesStarted = $false
Push-Location -LiteralPath $ProjectRoot -ErrorAction Stop
try {
    Write-Host "[dev] Starting dependency stack (MongoDB + Redis)..."
    docker-compose -f docker-compose.dev.yaml up -d
    if ($LASTEXITCODE -ne 0) { throw '[dev] Failed to start dependency stack' }
    $dependenciesStarted = $true

    # Windows PowerShell 5.1 only supports inheriting the process environment.
    # The signing and storage keys belong only to the API.
    $apiOnlySettings = @('CSCAN_JWT_SECRET', 'CSCAN_AI_CONFIG_KEY')
    $backendSettings = @(
        'CSCAN_DEV', 'CSCAN_ALLOW_PLAINTEXT', 'CSCAN_WORKER_KEY', 'CSCAN_KEY',
        'CSCAN_MONGO_URI', 'CSCAN_TEST_MONGO_URI', 'CSCAN_MONGO_ROOT_PASSWORD',
        'CSCAN_MONGO_WORKER_PASSWORD', 'CSCAN_REDIS_PASSWORD', 'CSCAN_PROXY_KEY'
    ) + $apiOnlySettings
    $original = @{}
    foreach ($name in $backendSettings) {
        $original[$name] = [Environment]::GetEnvironmentVariable($name)
    }
    try {
        if ([string]::IsNullOrWhiteSpace($env:CSCAN_DEV)) { $env:CSCAN_DEV = "1" }
        if ([string]::IsNullOrWhiteSpace($env:CSCAN_ALLOW_PLAINTEXT)) { $env:CSCAN_ALLOW_PLAINTEXT = "1" }
        if ([string]::IsNullOrWhiteSpace($env:CSCAN_WORKER_KEY)) { $env:CSCAN_WORKER_KEY = [Guid]::NewGuid().ToString("N") }
        if ([string]::IsNullOrWhiteSpace($env:CSCAN_MONGO_URI)) { $env:CSCAN_MONGO_URI = "mongodb://127.0.0.1:27017" }

        $services += Start-Process -FilePath "cmd" -ArgumentList "/c","go run api/cscan.go -f api/etc/cscan.yaml > `"$apiLog`" 2>&1" -NoNewWindow -PassThru -WorkingDirectory $ProjectRoot -ErrorAction Stop
        foreach ($name in $apiOnlySettings) {
            if (Test-Path -LiteralPath "Env:$name") { Remove-Item -LiteralPath "Env:$name" -ErrorAction Stop }
        }
        $services += Start-Process -FilePath "cmd" -ArgumentList "/c","go run worker/main.go -s http://localhost:8888 > `"$workerLog`" 2>&1" -NoNewWindow -PassThru -WorkingDirectory $ProjectRoot -ErrorAction Stop

        foreach ($name in $backendSettings) {
            if (Test-Path -LiteralPath "Env:$name") { Remove-Item -LiteralPath "Env:$name" -ErrorAction Stop }
        }
        $web = Start-Process -FilePath "cmd" -ArgumentList "/c","cd web && (if not exist node_modules call npm install) && npm run dev > `"$webLog`" 2>&1" -NoNewWindow -PassThru -WorkingDirectory $ProjectRoot -ErrorAction Stop
        $services += $web
    } finally {
        foreach ($name in $backendSettings) {
            if ($null -ne $original[$name]) {
                Set-Item -LiteralPath "Env:$name" -Value $original[$name]
            } elseif (Test-Path -LiteralPath "Env:$name") {
                Remove-Item -LiteralPath "Env:$name"
            }
        }
    }
    Write-Host "[dev] Starting local services (API / Worker / Web)..."
    Write-Host "[dev] Logs:"
    Write-Host "  API   : $apiLog"
    Write-Host "  Worker: $workerLog"
    Write-Host "  Web   : $webLog"
    Write-Host "[dev] API health: http://127.0.0.1:8888/health"
    Write-Host "[dev] Press Ctrl+C to stop all (volumes are preserved by default; set CLEAN_DEV_VOLUMES=1 to remove them)."

    # Vite can switch ports when 7777 is busy. Use its Local URL, ignoring ANSI colors.
    Write-Host "[dev] Waiting for the Web URL..."
    $deadline = (Get-Date).AddSeconds(30)
    $webUrl = $null
    while (-not $web.HasExited -and (Get-Date) -lt $deadline) {
        $viteOutput = Get-Content -LiteralPath $webLog -Raw -ErrorAction SilentlyContinue
        if (($viteOutput -replace '\x1b\[[0-9;]*m', '') -match 'Local:\s+(https?://\S+)') {
            $webUrl = $Matches[1]
            break
        }
        Start-Sleep -Milliseconds 250
    }
    if ($webUrl) {
        Write-Host "[dev] Open $webUrl" -ForegroundColor Cyan
    } elseif ($web.HasExited) {
        Write-Warning "Web process exited. Check $webLog"
    } else {
        Write-Warning "Web URL not detected yet (default http://localhost:7777). Check $webLog"
    }

    $services | Where-Object { -not $_.HasExited } | Wait-Process
} finally {
    try {
        Write-Host "[dev] Stopping all local services..."
        $services | ForEach-Object {
            if (-not $_.HasExited) { taskkill /T /F /PID $_.Id 2>$null }
        }
        if ($dependenciesStarted) {
            # An interrupted startup must never remove persistent data.
            if ($services.Count -eq 3 -and $env:CLEAN_DEV_VOLUMES -eq "1") {
                Write-Host "[dev] Stopping dependency stack and removing volumes..."
                docker-compose -f docker-compose.dev.yaml down -v 2>$null
            } else {
                Write-Host "[dev] Stopping dependency stack (volumes are preserved; set CLEAN_DEV_VOLUMES=1 to remove them)..."
                docker-compose -f docker-compose.dev.yaml down 2>$null
            }
        }
        Write-Host "[dev] All stopped"
    } finally {
        Pop-Location
    }
}
