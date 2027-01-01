# A disposable module verifies both linters with and without diagnostics.
[CmdletBinding()]
param([Parameter(Mandatory = $true)][string]$ToolDirectory)
$ErrorActionPreference = 'Stop'
$tools = (Resolve-Path -LiteralPath $ToolDirectory).Path
$shell = if ($PSVersionTable.PSEdition -eq 'Core') { 'pwsh.exe' } else { 'powershell.exe' }
$output = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../output'))
$name = 'lint-test-' + [guid]::NewGuid().ToString('N')
$root = Join-Path $output $name
$dirs = @('api', 'internal', 'pkg', 'worker', 'tools')
$null = New-Item -ItemType Directory -Path $root
try {
    Set-Content -LiteralPath "$root/go.mod" -Encoding ASCII -Value "module fixture.invalid/lint`ngo 1.27.0"
    foreach ($dir in $dirs + 'output') {
        $null = New-Item -ItemType Directory -Path "$root/$dir"
    }
    Copy-Item -LiteralPath "$PSScriptRoot/check_go_lint.ps1" -Destination "$root/tools"
    Set-Content -LiteralPath "$root/output/old.go" -Encoding ASCII -Value "package old`nvar _ = missingFromSnapshot"
    foreach ($broken in @($true, $false)) {
        foreach ($dir in $dirs) {
            $fn = if ($broken) { "unused_$dir" } else { 'Exported' }
            Set-Content -LiteralPath "$root/$dir/fixture.go" -Encoding ASCII -Value "package fixture`n`nfunc $fn() {}"
        }
        $log = & (Join-Path $PSHOME $shell) -NoProfile -NonInteractive -File "$root/tools/check_go_lint.ps1" -ToolDirectory $tools 2>&1
        $expected = [int]$broken
        if ($LASTEXITCODE -ne $expected -or $log -notcontains "staticcheck exit=$expected / golangci-lint exit=$expected" -or
            ($log -match 'missingFromSnapshot')) {
            throw "Unexpected lint result for broken=$broken`n$($log -join [Environment]::NewLine)"
        }
        if ($broken) {
            foreach ($dir in $dirs) {
                foreach ($rule in @('U1000', 'unused')) {
                    if (-not ($log -match "unused_$dir is unused \($rule\)")) { throw "$rule missed $dir" }
                }
            }
        }
    }
    Write-Output 'Both linters checked all five source roots and ignored the stale output fixture.'
}
finally {
    $target = Get-Item -LiteralPath $root
    if ($target.Parent.FullName -eq $output -and $target.Name -eq $name -and -not $target.LinkType) {
        Remove-Item -LiteralPath $target.FullName -Recurse -Force
    }
}
