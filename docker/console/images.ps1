# Inspect only image identity and isolation metadata. Never read container environments.
function Get-VerifiedConsoleContainers {
    param([string[]]$ComposeArgs, [string]$Revision, [string]$ConsoleImage, [string]$EdgeImage)
    if ($Revision -cnotmatch '^[0-9a-f]{40}$') { throw 'Invalid console revision' }
    $images = @{console=$ConsoleImage; edge=$EdgeImage}
    $containers = @{}
    foreach ($service in 'console','edge') {
        $expected = $images[$service]
        if ($expected -cnotmatch '^sha256:[0-9a-f]{64}$') {
            throw "Missing $service image ID. Redeploy this revision before checking."
        }
        $containerId = docker @ComposeArgs ps -q $service
        if ($containerId -isnot [string] -or $containerId -cnotmatch '^[0-9a-f]{12,64}$') {
            throw "Expected one running $service container"
        }
        $actual = docker inspect --type container --format '{{.Image}}' $containerId
        if ($actual -cne $expected) { throw "Unexpected $service image" }
        $label = docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' $actual
        if ($label -cne $Revision) { throw "Unexpected $service image revision" }
        $containers[$service] = $containerId
    }
    # Depending on the engine version tmpfs can be reported separately from Mounts.
    $format = '{{.Config.User}}|{{.HostConfig.ReadonlyRootfs}}|{{range .Mounts}}{{.Type}}:{{.Destination}}|{{end}}'
    $edge = docker inspect --type container --format $format $containers.edge
    if ($edge -cnotin @('101:101|true|', '101:101|true|tmpfs:/tmp|')) {
        throw 'Expected a non-root, read-only edge without host or volume mounts'
    }
    return $containers
}
