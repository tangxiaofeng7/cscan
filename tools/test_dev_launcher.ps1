# Exercise the launcher in a fresh PowerShell process. No Docker, service, log
# content or process handles from the developer's machine are used.
param([string]$Launcher = (Join-Path $PSScriptRoot '../dev.ps1'))

$ErrorActionPreference = 'Stop'
# Historical replays pass the old launcher explicitly and only exercise the
# original URL and process-wait regression.
$checkIsolation = !$PSBoundParameters.ContainsKey('Launcher')
$Launcher = (Resolve-Path -LiteralPath $Launcher).Path

# ReadAllText detects a BOM. Without one, Windows PowerShell 5.1 uses the
# system code page, which can swallow a newline after a UTF-8 comment.
if ([IO.File]::ReadAllText($Launcher, [Text.Encoding]::ASCII) -cne [IO.File]::ReadAllText($Launcher)) {
    throw 'Use ASCII or UTF-8 with a BOM in dev.ps1 for Windows PowerShell 5.1.'
}

function New-Item { }
function docker-compose {
    if ($args -contains 'down') { $launchTest.down++ }
    if ($args -contains '-v') { throw 'Unexpected volume removal' }
    $global:LASTEXITCODE = 0
}
function taskkill { $launchTest.stopped += $args[-1] }
function Start-Process {
    $launchTest.started++
    $launchTest.childKeys += ,$env:CSCAN_WORKER_KEY
    if ($checkIsolation -and $launchTest.started -eq 3 -and
        ($env:CSCAN_WORKER_KEY -or $env:CSCAN_MONGO_URI -or $env:CSCAN_JWT_SECRET -or $env:CSCAN_ALLOW_PLAINTEXT)) {
        throw 'Backend settings reached the frontend process'
    }
    if ($launchTest.failAt -eq $launchTest.started) { throw 'Simulated startup failure' }
    [pscustomobject]@{ Id = $launchTest.started; HasExited = $offline -and $launchTest.started -eq 3 }
}
function Get-Content {
    # Vite reports the other address first, with ANSI escapes within the URL.
    $esc = [char]27
    "Network: http://192.0.2.1:7000/`nLocal:   http://localhost:${esc}[1m7851${esc}[22m/"
}
function Start-Sleep { throw 'Vite output was not recognized on the first poll' }
function Wait-Process {
    param([Parameter(ValueFromPipeline)]$InputObject, [int[]]$Id)
    process {
        if ($Id) { $launchTest.waited += $Id }
        else { $launchTest.waited += $InputObject.Id }
    }
}

$variables = 'CSCAN_DEV', 'CSCAN_ALLOW_PLAINTEXT', 'CSCAN_WORKER_KEY', 'CSCAN_MONGO_URI'
$saved = @{}
foreach ($name in $variables + @('CSCAN_JWT_SECRET', 'CLEAN_DEV_VOLUMES')) {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name)
}
try {
    $env:CLEAN_DEV_VOLUMES = '0'
    foreach ($name in $variables) { Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue }
    $initialDirectory = (Get-Location).Path
    foreach ($offline in @($false, $true)) {
        $launchTest = @{ started = 0; waited = @(); down = 0; stopped = @(); childKeys = @() }
        $output = & $Launcher 3>&1 6>&1 | Out-String
        $expected = if ($offline) { '1,2' } else { '1,2,3' }
        if ($launchTest.started -ne 3) { throw 'Unexpected development service count' }
        if (($launchTest.waited -join ',') -ne $expected -or
            ($offline -and $output -notmatch '(?i)web.*exit') -or
            (!$offline -and !$output.Contains('http://localhost:7851/'))) {
            Write-Output 'DEV_LAUNCHER_ASSERTION_FAILED'
            exit 1
        }
        if ($checkIsolation) {
            if (!$launchTest.childKeys[0] -or $launchTest.childKeys[0] -cne $launchTest.childKeys[1] -or
                $launchTest.childKeys[2] -or $output.Contains($launchTest.childKeys[0])) {
                throw 'The temporary key must be shared only by the two Go children'
            }
            foreach ($name in $variables) {
                if (Test-Path -LiteralPath "Env:$name") { throw "Unexpected launcher setting $name" }
            }
        }
    }
    if ($checkIsolation) {
        $env:CSCAN_WORKER_KEY = 'fixture-key'
        $env:CSCAN_JWT_SECRET = 'fixture-secret'
        $env:CSCAN_ALLOW_PLAINTEXT = '0'
        $env:CLEAN_DEV_VOLUMES = '1'
        foreach ($failAt in 2, 3) {
            $launchTest = @{ started = 0; down = 0; stopped = @(); childKeys = @(); failAt = $failAt }
            try {
                $null = & $Launcher 3>&1 6>&1
                throw 'Missing startup error'
            } catch {
                if ($_.Exception.Message -cne 'Simulated startup failure') { throw }
            }
            if (($launchTest.stopped -join ',') -ne (1..($failAt - 1) -join ',') -or $launchTest.down -ne 1) {
                throw 'A partial launch must stop only the started services'
            }
            if ($launchTest.childKeys[0] -cne 'fixture-key' -or $env:CSCAN_WORKER_KEY -cne 'fixture-key' -or
                $env:CSCAN_JWT_SECRET -cne 'fixture-secret' -or $env:CSCAN_ALLOW_PLAINTEXT -cne '0' -or
                $env:CSCAN_DEV -or $env:CSCAN_MONGO_URI -or (Get-Location).Path -cne $initialDirectory) {
                throw 'The caller environment changed after startup failure'
            }
        }
    }
    Write-Output 'DEV_LAUNCHER_PASSED'
} finally {
    foreach ($name in $saved.Keys) {
        if ($null -eq $saved[$name]) {
            Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue
        } else {
            Set-Item -LiteralPath "Env:$name" -Value $saved[$name]
        }
    }
}
