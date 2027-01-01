# Isolate tools from the user's Go bin directory. No downloads unless -Install is set.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$ToolDirectory,
    [switch]$Install
)
$ErrorActionPreference = 'Stop'
$previous = @{}
foreach ($key in @('GOTOOLCHAIN','GOBIN','GOFLAGS','GOPROXY')) {
    $previous[$key] = [Environment]::GetEnvironmentVariable($key, 'Process')
}
$code = 0
Push-Location -LiteralPath (Split-Path -Parent $PSScriptRoot)
try {
    $env:GOTOOLCHAIN = 'go1.27.5'
    $env:GOFLAGS = '-mod=readonly'
    $env:GOBIN = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($ToolDirectory)
    $tools = @(
        @{Name='staticcheck'; Module='honnef.co/go/tools'; Version='v0.8.2'},
        @{Name='golangci-lint'; Module='github.com/golangci/golangci-lint/v2'; Version='v2.16.0'}
    )
    if ($Install) {
        [void][System.IO.Directory]::CreateDirectory($env:GOBIN)
        foreach ($item in $tools) {
            $pkg = '{0}/cmd/{1}@{2}' -f $item.Module, $item.Name, $item.Version
            go install $pkg
            if ($LASTEXITCODE -ne 0) { throw "Failed to install $pkg" }
        }
    }
    $env:GOPROXY = 'off'
    foreach ($item in $tools) {
        $exe = Join-Path $env:GOBIN ($item.Name + '.exe')
        if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw "Missing tool: $exe" }
        $info = @(go version -m $exe)
        $module = 'mod' + "`t" + $item.Module + "`t" + $item.Version + "`t"
        if ($LASTEXITCODE -ne 0 -or $info[0] -notmatch 'go1\.27\.5$' -or
            -not ($info | Where-Object { $_.Contains($module) })) {
            throw "Unexpected toolchain or module version: $exe"
        }
        Write-Output ("{0} {1} / {2}" -f $item.Name, $item.Version, $env:GOTOOLCHAIN)
    }
    # Ignored output/ snapshots can contain incomplete Go packages.
    $packages = @('./api/...', './internal/...', './pkg/...', './worker/...', './tools/...')
    & (Join-Path $env:GOBIN 'staticcheck.exe') @packages
    $first = $LASTEXITCODE
    & (Join-Path $env:GOBIN 'golangci-lint.exe') run --no-config --timeout=6m --max-issues-per-linter=0 --max-same-issues=0 --uniq-by-line=false @packages
    $second = $LASTEXITCODE
    Write-Output "staticcheck exit=$first / golangci-lint exit=$second"
    if ($first -ne 0 -or $second -ne 0) { $code = 1 }
}
finally {
    foreach ($key in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($key, $previous[$key], 'Process')
    }
    Pop-Location
}
exit $code
