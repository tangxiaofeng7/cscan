# Keep the Windows launcher aligned with the web lockfile's supported releases.
function Test-ConsoleNodeVersion([string]$Version) {
    if ($Version -cnotmatch '^v?([0-9]+\.[0-9]+\.[0-9]+)$') { return $false }
    $release = $null
    if (![version]::TryParse($Matches[1], [ref]$release)) { return $false }
    return ($release.Major -eq 22 -and $release -ge [version]'22.22.2') -or
        ($release.Major -eq 24 -and $release -ge [version]'24.15.0') -or $release.Major -ge 26
}

function Get-ConsoleNode {
    # Inspect version metadata before invoking a candidate. Never search outside PATH.
    foreach ($cmd in Get-Command node.exe -CommandType Application -All -ErrorAction SilentlyContinue) {
        if (!(Test-ConsoleNodeVersion $cmd.FileVersionInfo.ProductVersion)) { continue }
        $version = & $cmd.Path --version
        if ($LASTEXITCODE -ne 0 -or !(Test-ConsoleNodeVersion $version)) {
            throw 'Selected Node executable did not report a supported release.'
        }
        return [pscustomobject]@{ Path = $cmd.Path; Version = $version }
    }
    throw 'Expected Node.js 22.x >=22.22.2, 24.x >=24.15.0 or >=26 on PATH.'
}

function Get-ConsoleNpmCli([string]$NodePath) {
    # npm.cmd may silently prefer its adjacent node.exe over the selected runtime.
    $npm = Get-Command npm.cmd -CommandType Application -ErrorAction SilentlyContinue
    foreach ($exe in $npm.Path, $NodePath) {
        if (!$exe) { continue }
        $cli = Join-Path (Split-Path -Parent $exe) 'node_modules/npm/bin/npm-cli.js'
        if (Test-Path -LiteralPath $cli -PathType Leaf) { return $cli }
    }
    throw 'Expected npm CLI next to npm.cmd or the selected Node.js installation.'
}
