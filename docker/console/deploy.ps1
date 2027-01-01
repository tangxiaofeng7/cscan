#Requires -Version 7.4
# Local Docker Desktop only. Build the committed tree without packaging any workspace secrets.
param([ValidateRange(1024,65535)][int]$Port = 17859,[switch]$Validation)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
if (!$IsWindows) { throw 'Requires PowerShell on Windows with Docker Desktop.' }
. (Join-Path $PSScriptRoot 'images.ps1')
. (Join-Path $PSScriptRoot 'node.ps1')
$node = Get-ConsoleNode
$npmCli = Get-ConsoleNpmCli $node.Path
$npmVersion = & $node.Path $npmCli --version
$root = (Resolve-Path "$PSScriptRoot/../..").Path
$project = if ($Validation) { 'cscan-console-validation' } else { 'cscan-console-local' }
if ($Validation -and !$PSBoundParameters.ContainsKey('Port')) { $Port = 17860 }
$dir = Join-Path $root "output/$project"
$compose = Join-Path $PSScriptRoot 'compose.yaml'
$before = @{}
foreach ($key in 'GOPROXY','GOARCH','GOOS','CGO_ENABLED','CONSOLE_PORT','CONSOLE_TAG','APP_VERSION','VITE_LOCAL_CONSOLE') {
    $before[$key] = [Environment]::GetEnvironmentVariable($key,'Process')
}
Push-Location $root
try {
    $endpoint = docker context inspect --format '{{(index .Endpoints "docker").Host}}'
    if ($env:DOCKER_HOST -or $endpoint -notlike 'npipe:*' -or (docker version --format '{{.Server.Os}}/{{.Server.Arch}}') -ne 'linux/amd64') {
        throw 'Expected local Docker Desktop with Linux amd64 containers'
    }
    $commit = git rev-parse --verify HEAD
    if ($commit -notmatch '^[0-9a-f]{40}$') {throw 'Missing Git revision'}
    git diff --exit-code --quiet HEAD -- docker/console api/cmd/localconsole
    git check-ignore --quiet -- "output/$project/private/login.json"
    $env:VITE_LOCAL_CONSOLE='1'
    $env:CONSOLE_PORT = "$Port"
    $env:CONSOLE_TAG = $commit.Substring(0,12)
    $env:GOPROXY = 'off'
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $release = Join-Path $dir ("versions/" + $env:CONSOLE_TAG + '-' + [guid]::NewGuid().ToString('N').Substring(0,8))
    $source = Join-Path $release 'src'
    $context = Join-Path $release 'image'
    $edgeContext = Join-Path $release 'edge'
    New-Item -ItemType Directory -Path $source,$context,$edgeContext | Out-Null
    git archive --format=tar "--output=$release/source.tar" $commit
    tar -xf "$release/source.tar" -C $source
    # A single archived configuration file replaces the Windows bind mount.
    # Keep the edge build context separate from the UI, source and private directory.
    Copy-Item -LiteralPath "$source/docker/console/edge.conf" -Destination "$edgeContext/edge.conf"
    $env:APP_VERSION = (Get-Content "$source/VERSION" -Raw).Trim()
    $originalPath = $env:Path
    Push-Location "$source/web"
    try {
        $env:Path = "$(Split-Path -Parent $node.Path);$originalPath"
        & $node.Path $npmCli ci --offline --engine-strict --no-fund --no-audit > "$release/install.log"
        & $node.Path $npmCli run build -- --outDir "$context/web" > "$release/build.log"
    } finally {
        $env:Path = $originalPath
        Pop-Location
    }
    $null = docker image inspect nginx:alpine --format '{{.Id}}'
    docker build --network=none --pull=false --build-arg "COMMIT=$commit" -t "cscan-local-edge:$env:CONSOLE_TAG" -f "$source/docker/console/edge.Dockerfile" $edgeContext
    $edgeImageId = docker image inspect "cscan-local-edge:$env:CONSOLE_TAG" --format '{{.Id}}'
    Push-Location $source
    try {
        go build -mod=readonly -tags localconsole -buildvcs=false -trimpath -ldflags "-s -w -X main.revision=$commit" -o "$context/console" ./api/cmd/localconsole
    } finally { Pop-Location }
    docker build --network=none --pull=false --build-arg "COMMIT=$commit" -t "cscan-local-console:$env:CONSOLE_TAG" -f "$source/docker/console/Dockerfile" $context
    $imageId = docker image inspect "cscan-local-console:$env:CONSOLE_TAG" --format '{{.Id}}'
    $private = Join-Path $dir 'private'
    $login = Join-Path $private 'login.json'
    if (!(Test-Path -LiteralPath $private)) {
        New-Item -ItemType Directory -Path $private | Out-Null
        $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User
        $acl = Get-Acl -LiteralPath $private
        $acl.SetAccessRuleProtection($true,$false)
        $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($sid,'FullControl','ContainerInherit, ObjectInherit','None','Allow'))
        Set-Acl -LiteralPath $private -AclObject $acl
    }
    if (!(Test-Path -LiteralPath $login)) {
        $volume = docker volume ls --filter ('name=^'+$project+'_data$') --format '{{.Name}}'
        if ($volume) {throw 'Existing console volume has no matching login file. Restore its original credentials.'}
        $accounts = @{}
        foreach ($name in 'admin','viewer') {
            $accounts[$name] = @{username="local-$name";password=[Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(18))}
        }
        $accounts | ConvertTo-Json | Set-Content -LiteralPath $login -Encoding utf8NoBOM
    }
    $dc = @('compose','--project-name',$project,'-f',$compose)
    docker @dc up -d --wait --wait-timeout 75 db cache
    Get-Content -LiteralPath $login -Raw | docker @dc run --rm --no-deps -T console seed
    docker @dc up -d --wait --wait-timeout 75 console edge
    $null = Get-VerifiedConsoleContainers -ComposeArgs $dc -Revision $commit -ConsoleImage $imageId -EdgeImage $edgeImageId
    $url = "http://127.0.0.1:$Port"
    # During replacement the edge may still have the previous container's DNS entry.
    $health = $null
    for ($attempt=1; $attempt -le 15; $attempt++) {
        try {
            $health = Invoke-RestMethod -NoProxy -Uri "$url/healthz" -TimeoutSec 4 -MaximumRedirection 0
            if ($health.ok -and $health.revision -eq $commit) {break}
        } catch { if ($attempt -eq 15) {throw} }
        Start-Sleep -Seconds 1
    }
    if (!$health.ok -or $health.mode -ne 'local-console' -or $health.revision -ne $commit) {throw 'Unexpected release health response'}
    if (!$Validation) {
        docker image tag $imageId cscan-local-console:current
        docker image tag $edgeImageId cscan-local-edge:current
    }
    [ordered]@{ url=$url; revision=$commit; image=$imageId; edgeImage=$edgeImageId; version=$env:APP_VERSION; mode=$health.mode; buildNode=$node.Version; buildNpm=$npmVersion; deployed=(Get-Date -Format o) } |
        ConvertTo-Json | Set-Content -LiteralPath "$dir/deployment.json" -Encoding utf8NoBOM
    Write-Host "Local console $commit ready at $url. Credentials in $login"
} finally {
    foreach ($key in $before.Keys) { [Environment]::SetEnvironmentVariable($key,$before[$key],'Process') }
    Pop-Location
}
