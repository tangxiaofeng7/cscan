#requires -Version 7
[CmdletBinding()]
param(
    [string]$ArtexBinary = (Join-Path $PSScriptRoot '../../../ARTEX-main/dist/amd64/artex'),
    [switch]$KeepRunning,
    [switch]$CheckDefaultBridge,
    [switch]$CheckRoutedBridge,
    # Slot names are also archive directory names. Reject Windows device names.
    [ValidateScript({
        $_ -cmatch '\A[a-z][a-z0-9-]{0,23}\z' -and
        $_ -cnotmatch '\A(?:con|prn|aux|nul|com[0-9]|lpt[0-9])\z'
    })]
    [string]$Slot = 'default'
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'network.ps1')
. (Join-Path $PSScriptRoot 'default-summary.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$binary = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($ArtexBinary)
$project = 'cscan-mcp-' + [guid]::NewGuid().ToString('N').Substring(0,12)
$output = Join-Path $root 'output'
$stage = Join-Path $output $project
$summary = Join-Path $output 'lab-summary.json'
$stateName = if ($Slot -eq 'default') { 'mcp-local' } else { "mcp-local-$Slot" }
$state = Join-Path $output "$stateName.json"
$credential = Join-Path $output "$stateName.credential.xml"
$reports = @('web-build.log','frontend-tests.log','targeted-tests.log','lab-tests.log',
             'ui-tests.log','mcp-grant.png','mcp-projects.png','mcp-apps.png','mcp-ownership.png','mcp-reconciliation.png',
             'mcp-entry.png','mcp-draft.png','mcp-task-sync.png','mcp-assets-company.png','mcp-assets-ip.png',
             'mcp-expanded.png','mcp-expanded-review.png',
             'mcp-jobs.png','mcp-jobs-mobile.png','mcp-jobs-review.png','mcp-recon.png',
             'mcp-assets-app.png','ui-ownership.json','mcp-admin.png','mcp-audit.png','mcp-mobile.png','mcp-tokens.png')
if ($CheckDefaultBridge -and $CheckRoutedBridge) { throw 'Select one summary bridge per run' }
if ($CheckDefaultBridge -or $CheckRoutedBridge) { $reports += @('default-summary.json','default-entry.png') }
$run = [ordered]@{
    project = $project
    slot = $Slot
    startedUtc = [datetime]::UtcNow.ToString('o')
    status = 'running'
    steps = [ordered]@{}
    artexSHA256 = [ordered]@{}
}
$started = $built = $passed = $false
$createdCredential = $createdState = $false
$lock = $null
$compose = @('compose', '--project-name', $project, '--file', 'docker/mcp/compose.yaml')
$vars = @('GOOS','GOARCH','CGO_ENABLED','LAB_PG','LAB_JWT','LAB_PASSWORD','LAB_WORKER','LAB_WEB','LAB_ARTEX','LAB_RETAIN',
          'LAB_CONTAINER','LAB_ARTEX_IP','LAB_CSCAN_IP')
$previous = @{}
foreach ($name in $vars) { $previous[$name] = [Environment]::GetEnvironmentVariable($name) }

function Invoke-LabCommand([string]$Program, [string[]]$Parameters) {
    & $Program @Parameters
    if ($LASTEXITCODE -ne 0) { throw "$Program failed with exit code $LASTEXITCODE" }
}

function Start-LabStep([string]$Name) {
    if ($run.step) { $run.steps[$run.step] = 'passed' }
    $run.step = $Name
    $run.steps[$Name] = 'running'
    $run | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $summary -Encoding utf8
}

function Save-LabReports {
    if ($run.status -cne 'passed' -or $run.slot -cne $Slot -or $run.project -cne $project -or
        $project -cnotmatch '\Acscan-mcp-[a-f0-9]{12}\z') { throw 'Invalid report identity' }

    # Never follow a link into another slot. Publish only a complete, new project directory.
    $base = Join-Path $output 'mcp-reports'
    $parent = Join-Path $base $Slot
    foreach ($path in $output,$base,$parent) {
        [void][IO.Directory]::CreateDirectory($path)
        $directory = Get-Item -LiteralPath $path -Force
        if ($directory.FullName -ne $path -or ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Unexpected report directory'
        }
    }
    $destination = Join-Path $parent $project
    if (Test-Path -LiteralPath $destination) { throw 'Report archive already exists' }
    $pending = Join-Path $parent ".$project.partial"
    New-Item -ItemType Directory -Path $pending | Out-Null
    try {
        foreach ($name in $reports) {
            $file = Get-Item -LiteralPath (Join-Path $output $name) -Force
            if ($file.PSIsContainer -or $file.LinkType -or !$file.Length) { throw "Invalid report $name" }
            [IO.File]::Copy($file.FullName, (Join-Path $pending $name), $false)
        }
        $run.reportPath = "mcp-reports/$Slot/$project"
        $run.steps.archive = 'passed'
        $run | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $pending 'lab-summary.json') -Encoding utf8
        $source = Get-Item -LiteralPath $pending -Force
        if ($source.FullName -ne $pending -or $source.LinkType -or
            [IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($destination)) -ne $parent) {
            throw 'Unexpected report archive path'
        }
        [IO.Directory]::Move($source.FullName, $destination)
    } catch {
        # Remove only the named files in the new temporary directory. Never touch a prior archive.
        $source = Get-Item -LiteralPath $pending -Force -ErrorAction SilentlyContinue
        if ($source -and $source.FullName -eq $pending -and !$source.LinkType) {
            foreach ($name in ($reports + 'lab-summary.json')) { [IO.File]::Delete((Join-Path $pending $name)) }
            [IO.Directory]::Delete($pending)
        }
        throw
    }
    Write-Host "Reports saved in $destination"
}

