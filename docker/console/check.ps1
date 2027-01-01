#Requires -Version 7.4
# Read a named local deployment and probe the real authentication boundary.
param([switch]$ExerciseEditors, [switch]$RestartConsole, [switch]$Validation, [switch]$Menus)
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
. (Join-Path $PSScriptRoot 'images.ps1')
. (Join-Path $PSScriptRoot 'node.ps1')
$root=(Resolve-Path "$PSScriptRoot/../..").Path
$project=if ($Validation) { 'cscan-console-validation' } else { 'cscan-console-local' }
$dir=Join-Path $root "output/$project"
if ($ExerciseEditors -and !$Validation) {throw 'Write tests are restricted to the disposable validation project'}
if ($ExerciseEditors -or $Menus) { $node=Get-ConsoleNode }
$deploy=Get-Content "$dir/deployment.json" -Raw | ConvertFrom-Json
$base=$deploy.url
if ($base -notmatch '^http://127\.0\.0\.1:([0-9]{4,5})$') {throw 'Expected a loopback deployment'}
$port=[int]$Matches[1]
$dc=@('compose','--project-name',$project,'-f',"$PSScriptRoot/compose.yaml")
$commit=git -C $root rev-parse HEAD
if ($deploy.revision -ne $commit) {throw 'Deploy current HEAD before verifying'}
function Test-LocalRelease {
    $containers=Get-VerifiedConsoleContainers -ComposeArgs $dc -Revision $commit -ConsoleImage $deploy.image -EdgeImage $deploy.edgeImage
    if ((docker port $containers.console) -or (docker port $containers.edge 8080/tcp) -ne "127.0.0.1:$port") {throw 'Wrong console or edge port'}
    foreach ($net in 'private','upstream') {
        if ((docker network inspect "${project}_$net" --format '{{.Internal}}') -ne 'true') {throw 'Network must be internal'}
    }
    foreach ($component in 'db','cache') {
        $other=docker @dc ps -q $component
        if (!$other -or (docker port $other)) {throw "Unexpected binding for $component"}
    }
    $health=Invoke-RestMethod -NoProxy -Uri "$base/healthz" -TimeoutSec 6 -MaximumRedirection 0
    if (!$health.ok -or $health.mode -ne 'local-console' -or $health.revision -ne $commit) {throw 'Unexpected local health response'}
}
function Invoke-LocalJson([string]$Path,[hashtable]$Body=@{},[string]$Token='',[int]$Status=200,[int]$Code=0) {
    $headers=@{}
    if ($Token) {$headers.Authorization="Bearer $Token"}
    $request=@{Uri="$base/api/v1/$Path";NoProxy=$true;Method='POST';ContentType='application/json';Headers=$headers;
        Body=($Body|ConvertTo-Json -Compress);TimeoutSec=12;SkipHttpErrorCheck=$true;MaximumRedirection=0}
    $response=Invoke-WebRequest @request
    if ($response.StatusCode -ne $Status -or ($response.Headers['Content-Type'] -join '') -notmatch '^application/json') {throw "Unexpected HTTP response for $Path"}
    $data=$response.Content | ConvertFrom-Json
    if ($data.code -ne $Code) {throw "Unexpected application code for $Path"}
    return $data
}
function Get-LocalSession($Account) {
    $res=Invoke-LocalJson login @{username=$Account.username;password=$Account.password}
    if (!$res.token -or $res.username -ne $Account.username) {throw 'Unexpected login response'}
    return $res.token
}
function Get-SettingsSnapshot($Token) {
    $branding=Invoke-LocalJson 'branding/config/get'
    $reg=Invoke-LocalJson 'registration/config/get' @{} $Token
    if (!$branding.revision -or !$reg.revision) {throw 'Missing settings revision'}
    return [ordered]@{branding=$branding;registration=$reg} | ConvertTo-Json -Depth 6 -Compress
}
Test-LocalRelease
$private=Join-Path $dir 'private/login.json'
$users=Get-Content -LiteralPath $private -Raw | ConvertFrom-Json
$admin=Get-LocalSession $users.admin
$viewer=Get-LocalSession $users.viewer
$before=Get-SettingsSnapshot $admin
$null=Invoke-LocalJson 'dashboard/summary' @{} $viewer
$protected='branding/config/save','registration/config/get','registration/config/save','user/profile/update','user/list','role/list','report/history','organization/list','asset/target/list','task/list','worker/list','mcp/config/get','proxy/config/get','user/scanConfig/get'
foreach ($path in $protected) {
    $null=Invoke-LocalJson $path @{} '' 401 401
    $null=Invoke-LocalJson $path @{} $viewer 403 403
}
if ((Get-SettingsSnapshot $admin) -cne $before) {throw 'Settings changed during access checks'}
foreach ($path in '/api/v1/unknown-local-check','/js/missing-check.js') {
    $reply=Invoke-WebRequest -NoProxy -Uri "$base$path" -SkipHttpErrorCheck -MaximumRedirection 0 -TimeoutSec 6
    if ($reply.StatusCode -ne 404) {throw 'Unexpected SPA fallback'}
}
$summary=[ordered]@{revision=$commit;image=$deploy.image;edgeImage=$deploy.edgeImage;mode='local-console';url=$base;anonymous401=$protected.Count;viewer403=$protected.Count;unchangedAfterDenial=$true;
    missing404=2;internalNetwork=$true;editorChecks=$false;restartChecked=$false}
if ($ExerciseEditors) {
    & $node.Path "$PSScriptRoot/verify.mjs" $base $private "$dir/browser"
    $report=Get-Content "$dir/browser/verify.json" -Raw | ConvertFrom-Json
    if (!$report.ok -or !$report.profileRestored -or $report.revision -ne $commit) {throw 'Browser did not verify this release'}
    $summary.editorChecks=$true
}
if ($RestartConsole) {
    $snapshot=Get-SettingsSnapshot $admin
    docker @dc restart --no-deps console
    $ready=$false
    for ($i=0;$i -lt 25;$i++) {
        Start-Sleep -Seconds 1
        try {Test-LocalRelease; $ready=$true; break} catch {if ($i -eq 24) {throw}}
    }
    if (!$ready) {throw 'Console restart incomplete'}
    $null=Invoke-LocalJson 'registration/config/get' @{} $admin 401 401
    $admin=Get-LocalSession $users.admin
    if ((Get-SettingsSnapshot $admin) -cne $snapshot) {throw 'Configuration changed across restart'}
    $summary.restartChecked=$true
}
if ($Menus) {
    & $node.Path "$PSScriptRoot/menus.mjs" $base $private "$dir/menus"
    $menuReport=Get-Content "$dir/menus/menus.json" -Raw | ConvertFrom-Json
    if (!$menuReport.ok -or $menuReport.revision -ne $commit) {throw 'Navigation did not verify this release'}
    $summary.menuChecks=$true
}
if ($ExerciseEditors -or $Menus) { $summary.browserNode=$node.Version }
$summary.verified=Get-Date -Format o
$summary | ConvertTo-Json | Set-Content "$dir/checks.json" -Encoding utf8NoBOM
$summary | ConvertTo-Json
