#requires -Version 7
[CmdletBinding()]
param([string]$ArtexBinary = (Join-Path $PSScriptRoot '../../../ARTEX-main/dist/amd64/artex'))

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$binary = (Resolve-Path -LiteralPath $ArtexBinary).Path
$name = 'cscan-receipts-' + [guid]::NewGuid().ToString('N').Substring(0, 12)
$image = "${name}:receipts"
$compose = @('compose', '--project-name', $name, '--file', (Join-Path $PSScriptRoot 'jobs.yaml'))
$dir = [IO.Directory]::CreateTempSubdirectory($name)
$stage = $dir.FullName
$previous = @{}
foreach ($key in 'GOOS','GOARCH','CGO_ENABLED','LAB_PG') {
    $previous[$key] = [Environment]::GetEnvironmentVariable($key)
}

function Invoke-ReceiptCommand([string]$Program, [string[]]$Arguments) {
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Program failed with exit code $LASTEXITCODE" }
}

$started = $built = $false
Push-Location -LiteralPath $root
try {
    $hash = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash
    Write-Host "$name ARTEX SHA256 $hash"
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $env:LAB_PG = [guid]::NewGuid().ToString('N')
    Invoke-ReceiptCommand go @('test', '-c', '-tags', 'artexlab', '-o', (Join-Path $stage 'jobs.test'), './api/internal/logic')
    Copy-Item -LiteralPath $binary -Destination (Join-Path $stage 'artex')
    Invoke-ReceiptCommand docker @('build','--quiet','-t',$image,'-f',(Join-Path $PSScriptRoot 'jobs.Dockerfile'),$stage)
    $built = $true
    $started = $true
    Invoke-ReceiptCommand docker ($compose + @('up','-d','--wait','--wait-timeout','120','fixture','redis','postgres','artex'))
    $network = Invoke-ReceiptCommand docker @('network','inspect',"${name}_isolated",'--format','{{.Internal}}')
    if ($network -cne 'true') { throw 'Expected an internal network' }
    $running = Invoke-ReceiptCommand docker ($compose + @('exec','-T','artex','sha256sum','/proc/1/exe'))
    if (($running -split '\s+')[0] -ne $hash) { throw 'Running ARTEX executable mismatch' }
    Write-Host 'PASS original ARTEX executable and isolated network'
    Invoke-ReceiptCommand docker ($compose + @('run','--rm','-T','--no-deps','checks')) |
        Tee-Object -Variable evidence | ForEach-Object { Write-Host $_ }
    if (!($evidence -match '^--- PASS: TestMCPOriginalARTEXReceipts ')) { throw 'Missing receipt evidence' }
    if ((Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash -cne $hash) { throw 'ARTEX source changed' }
} finally {
    try {
        if ($started) { Invoke-ReceiptCommand docker ($compose + @('down','--volumes','--timeout','5')) }
        if ($built) { Invoke-ReceiptCommand docker @('image','rm',$image) }
    } finally {
        Pop-Location
        foreach ($key in $previous.Keys) { [Environment]::SetEnvironmentVariable($key, $previous[$key]) }
        $testDir = Get-Item -LiteralPath $stage -Force
        if ($testDir.FullName -cne $stage -or $testDir.LinkType -or !$testDir.Name.StartsWith($name)) {
            throw 'Unexpected receipt test directory'
        }
        foreach ($file in 'artex','jobs.test') {
            $path = Join-Path $stage $file
            if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path }
        }
        [IO.Directory]::Delete($stage, $false)
    }
}
Write-Host 'PASS original ARTEX receipt round trips and lab cleanup'
