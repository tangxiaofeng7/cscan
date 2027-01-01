#requires -Version 7
[CmdletBinding()]
param(
    [ValidateSet('Status','CopyPassword','Down')][string]$Action = 'Status',
    # Slot names are also archive directory names. Reject Windows device names.
    [ValidateScript({
        $_ -cmatch '\A[a-z][a-z0-9-]{0,23}\z' -and
        $_ -cnotmatch '\A(?:con|prn|aux|nul|com[0-9]|lpt[0-9])\z'
    })]
    [string]$Slot = 'default'
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'network.ps1')
$output = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../output')).Path
if ((Get-Item -LiteralPath $output).LinkType) { throw 'Unexpected output directory' }
$stateName = if ($Slot -eq 'default') { 'mcp-local' } else { "mcp-local-$Slot" }
$state = Join-Path $output "$stateName.json"
$credential = Join-Path $output "$stateName.credential.xml"
$lock = [IO.File]::Open((Join-Path $output 'lab.lock'), 'OpenOrCreate', 'ReadWrite', 'None')
try {
    if (!(Test-Path -LiteralPath $state)) {
        Write-Host "No retained lab in slot $Slot."
        return
    }
    if ((Get-Item -LiteralPath $state -Force).LinkType) { throw 'Unexpected lab state link' }
    $lab = Get-Content -Raw -LiteralPath $state | ConvertFrom-Json
    # Prior registrations had no slot and belong exclusively to default.
    $legacy = $Slot -eq 'default' -and $null -eq $lab.slot
    if (!$legacy -and ![object]::Equals($lab.slot, $Slot)) { throw 'Lab slot mismatch' }
    $offline = [object]::Equals($lab.backendNetwork, 'none')
    $bridge = [object]::Equals($lab.backendNetwork, 'internal-bridge')
    if (!$bridge -and !$offline -and $null -ne $lab.backendNetwork) { throw 'Unknown lab network mode' }
    $project = $lab.project
    if ($project -isnot [string] -or $project -cnotmatch '\Acscan-mcp-[a-f0-9]{12}\z') { throw 'Invalid lab project' }
    $engine = docker info --format '{{.ID}}'
    if ($LASTEXITCODE -or !$engine -or $engine -ne $lab.engine) { throw 'Unexpected Docker engine' }
    $record = Get-Content -LiteralPath (Join-Path $output 'lab-history.jsonl') | ConvertFrom-Json |
        Where-Object { $_.local.project -eq $project -and $_.local.engine -eq $engine -and
            $_.local.slot -eq $lab.slot -and $_.local.backendNetwork -eq $lab.backendNetwork -and
            $_.steps.retain -eq 'passed' }
    if (!$record) { throw 'No matching retained lab record' }
    $containers = @(docker ps -a --filter "label=com.docker.compose.project=$project" --format '{{.Names}}')
    if ($LASTEXITCODE) { throw 'Cannot inspect Docker project' }
    $allowed = 'artex','cscan-api','mongodb','postgres','redis','web'
    if ($offline) { $allowed += 'offline' }
    if ($legacy) { $allowed += 'cscan-lab' }
    $expected = $allowed | ForEach-Object { "${project}-$_-1" }
    if ($containers | Where-Object { $_ -cnotin $expected }) {
        throw 'Unexpected container in lab project'
    }
    # Cleanup must remain possible after a partial shutdown.
    if ($Action -ne 'Down') {
        if ($offline) { Assert-LabNamespaces $project }
        if ($bridge) { $null = Assert-LabBridge $project }
    }
    switch ($Action) {
        'Status' {
            Write-Host "cscan  $($lab.cscan)/organization  (mcpadmin)"
            Write-Host "ARTEX  $($lab.artex)/function/sync  (ARTEX)"
            docker ps -a --filter "label=com.docker.compose.project=$project" --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'
            if ($LASTEXITCODE) { throw 'Cannot inspect lab services' }
        }
        'CopyPassword' {
            # DPAPI encryption ties this file to the Windows user and machine.
            if ((Get-Item -LiteralPath $credential -Force).LinkType) { throw 'Unexpected credential link' }
            $login = Import-Clixml -LiteralPath $credential
            Set-Clipboard -Value $login.GetNetworkCredential().Password
            Write-Host 'Local test password copied to the clipboard.'
        }
        'Down' {
            # Compose checks required variables even for down. No original secrets are needed.
            $old = @{}
            try {
                foreach ($var in 'LAB_PG','LAB_JWT','LAB_WORKER','LAB_PASSWORD') {
                    $old[$var] = [Environment]::GetEnvironmentVariable($var)
                    [Environment]::SetEnvironmentVariable($var, 'unused-for-down')
                }
                $down = @('down','--volumes')
                if ($legacy -and "${project}-cscan-lab-1" -cin $containers) { $down += '--remove-orphans' }
                # Old projects have different network names and, in one case, a socket volume.
                $manifest = if ($bridge) { 'compose.yaml' } elseif ($offline) { 'offline-down.yaml' } else { 'legacy-down.yaml' }
                docker compose --project-name $project --file (Join-Path $PSScriptRoot $manifest) @down
                if ($LASTEXITCODE) { throw 'Lab cleanup failed' }
                $image = docker image ls --quiet "${project}:lab"
                if ($LASTEXITCODE) { throw 'Cannot inspect lab image' }
                if ($image) {
                    docker image rm "${project}:lab"
                    if ($LASTEXITCODE) { throw 'Lab image cleanup failed' }
                }
            } finally {
                foreach ($var in $old.Keys) { [Environment]::SetEnvironmentVariable($var, $old[$var]) }
            }
            if (Test-Path -LiteralPath $credential) { Remove-Item -LiteralPath $credential }
            Remove-Item -LiteralPath $state
            Write-Host "Removed $project and its temporary data."
        }
    }
} finally {
    $lock.Dispose()
}
