#Requires -Version 7.4
# Test the runtime selection without launching Docker or installing packages.
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '../docker/console/node.ps1')

foreach ($v in '22.22.2','v22.23.0','24.15.0','v24.24.0','26.0.0','27.0.1') {
    if (!(Test-ConsoleNodeVersion $v)) { throw "Expected compatible Node $v" }
}
foreach ($v in '','20.19.0','22.22.1','23.10.0','v24.14.0','25.9.1','26.0.0-rc.1','24.15','unknown') {
    if (Test-ConsoleNodeVersion $v) { throw "Unexpected compatible Node $v" }
}

function Assert-ConsoleFailure([scriptblock]$Action, [string]$Message) {
    try { & $Action } catch {
        if ($_.Exception.Message -notlike $Message) { throw }
        return
    }
    throw "Expected failure matching $Message"
}

# The PATH can contain an older Node install with npm and a separate current runtime.
function Get-Command {
    param($Name, $CommandType, [switch]$All, $ErrorAction)
    if ($CommandType -ne 'Application') { throw 'Only application paths may be selected' }
    if ($Name -eq 'node.exe' -and $All) { return $candidates }
    if ($Name -eq 'npm.cmd') { return $npmCommand }
    throw "Unexpected command lookup $Name"
}
$old = [pscustomobject]@{ FileVersionInfo=@{ProductVersion='24.14.0'}; Path={ throw 'Old Node launched' } }
$current = [pscustomobject]@{ FileVersionInfo=@{ProductVersion='24.24.0'}; Path={
    if ($args.Count -ne 1 -or $args[0] -ne '--version') { throw 'Unexpected Node arguments' }
    $global:LASTEXITCODE = 0
    $reportedVersion
} }
$reportedVersion = 'v24.24.0'
$candidates = @($old, $current, $old)
if ((Get-ConsoleNode).Version -cne $reportedVersion) { throw 'Wrong Node selected' }
$reportedVersion = 'v24.14.0'
Assert-ConsoleFailure { Get-ConsoleNode } 'Selected Node executable*'
$candidates = @($old)
Assert-ConsoleFailure { Get-ConsoleNode } 'Expected Node.js*'
$candidates = @()
Assert-ConsoleFailure { Get-ConsoleNode } 'Expected Node.js*'

$runtime = Join-Path $PSScriptRoot 'test runtime/node.exe'
$npmCommand = @{ Path = Join-Path $PSScriptRoot 'npm installation/npm.cmd' }
$target = Join-Path $PSScriptRoot 'npm installation/node_modules/npm/bin/npm-cli.js'
function Test-Path {
    param($LiteralPath, $PathType)
    return $PathType -eq 'Leaf' -and $LiteralPath -ceq $target
}
if ((Get-ConsoleNpmCli $runtime) -cne $target) { throw 'Wrong npm CLI selected' }
$target = Join-Path $PSScriptRoot 'test runtime/node_modules/npm/bin/npm-cli.js'
if ((Get-ConsoleNpmCli $runtime) -cne $target) { throw 'Missing adjacent npm fallback' }
$npmCommand = $null
if ((Get-ConsoleNpmCli $runtime) -cne $target) { throw 'npm.cmd should be optional' }
$target = $null
Assert-ConsoleFailure { Get-ConsoleNpmCli $runtime } 'Expected npm CLI*'
Write-Output 'Console runtime checks passed (15 version boundaries, 4 Node and 4 npm selection cases).'