function Get-LabArtexHash {
    # The lab entrypoint runs ARTEX as PID 1. Check the process, not just the image file.
    $digest = Invoke-LabCommand docker ($compose + @('exec','-T','artex','sha256sum','/proc/1/exe'))
    if ($digest -notmatch '^([a-f0-9]{64})\s+/proc/1/exe$') { throw 'Invalid ARTEX process digest' }
    return $Matches[1].ToUpperInvariant()
}

function Test-LabNetwork {
    $run.network = Assert-LabBridge $project
    $env:LAB_CSCAN_IP = $run.network.cscanIP
    $env:LAB_ARTEX_IP = $run.network.artexIP
    $front = Invoke-WebRequest "$env:LAB_WEB/" -NoProxy -MaximumRedirection 0 -TimeoutSec 10
    $health = Invoke-WebRequest "$env:LAB_WEB/api/v1/health" -NoProxy -MaximumRedirection 0 -TimeoutSec 10
    $status = Invoke-WebRequest "$env:LAB_ARTEX/api/auth/status" -NoProxy -MaximumRedirection 0 -TimeoutSec 10
    if ($front.StatusCode -ne 200 -or $health.StatusCode -ne 200 -or $status.StatusCode -ne 200) {
        throw 'Loopback UI or health check failed'
    }
    foreach ($origin in $env:LAB_WEB,$env:LAB_ARTEX) {
        $denied = Invoke-WebRequest "$origin/api/mcp" -Method Post -Body '{}' -ContentType 'application/json' `
            -NoProxy -MaximumRedirection 0 -TimeoutSec 10 -SkipHttpErrorCheck
        if ($denied.StatusCode -ne 403) { throw 'UI gateway did not deny MCP access' }
    }
    $run.network.cscanHealth = $health.StatusCode
    $run.network.artexStatus = $status.StatusCode
    $run.network.externalMCP = $denied.StatusCode
    Write-Host 'PASS separate containers on an internal bridge, only UI ports published locally, both gateways deny MCP'
}

function Test-NativeInventory([object[]]$Rows) {
    # Keep the query static. Only selected browser fields travel as encoded JSON, never executable text.
    $uiJson = $Rows | Select-Object id,assetIds,taskId,ip,port,app,domain | ConvertTo-Json -Depth 4 -Compress
    $uiData = [Uri]::EscapeDataString($uiJson)
    # The current Compose project has its own disposable MongoDB. Only counts leave it.
    # Fresh manual imports must store the selected main task's ObjectID in
    # business_task_id. The legacy taskId fallback must not mask a missing link.
    $query = @'
const lab = db.getSiblingDB('cscan_mcp_lab');
const ui = JSON.parse(decodeURIComponent(process.env.CSCAN_UI_INVENTORY));
const draft = {
    status: 'CREATED', start_time: null, end_time: null, progress: 0,
    dispatch_generation: { $exists: false }, dispatch_intent: { $exists: false },
    dispatch_create_time: { $exists: false }
};
const legacy = { $or: [{ local_entry: { $exists: true } }, { source: 'offline-ui-test' }] };
const linked = lab.maintask.aggregate([
    { $match: draft },
    { $set: { taskHex: { $toString: '$_id' } } },
    { $lookup: { from: 'asset', localField: 'taskHex', foreignField: 'business_task_id', as: 'asset' } },
    { $unwind: '$asset' },
    { $lookup: { from: 'organization', let: { org: '$org_id' }, pipeline: [
        { $match: { $expr: { $eq: [{ $toString: '$_id' }, '$$org'] } } },
        { $project: { business_apps: 1 } }
    ], as: 'org' } },
    { $unwind: '$org' },
    { $match: {
        'asset.source': 'import', 'asset.business_app': { $type: 'string', $regex: /\S/ },
        $expr: { $and: [
            { $eq: ['$asset.business_task_id', '$taskHex'] },
            { $eq: ['$asset.org_id', '$org_id'] },
            { $isNumber: '$asset.port' },
            { $in: ['$asset.business_app', { $ifNull: ['$org.business_apps', []] }] }
        ] }
    } },
    { $group: { _id: '$org_id', records: { $push: {
        id: { $toString: '$asset._id' }, org: '$asset.org_id', task: '$asset.business_task_id', app: '$asset.business_app',
        host: '$asset.host', port: '$asset.port', service: '$asset.service', ipv4: '$asset.ip.ipv4'
    } } } }
]).toArray();
const assets = linked.flatMap(group => group.records);
let domainIPBindings = 0, uiAssetMatches = 0;
for (const { _id, records } of linked) {
    const row = ui.find(r => r.id === _id);
    if (!row || records.length !== 2 || !Array.isArray(row.assetIds) || row.assetIds.length !== 2 ||
        row.assetIds[0] === row.assetIds[1] || typeof row.domain !== 'string' || !row.domain ||
        typeof row.ip !== 'string' || !row.ip || row.domain === row.ip) continue;
    const [site, ip] = row.assetIds.map(id => records.find(a => a.id === id));
    const matches = (a, host, port) => a && a.org === row.id && a.task === row.taskId && a.app === row.app &&
        a.host === host && a.service === 'https' && Number.isInteger(port) && Number(a.port) === port;
    const siteOK = matches(site, row.domain, 443) &&
        Array.isArray(site.ipv4) && site.ipv4.length === 1 && site.ipv4[0]?.ip === row.ip;
    const ipOK = matches(ip, row.ip, row.port);
    if (siteOK) uiAssetMatches++;
    if (ipOK) uiAssetMatches++;
    if (siteOK && ipOK && site.ipv4[0].ip === ip.host) domainIPBindings++;
}
print(JSON.stringify({
    organizations: lab.organization.countDocuments({}),
    tasks: lab.maintask.countDocuments({}),
    drafts: lab.maintask.countDocuments(draft),
    executorTasks: lab.executor_task.countDocuments({}),
    assets: lab.asset.countDocuments({}),
    imported: lab.asset.countDocuments({ source: 'import' }),
    legacyRows: lab.organization.countDocuments(legacy) + lab.maintask.countDocuments(legacy) +
        lab.asset.countDocuments(legacy),
    linkedAssets: new Set(assets.map(a => a.id)).size,
    linkedTasks: new Set(assets.map(a => a.task)).size,
    linkedOrganizations: linked.length,
    domainIPBindings, uiAssetMatches
}));
'@
    $json = Invoke-LabCommand docker ($compose + @('exec','-T','-e',"CSCAN_UI_INVENTORY=$uiData",
        'mongodb','mongosh','--quiet','--norc','--eval',$query))
    $counts = $json | ConvertFrom-Json -AsHashtable
    $expected = [ordered]@{ organizations = 2; tasks = 2; drafts = 2; executorTasks = 0
        assets = 4; imported = 4; legacyRows = 0; linkedAssets = 4; linkedTasks = 2; linkedOrganizations = 2
        domainIPBindings = 2; uiAssetMatches = 4 }
    $run.nativeInventory = [ordered]@{}
    foreach ($key in $expected.Keys) {
        if ($counts[$key] -isnot [long] -and $counts[$key] -isnot [int]) { throw "Invalid inventory count for $key" }
        $run.nativeInventory[$key] = $counts[$key]
    }
    foreach ($key in $expected.Keys) {
        if ($counts[$key] -ne $expected[$key]) {
            throw "Native inventory mismatch for $key, expected $($expected[$key]), got $($counts[$key])"
        }
    }
    Write-Host 'PASS 2 organizations, 2 unstarted drafts, 4 imports match browser records and 2 domain/IP bindings'
}

function Test-ExpandedAccess([object]$Evidence, [bool]$Receiver) {
    if ($Evidence.tools.Count -ne 47 -or ($Evidence.tools | Sort-Object -Unique).Count -ne 47 -or
        $Evidence.successful.Count -lt 40 -or $Evidence.denied.Count -lt 23 -or
        ![object]::Equals($Evidence.previousCredentialUnchanged, $true) -or
        ![object]::Equals($Evidence.disabled, $true) -or ![object]::Equals($Evidence.restored, $true)) {
        throw 'Missing expanded MCP authorization evidence'
    }
    foreach ($name in $Evidence.tools) {
        if ($name -cnotin $Evidence.successful -and $name -cnotin $Evidence.denied) {
            throw "No expanded MCP call for $name"
        }
    }
    $jobs = @('get_fingerprint_batch_progress','get_fingerprint_batch_result','get_validation_result')
    $recon = @('search_external_assets','preview_task_chunks')
    $personal = @($jobs) + @($recon)
    $schema = @{
        'get_fingerprint_batch_progress' = @('taskId'); 'get_fingerprint_batch_result' = @('taskId')
        'get_validation_result' = @('batchId','taskId')
        'search_external_assets' = @('page','pageSize','platform','query')
        'preview_task_chunks' = @('config','maxChunkSize','maxTargetsPerChunk','minChunkSize','target')
    }
    if ($Evidence.jobChecks.Count -ne 5 -or ![object]::Equals($Evidence.jobsOnlyDisabled, $true) -or
        (Compare-Object $personal $Evidence.jobChecks.name -CaseSensitive)) {
        throw 'Missing independent personal grant or revocation evidence'
    }
    foreach ($row in $Evidence.jobChecks) {
        # Jobs have no owned fixture in the lab, so every expanded call is denied.
        # Search and preview run for the holder, so the expanded grant succeeds once.
        $succeeded = $row.name -cin $Evidence.successful
        $denied = $row.name -cin $Evidence.denied
        $consistent = if ($row.name -cin $jobs) { $denied -and !$succeeded } else { $succeeded }
        if ((Compare-Object $schema[$row.name] $row.fields -CaseSensitive) -or !$consistent -or
            ![object]::Equals($row.unownedDenied, $true)) {
            throw "Unexpected personal schema or unowned access for $($row.name)"
        }
    }
    if ($Receiver) {
        $expected = @($Evidence.tools | ForEach-Object { 'mcp__cscanlab__' + $_ })
        if (![object]::Equals($Evidence.discovery.refreshed, $true) -or
            ![object]::Equals($Evidence.discovery.revokedRefreshRejected, $true) -or
            (Compare-Object $expected $Evidence.discovery.tools -CaseSensitive)) {
            throw 'ARTEX expanded tool discovery or revocation mismatch'
        }
        $jobNames = @($personal | ForEach-Object { 'mcp__cscanlab__' + $_ })
        if (![object]::Equals($Evidence.jobDiscovery.refreshed, $true) -or
            ![object]::Equals($Evidence.jobDiscovery.revokedRefreshRejected, $true) -or
            (Compare-Object $jobNames $Evidence.jobDiscovery.tools -CaseSensitive)) {
            throw 'ARTEX independent job grant mismatch'
        }
    }
}

function Test-SyncParity([object]$Report) {
    $rows = $Report.ownership
    $transport = $Report.transport
    if ($Report.source -cne 'http://cscan-api:8888/api/mcp' -or
        $transport.clientIP -cne $run.network.artexIP -or $transport.serverIP -cne $run.network.cscanIP -or
        $transport.clientIP -eq $transport.serverIP -or $transport.requests -lt 1) {
        throw 'MCP transport does not match the Docker bridge endpoints'
    }
    $run.network.mcpChecks = $transport.requests
    $expectedTools = @('mcp__cscanlab__count_assets','mcp__cscanlab__get_task','mcp__cscanlab__list_projects')
    if (![object]::Equals($Report.discovery.refreshed, $true) -or
        ![object]::Equals($Report.discovery.revokedRefreshRejected, $true) -or
        (Compare-Object $expectedTools $Report.discovery.tools -CaseSensitive)) {
        throw 'ARTEX discovery or revocation mismatch'
    }
    $run.discovery = $Report.discovery
    Test-ExpandedAccess $Report.insights $true
    $run.insights = $Report.insights
    $syncTools = @('get_project','list_assets','list_projects_data','list_tasks')
    if (!$Report.receiverCalls -or (Compare-Object $syncTools $Report.receiverCalls.PSObject.Properties.Name -CaseSensitive)) {
        throw 'Incomplete ARTEX sync tool audit'
    }
    foreach ($tool in $syncTools) {
        $count = $Report.receiverCalls.$tool
        if (($count -isnot [long] -and $count -isnot [int]) -or $count -lt 1) {
            throw "Missing ARTEX sync calls for $tool"
        }
    }
    $run.receiverCalls = $Report.receiverCalls
    # The first task precedes company creation. Both replays reverse the selection order.
    $rounds = @(
        @{ mode = 'task'; selected = @($rows[1].taskId) }
        @{ mode = 'project'; selected = @($rows[0].id, $rows[1].id) }
        @{ mode = 'task'; selected = @($rows[1].taskId, $rows[0].taskId) }
        @{ mode = 'project'; selected = @($rows[1].id, $rows[0].id) }
    )
    if ($Report.syncRuns -isnot [array] -or $Report.syncRuns.Count -ne $rounds.Count -or
        ![object]::Equals($Report.repeatedSyncStable, $true)) { throw 'Expected four stable sync runs' }
    $parity = [ordered]@{ syncRuns = 0; visibleIPCounts = @(); assignedByRound = @(); matchedRows = 0; ownershipMatches = 0 }
    $run.syncParity = $parity
    for ($i = 0; $i -lt $rounds.Count; $i++) {
        $actual = $Report.syncRuns[$i]
        $expected = $rounds[$i]
        $count = $expected.selected.Count
        if (![object]::Equals($actual.mode, $expected.mode) -or
            $actual.selected -isnot [array] -or $actual.selected.Count -ne $count -or
            $actual.ownership -isnot [array] -or $actual.ownership.Count -ne $count) {
            throw "Unexpected selection in sync round $($i + 1)"
        }
        $assigned = 0
        for ($j = 0; $j -lt $count; $j++) {
            if (![object]::Equals($actual.selected[$j], $expected.selected[$j])) {
                throw "Unexpected selection ID in sync round $($i + 1)"
            }
            $item = $actual.ownership[$j]
            $row = $rows | Where-Object { $_.id -ceq $item.id }
            $chosen = if ($actual.mode -eq 'task') { $item.taskId } else { $item.id }
            if (!$row -or $chosen -cne $actual.selected[$j] -or $item.taskId -cne $row.taskId -or
                $item.cscan.ipAssetId -cne $row.assetId -or $item.cscan.ipListId -cnotin $row.assetIds) {
                throw "Ownership evidence does not match the selection in round $($i + 1)"
            }
            $company = if ($i -gt 0) { $row.companyId } else { $null }
            foreach ($kind in 'ip','app') {
                $owner = "${kind}CompanyId"
                $record = "${kind}AssetId"
                if ($item.cscan.$kind -cne $row.$kind -or $item.artex.$kind -cne $row.$kind -or
                    $item.cscan.$owner -cne $row.id -or $owner -cnotin $item.artex.PSObject.Properties.Name -or
                    ![object]::Equals($item.artex.$record, $row.$record) -or
                    ![object]::Equals($item.artex.$owner, $company)) {
                    throw "Unexpected $kind value, record or company in round $($i + 1)"
                }
                if ($null -ne $item.artex.$owner) { $assigned++ }
            }
        }
        $parity.assignedByRound += $assigned
        $counts = @{ app = $count; subdomain = $count; ip = $count; service = 2 * $count }
        foreach ($kind in $counts.Keys) {
            $value = $actual.synced.$kind
            if (($value -isnot [int] -and $value -isnot [long]) -or $value -ne $counts[$kind]) {
                throw "Unexpected $kind count in sync round $($i + 1)"
            }
        }
        $visible = $actual.visibleIPCount
        if (($visible -isnot [int] -and $visible -isnot [long]) -or $visible -ne $count) {
            throw "Unexpected visible IP count in sync round $($i + 1)"
        }
        $parity.visibleIPCounts += $visible
        $parity.syncRuns++
    }

    foreach ($id in 'companyId','ipAssetId','appAssetId') {
        if (!$rows[0].$id -or !$rows[1].$id -or $rows[0].$id -eq $rows[1].$id) {
            throw "Expected distinct $id values"
        }
    }
    if (![object]::Equals($Report.initial.ip, $rows[1].ipAssetId) -or
        ![object]::Equals($Report.initial.app, $rows[1].appAssetId)) {
        throw 'The initial IP or application ID changed after company assignment'
    }
    foreach ($row in $rows) {
        $fields = @{
            ip = $row.ip; domain = $row.domain; boundIP = $row.ip; app = $row.app
            port = $row.port; protocol = 'https'; domainPort = [long]443; domainProtocol = 'https'
        }
        foreach ($side in 'cscan','artex') {
            foreach ($field in $fields.Keys) {
                if (![object]::Equals($row.$side.$field, $fields[$field])) {
                    throw "$side read-back differs from the submitted $field"
                }
            }
        }
        $parity.matchedRows++
        foreach ($owner in 'ipCompanyId','appCompanyId') {
            if (![object]::Equals($row.$owner, $row.companyId)) { throw "Company mismatch for $owner" }
            $parity.ownershipMatches++
        }
    }
    Write-Host 'PASS four sync rounds, IP counts, matching cscan and ARTEX records, and stable company assignments'
}

Push-Location -LiteralPath $root
try {
    # Never mix reports from overlapping runs or mistake an old screenshot for a new one.
    [void][IO.Directory]::CreateDirectory($output)
    if ((Get-Item -LiteralPath $output).LinkType) { throw 'Unexpected output directory' }
    $engine = Invoke-LabCommand docker @('info','--format','{{.ID}}')
    if ($KeepRunning -and !$IsWindows) { throw 'Retaining passwords requires Windows user encryption.' }
    $lock = [IO.File]::Open((Join-Path $output 'lab.lock'), 'OpenOrCreate', 'ReadWrite', 'None')
    if ($KeepRunning -and ((Test-Path -LiteralPath $state) -or (Test-Path -LiteralPath $credential))) {
        $lock.Dispose()
        $lock = $null
        throw "An existing lab is registered. Check ./docker/mcp/local.ps1 -Slot $Slot before starting another."
    }
    Start-LabStep 'prepare'
    foreach ($name in $reports) {
        $path = Join-Path $output $name
        if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path }
    }
    New-Item -ItemType Directory -Path $stage | Out-Null
    $hash = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash
    $run.artexSHA256.source = $hash
    Write-Host "ARTEX SHA256 $hash"
    Start-LabStep 'webBuild'
    if (!(Test-Path -LiteralPath 'web/node_modules/.bin/vite')) {
        Invoke-LabCommand npm @('ci','--prefix','web','--no-audit','--no-fund')
    }
    Invoke-LabCommand npm @('run','build','--prefix','web') > output/web-build.log
    Start-LabStep 'webTests'
    Invoke-LabCommand npm @('run','test','--prefix','web','--','--run') *> output/frontend-tests.log
    Start-LabStep 'goTests'
    Invoke-LabCommand go @('test','-count=1','./api/...','./internal/model') > output/targeted-tests.log

    Start-LabStep 'buildLab'
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    Invoke-LabCommand go @('build','-o',"$stage/cscan-api",'./api')
    Invoke-LabCommand go @('test','-c','-o',"$stage/mcp.test",'./api/internal/mcpbridge')
    Copy-Item -LiteralPath $binary -Destination "$stage/artex"
    Copy-Item -LiteralPath docker/cscan-api.yaml -Destination "$stage/cscan.yaml"
    Copy-Item -LiteralPath docker/mcp/nginx.conf -Destination $stage
    Copy-Item -LiteralPath web/dist -Recurse -Destination $stage
    Invoke-LabCommand docker @('build','--quiet','-t',"${project}:lab",'-f','docker/mcp/Dockerfile',$stage)
    $built = $true

    if ($CheckDefaultBridge -or $CheckRoutedBridge) {
        Start-LabStep 'defaultBridge'
        $env:LAB_JWT = [guid]::NewGuid().ToString('N')
        $env:LAB_WORKER = [guid]::NewGuid().ToString('N')
        $env:LAB_PASSWORD = 'Q1c' + [guid]::NewGuid().ToString('N')
        $run.defaultBridge = Invoke-DefaultSummary -Project $project -Dedicated:$CheckRoutedBridge
        $stats = Get-Content -LiteralPath 'output/default-summary.json' -Raw | ConvertFrom-Json
        Test-ExpandedAccess $stats.insights $false
        if ($stats.network -cne $run.defaultBridge.network -or $stats.transport.clientIP -ne $run.defaultBridge.clientIP -or
            $stats.transport.serverIP -ne $run.defaultBridge.apiIP -or
            $stats.projects -ne 2 -or $stats.tasks -ne 3 -or $stats.assetExport -ne $false) {
            throw 'Default bridge evidence mismatch'
        }
        Write-Host "PASS $($run.defaultBridge.network) via $($run.defaultBridge.gateway), $($stats.transport.requests) MCP checks"
    }

    Start-LabStep 'startLab'
    $env:LAB_PG = [guid]::NewGuid().ToString('N')
    $env:LAB_JWT = [guid]::NewGuid().ToString('N')
    $env:LAB_WORKER = [guid]::NewGuid().ToString('N')
    $env:LAB_PASSWORD = 'Q1c' + [guid]::NewGuid().ToString('N')
    $started = $true
    Invoke-LabCommand docker ($compose + @('up','-d'))
    Start-LabStep 'artexIntegrity'
    $run.artexSHA256.running = Get-LabArtexHash
    if ($run.artexSHA256.running -ne $hash) { throw 'ARTEX process differs from the supplied binary' }

    # The initial check authenticates against a fresh lab and verifies it is empty.
    Start-LabStep 'TestDockerARTEX'
    $checks = @(& docker @compose run -T --rm checks 2>&1)
    $code = $LASTEXITCODE
    $checks | Set-Content -LiteralPath output/lab-tests.log
    $checks | Where-Object { $_ -notmatch 'INFO cscan.mcp.read' }
    if ($code -ne 0 -or !($checks -cmatch '^--- PASS: TestDockerARTEX(?:\s|$)') -or
        ($checks -cmatch '^\s*--- (?:SKIP|FAIL):')) {
        throw 'TestDockerARTEX failed, skipped or did not run. See output/lab-tests.log'
    }
    Start-LabStep 'isolation'
    $env:LAB_WEB = 'http://' + (Invoke-LabCommand docker ($compose + @('port','web','80')))
    $env:LAB_ARTEX = 'http://' + (Invoke-LabCommand docker ($compose + @('port','web','8080')))
    Test-LabNetwork
    # Only the browser creates the synthetic records and verifies their ownership.
    Start-LabStep 'browser'
    $env:LAB_RETAIN = if ($KeepRunning) { '1' } else { '0' }
    $env:LAB_CONTAINER = "${project}-artex-1"
    Invoke-LabCommand node @('web/e2e/mcp-lab.mjs') | Tee-Object -FilePath output/ui-tests.log
    foreach ($name in $reports) {
        if (!(Get-Item -LiteralPath (Join-Path $output $name)).Length) { throw "Empty report $name" }
    }
    $uiReport = Get-Content -LiteralPath output/ui-ownership.json -Raw -Encoding utf8
    if (!($uiReport | Test-Json)) { throw 'Invalid UI ownership report' }
    $ownership = $uiReport | ConvertFrom-Json
    $orgIds = @($ownership.ownership.id | Sort-Object -Unique)
    if ($ownership.input -cne 'browser' -or $ownership.ownership -isnot [array] -or
        $ownership.ownership.Count -ne 2 -or $orgIds.Count -ne 2) {
        throw 'Expected two browser-created organizations'
    }

    Start-LabStep 'nativeInventory'
    Test-NativeInventory -Rows $ownership.ownership

    Start-LabStep 'syncParity'
    Test-SyncParity -Report $ownership

    Start-LabStep 'audit'
    $audit = (Invoke-LabCommand docker ($compose + @('logs','--no-color','cscan-api'))) -join "`n"
    if ($audit -match 'cscan_(pat|mcp)_') { throw 'Credential found in API logs' }
    foreach ($tool in 'list_projects','list_tasks','get_task','count_assets','list_assets','get_asset_detail') {
        # slog quotes multi-ID arrays. Verify both UI IDs, even on different pages.
        $pattern = 'cscan\.mcp\.read user_id=[a-f0-9]{24} token_id=[a-f0-9]{24} tool=' + $tool +
            ' organization_ids="?\[(?<ids>[a-f0-9 ]+)\]"? outcome=ok'
        $logged = @([regex]::Matches($audit, $pattern) | ForEach-Object { $_.Groups['ids'].Value.Split(' ') } | Sort-Object -Unique)
        if (!$logged.Count -or (Compare-Object $orgIds $logged)) {
            throw "Audit organization IDs differ from the UI for cscan-api $tool"
        }
    }
    Write-Host 'PASS audit identity and organization IDs, no plaintext credential found in API logs'
    Start-LabStep 'finalIntegrity'
    $recheck = Assert-LabBridge $project
    if ($recheck.cscanIP -cne $run.network.cscanIP -or $recheck.artexIP -cne $run.network.artexIP) {
        throw 'Docker bridge endpoints changed during verification'
    }
    $run.artexSHA256.afterUI = Get-LabArtexHash
    if ($run.artexSHA256.afterUI -ne $hash) { throw 'ARTEX process changed during the tests' }
    $run.artexSHA256.after = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash
    if ($run.artexSHA256.after -ne $hash) { throw 'ARTEX binary changed' }
    if ($KeepRunning) {
        Start-LabStep 'retain'
        $secret = ConvertTo-SecureString $env:LAB_PASSWORD -AsPlainText -Force
        [pscredential]::new('mcpadmin', $secret) | Export-Clixml -LiteralPath $credential -NoClobber
        $createdCredential = $true
        $run.local = [ordered]@{ project = $project; slot = $Slot; engine = $engine; backendNetwork = 'internal-bridge'
            cscan = $env:LAB_WEB; artex = $env:LAB_ARTEX }
        $run.local | ConvertTo-Json | Out-File -LiteralPath $state -Encoding utf8 -NoClobber
        $createdState = $true
        Write-Host "Local cscan $env:LAB_WEB | ARTEX $env:LAB_ARTEX | Stop with ./docker/mcp/local.ps1 -Slot $Slot -Action Down"
    }
    $passed = $true
} finally {
    # Attempt each cleanup independently and preserve any original test failure.
    $cleanupErrors = @()
    try {
        $retained = $passed -and $KeepRunning
        if ($started -and !$retained) {
            try { Invoke-LabCommand docker ($compose + @('down','--volumes')) }
            catch { $cleanupErrors += 'compose' }
        }
        if ($built -and !$retained) {
            try { Invoke-LabCommand docker @('image','rm',"${project}:lab") }
            catch { $cleanupErrors += 'image' }
        }
        foreach ($name in $vars) { [Environment]::SetEnvironmentVariable($name, $previous[$name]) }
        if ($lock) {
            if (!$passed -and $run.step -eq 'retain') {
                if ($createdCredential) { [IO.File]::Delete($credential) }
                if ($createdState) { [IO.File]::Delete($state) }
            }
            try {
                if (Test-Path -LiteralPath $stage) {
                    $target = (Resolve-Path -LiteralPath $stage).Path
                    $expected = Join-Path (Join-Path $root 'output') $project
                    if ($target -ne $expected -or (Get-Item -LiteralPath $target).LinkType) { throw 'Unexpected lab directory' }
                    Remove-Item -Recurse -Force -LiteralPath $target
                }
            } catch { $cleanupErrors += 'stage' }
            # Whitelist status and hashes only. Never persist command lines, environment or exception text.
            $run.steps[$run.step] = if ($passed) { 'passed' } else { 'failed' }
            $run.steps.cleanup = if ($cleanupErrors.Count) { 'failed' } elseif ($retained) { 'deferred' } else { 'passed' }
            $run.status = if ($passed -and !$cleanupErrors.Count) { 'passed' } else { 'failed' }
            $run.finishedUtc = [datetime]::UtcNow.ToString('o')
            $archiveError = $null
            if ($run.status -eq 'passed') {
                try { Save-LabReports }
                catch {
                    $archiveError = $_
                    $run.Remove('reportPath')
                    $run.steps.archive = 'failed'
                    $run.status = 'failed'
                }
            }
            $run | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $summary -Encoding utf8
            $run | ConvertTo-Json -Depth 4 -Compress | Add-Content -LiteralPath (Join-Path $output 'lab-history.jsonl') -Encoding utf8
            if ($archiveError) { throw $archiveError }
            if ($cleanupErrors.Count) {
                $message = "Lab cleanup incomplete for $project ($($cleanupErrors -join ', '))"
                if ($passed) { throw $message }
                Write-Warning $message
            }
        }
    } finally {
        if ($lock) { $lock.Dispose() }
        Pop-Location
    }
}
