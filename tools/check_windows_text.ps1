# Keep this checker ASCII-only so Windows PowerShell 5.1 can read it.
# No application scripts, downloaded files or generated commands are executed.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$utf8 = [System.Text.UTF8Encoding]::new($false, $true)
$issues = [System.Collections.Generic.List[string]]::new()

function Test-CscanPowerShellText([string]$Name, [string]$Text) {
    $parseErrors = $null
    $tokens = $null
    [void][System.Management.Automation.Language.Parser]::ParseInput(
        $Text, [ref]$tokens, [ref]$parseErrors
    )
    foreach ($e in $parseErrors) {
        $issues.Add("$Name line $($e.Extent.StartLineNumber) $($e.ErrorId)")
    }
}

foreach ($file in @('dev.ps1', 'docker/mcp/verify.ps1', 'docker/mcp/local.ps1')) {
    $filePath = Join-Path $root $file
    if ($file.StartsWith('docker/mcp/') -and -not (Test-Path -LiteralPath $filePath -PathType Leaf)) {
        Write-Output "Optional local verification script absent: $file"
        continue
    }
    $source = [IO.File]::ReadAllText($filePath, $utf8)
    Test-CscanPowerShellText $file $source
}

# Inspect source literals in memory. Do not load the Go or Vue application.
$go = [IO.File]::ReadAllText((Join-Path $root 'api/internal/handler/worker/statichandler.go'), $utf8)
$literal = [regex]::Match($go, '(?s)func WorkerTunePsHandler\b.*?content := `([^`]+)`')
if (-not $literal.Success) { throw 'Embedded PowerShell text not found.' }
$body = $literal.Groups[1].Value
Test-CscanPowerShellText 'PowerShell UTF-8' $body
if ($body -match '[^\x00-\x7f]' -and $body[0] -ne [char]0xFEFF -and
        $go.Substring($literal.Index + $literal.Length) -match 'w\.Write\(\[\]byte\(content\)\)') {
    $issues.Add('Non-ASCII PowerShell text without a UTF-8 BOM is ambiguous in PowerShell 5.1.')
    $legacyText = [Text.Encoding]::GetEncoding(936).GetString($utf8.GetBytes($body))
    Test-CscanPowerShellText 'PowerShell CP936' $legacyText
}

$view = [IO.File]::ReadAllText((Join-Path $root 'web/src/views/Worker.vue'), $utf8)
$parameters = [regex]::Matches($view, 'set "?CSCAN_(?:SERVER|KEY)=\$\{installInfo\.\w+\}"?\s*&&')
if ($parameters.Count -ne 2) { throw 'Expected two CMD parameter templates.' }
foreach ($parameter in $parameters) {
    $sample = $parameter.Value -replace '\$\{[^}]+\}', 'sample'
    if ($sample -match '^set [^"]+=sample\s+&&') {
        $issues.Add('CMD parameter template would include trailing whitespace.')
    }
}
Write-Output "PowerShell $($PSVersionTable.PSVersion), issues $($issues.Count)"
foreach ($issue in $issues) { [Console]::Error.WriteLine($issue) }
if ($issues.Count) { exit 1 }
