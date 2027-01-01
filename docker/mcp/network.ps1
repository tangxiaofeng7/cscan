# Inspect network membership only. Full container metadata includes credentials.
function Assert-LabNamespaces([string]$Project) {
    $holder = "${Project}-offline-1"
    $web = "${Project}-web-1"
    $shared = @('artex','cscan-api','mongodb','postgres','redis') | ForEach-Object { "${Project}-$_-1" }
    $targets = @($holder, $web) + $shared
    $lines = @(docker inspect --type container --format '{{.Name}} {{.Id}} {{.HostConfig.NetworkMode}}' @targets)
    if ($LASTEXITCODE -ne 0 -or $lines.Count -ne $targets.Count) { throw 'Cannot inspect lab network modes' }
    $modes = @{}
    foreach ($line in $lines) {
        if ($line -cnotmatch '^/(\S+) ([a-f0-9]{64}) (\S+)$' -or $Matches[1] -cnotin $targets) {
            throw 'Unexpected lab container identity'
        }
        $modes[$Matches[1]] = $Matches[3]
        if ($Matches[1] -ceq $holder) { $holderId = $Matches[2] }
    }
    if ($modes[$holder] -cne 'none' -or $modes[$web] -cne "${Project}_ui") {
        throw 'UI bridge and offline namespace are not isolated'
    }
    foreach ($name in $shared) {
        if ($modes[$name] -cnotin @("container:$holderId","container:$holder")) {
            throw "Unexpected network namespace for $name"
        }
    }
    $interfaces = @(docker exec $holder ip -o link show up)
    if ($LASTEXITCODE -ne 0 -or $interfaces.Count -ne 1 -or $interfaces[0] -cnotmatch '^\d+: lo: <LOOPBACK,') {
        throw 'Loopback must be the only active backend interface'
    }
}

function Assert-LabBridge([string]$Project) {
    if ($Project -cnotmatch '\Acscan-mcp-[a-f0-9]{12}\z') { throw 'Invalid lab project' }
    $services = 'artex','cscan-api','mongodb','postgres','redis','web'
    $targets = @($services | ForEach-Object { "${Project}-$_-1" })
    $backend = "${Project}_backend"
    $ui = "${Project}_ui"
    $web = "${Project}-web-1"

    # Match both network inventories to the actual container IDs, including the UI's sole member.
    $format = '{{.Name}}|{{.Driver}}|{{.Internal}}|{{json .Options}}|{{json .Containers}}'
    $networks = @(docker network inspect --format $format $backend $ui)
    if ($LASTEXITCODE -or $networks.Count -ne 2) { throw 'Cannot inspect both lab networks' }
    $members = @{}
    foreach ($line in $networks) {
        $name,$driver,$internal,$optionsJson,$membersJson = $line -split '\|',5
        if ($name -cnotin @($backend,$ui) -or $driver -cne 'bridge') { throw 'Unexpected lab bridge' }
        if ($name -ceq $backend) {
            $options = $optionsJson | ConvertFrom-Json -AsHashtable
            if ($internal -cne 'true' -or $options['com.docker.network.bridge.gateway_mode_ipv4'] -cne 'isolated') {
                throw 'Backend must be an internal bridge with isolated IPv4 gateway mode'
            }
        }
        $members[$name] = $membersJson | ConvertFrom-Json -AsHashtable
    }
    if ($members[$backend].Count -ne $targets.Count -or $members[$ui].Count -ne 1) {
        throw 'Unexpected bridge membership'
    }

    $format = '{{.Name}}|{{.Id}}|{{.State.Running}}|{{.HostConfig.NetworkMode}}|{{.NetworkSettings.SandboxID}}|{{json .NetworkSettings.Networks}}|{{json .NetworkSettings.Ports}}'
    $containers = @(docker inspect --type container --format $format @targets)
    if ($LASTEXITCODE -or $containers.Count -ne $targets.Count) { throw 'Cannot inspect all lab containers' }
    $addresses = @{}
    $sandboxes = @{}
    $published = @{}
    foreach ($line in $containers) {
        $path,$id,$running,$mode,$sandbox,$attachedJson,$portsJson = $line -split '\|',7
        $name = $path.TrimStart('/')
        if ($name -cnotin $targets -or $running -cne 'true' -or $addresses.ContainsKey($name) -or
            $sandbox -cnotmatch '\A[a-f0-9]{64}\z' -or $sandboxes.ContainsKey($sandbox)) {
            throw 'Expected six running containers with independent network namespaces'
        }
        $sandboxes[$sandbox] = $true
        $expected = @($backend)
        if ($name -ceq $web) { $expected += $ui }
        $attached = $attachedJson | ConvertFrom-Json -AsHashtable
        if ($attached.Count -ne $expected.Count -or $mode -cnotin $expected) { throw "Unexpected network mode for $name" }
        foreach ($network in $expected) {
            $member = $members[$network][$id]
            $endpoint = $attached[$network]
            if (!$endpoint -or $member.Name -cne $name -or $member.EndpointID -cne $endpoint.EndpointID -or
                ($member.IPv4Address -split '/')[0] -cne $endpoint.IPAddress) {
                throw "Network endpoint mismatch for $name"
            }
        }
        $ip = [Net.IPAddress]::Parse($attached[$backend].IPAddress)
        if ($ip.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or [Net.IPAddress]::IsLoopback($ip) -or
            $ip.Equals([Net.IPAddress]::Any) -or $addresses.ContainsValue($ip.ToString())) {
            throw 'Expected distinct backend IPv4 addresses'
        }
        $addresses[$name] = $ip.ToString()

        # Docker also lists exposed but unpublished ports, with null bindings.
        $bindings = $portsJson | ConvertFrom-Json -AsHashtable
        foreach ($port in $bindings.Keys) {
            $entries = $bindings[$port]
            if (!$entries) { continue }
            $hostPort = [int]$entries[0].HostPort
            if ($name -cne $web -or $port -cnotin @('80/tcp','8080/tcp') -or $entries.Count -ne 1 -or
                $entries[0].HostIp -cne '127.0.0.1' -or $hostPort -lt 1 -or $hostPort -gt 65535) {
                throw "Unexpected published port on $name"
            }
            $published[$port] = $hostPort
        }
    }
    if ($published.Count -ne 2 -or $published['80/tcp'] -eq $published['8080/tcp']) {
        throw 'Expected two distinct loopback-only UI ports'
    }

    $api = "${Project}-cscan-api-1"
    $art = "${Project}-artex-1"
    foreach ($name in $api,$art) {
        $links = @(docker exec $name ip -o link show up)
        if ($LASTEXITCODE -or !($links -cmatch '^\d+:\s+(?!lo:)\S+:\s+<[^>]*\bUP\b')) {
            throw "Missing active non-loopback interface on $name"
        }
        foreach ($family in '-4','-6') {
            $routes = @(docker exec $name ip $family route show)
            if ($LASTEXITCODE -or ($routes -cmatch '(?:^|\s)(?:default|0\.0\.0\.0/0|::/0)(?:\s|$)')) {
                throw "Cannot verify absence of a default route on $name"
            }
        }
    }
    return [ordered]@{
        services = $services; backendNetwork = 'internal-bridge'; driver = 'bridge'; internal = $true
        gatewayModeIPv4 = 'isolated'; distinctNamespaces = $sandboxes.Count; distinctIPv4 = $addresses.Count
        cscanIP = $addresses[$api]; artexIP = $addresses[$art]; defaultRoutes = 0
        uiLoopbackOnly = $true; publishedPorts = $published.Count
    }
}
