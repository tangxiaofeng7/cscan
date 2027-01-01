#requires -Version 7
# Dot-source from verify.ps1. Only this function owns the disposable summary project.
function Invoke-DefaultSummary {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][ValidateScript({ $_ -cmatch '\Acscan-mcp-[a-f0-9]{12}\z' })][string]$Project,
        [switch]$Dedicated
    )
    $ErrorActionPreference = 'Stop'
    $child = "${Project}-summary"
    $network = if ($Dedicated) { "${child}-routed" } else { 'bridge' }
    $api = "${child}-cscan-api-1"
    $web = "${child}-web-1"
    $compose = @('compose','--project-name',$child,'--file',(Join-Path $PSScriptRoot 'default-summary.yaml'))
    $list = @('ps','-aq','--filter',"label=com.docker.compose.project=$child")

    function Invoke-SummaryDocker([string[]]$Arguments) {
        $lines = @(& docker @Arguments 2>$null)
        if ($LASTEXITCODE -ne 0) { throw "Default summary Docker $($Arguments[0]) failed (exit $LASTEXITCODE)" }
        $lines
    }

    function Assert-SummaryBridge([string[]]$Expected = @()) {
        $format = '{{.Name}}|{{.Driver}}|{{.Internal}}|{{range .Containers}}{{.Name}} {{end}}'
        $details = Invoke-SummaryDocker @('network','inspect','--format',$format,$network)
        if ($details -cnotmatch ('\A' + [regex]::Escape($network) + '\|bridge\|false\|(.*)\z')) {
            throw 'Expected the selected bridge with a default route'
        }
        $members = @($Matches[1] -split '\s+' | Where-Object { $_ })
        if ($members.Count -ne $Expected.Count -or ($members | Where-Object { $_ -cnotin $Expected })) {
            throw 'Bridge membership mismatch. The summary check requires an otherwise empty bridge.'
        }
    }

    function Get-SummaryEndpoint([string]$Name) {
        $format = '{{.HostConfig.NetworkMode}}|{{len .NetworkSettings.Networks}}|{{range .NetworkSettings.Networks}}{{.IPAddress}}|{{.Gateway}}{{end}}|{{json .NetworkSettings.Ports}}'
        $line = Invoke-SummaryDocker @('inspect','--type','container','--format',$format,$Name)
        $mode,$count,$address,$gateway,$portsJson = $line -split '\|',5
        if ($mode -cne $network -or $count -cne '1' -or $address -eq $gateway) { throw 'Unexpected summary network mode' }
        foreach ($value in $address,$gateway) {
            $ip = [Net.IPAddress]::Parse($value)
            if ($ip.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or $ip.ToString() -cne $value -or
                [Net.IPAddress]::IsLoopback($ip) -or $ip.Equals([Net.IPAddress]::Any)) { throw 'Expected a bridge IPv4 address' }
        }
        $routes = @(Invoke-SummaryDocker @('exec',$Name,'ip','-4','route','show'))
        if (!($routes -cmatch ('^default via ' + [regex]::Escape($gateway) + '\s+dev\s+'))) {
            throw 'Default IPv4 gateway is absent from the routing table'
        }
        $bindings = $portsJson | ConvertFrom-Json -AsHashtable
        $port = 0
        foreach ($key in $bindings.Keys) {
            $entries = $bindings[$key]
            if (!$entries) { continue }
            if ($Name -cne $web -or $key -cne '80/tcp' -or $entries.Count -ne 1 -or
                $entries[0].HostIp -cne '127.0.0.1') { throw 'Unexpected port in summary project' }
            $port = [int]$entries[0].HostPort
        }
        if ($Name -ceq $web -and ($port -lt 1 -or $port -gt 65535)) { throw 'Missing loopback UI binding' }
        return @{ address = $address; gateway = $gateway; port = $port }
    }

    function Assert-SummaryDatabases {
        # Inspect the local socket table without attempting any external connections.
        $tcp = @(Invoke-SummaryDocker @('exec',$api,'sh','-ec','cat /proc/net/tcp; if test -f /proc/net/tcp6; then cat /proc/net/tcp6; fi'))
        foreach ($port in 27017,6379) {
            $hex = '{0:X4}' -f $port
            $listen = @($tcp -cmatch ("^\s*\d+:\s+[0-9A-F]+:$hex\s+\S+\s+0A\s"))
            if ($listen.Count -ne 1 -or $listen[0] -cnotmatch ('^\s*\d+:\s+0100007F:' + $hex + '\s')) {
                throw 'Summary databases must listen exclusively on 127.0.0.1'
            }
        }
    }

    foreach ($name in 'LAB_JWT','LAB_WORKER','LAB_PASSWORD') {
        if (![Environment]::GetEnvironmentVariable($name)) { throw "Missing $name for default summary" }
    }
    $saved = @{}
    foreach ($name in 'SUMMARY_IMAGE','SUMMARY_WEB','SUMMARY_CONTAINER','SUMMARY_API_IP','SUMMARY_CLIENT_IP','SUMMARY_NETWORK') {
        $saved[$name] = [Environment]::GetEnvironmentVariable($name)
    }
    $started = $false
    $createdNetwork = $null
    try {
        $env:SUMMARY_NETWORK = $network
        if ($Dedicated) {
            $createdNetwork = Invoke-SummaryDocker @('network','create','--driver','bridge',$network)
        }
        Assert-SummaryBridge
        if (Invoke-SummaryDocker $list) { throw 'Summary project is already in use' }
        $env:SUMMARY_IMAGE = "${Project}:lab"
        $env:SUMMARY_API_IP = '127.0.0.1'
        $started = $true
        $null = Invoke-SummaryDocker ($compose + @('up','-d','--wait','--wait-timeout','90','mongodb','redis'))
        Assert-SummaryBridge @($api)
        Assert-SummaryDatabases
        $server = Get-SummaryEndpoint $api
        $env:SUMMARY_API_IP = $server.address
        $null = Invoke-SummaryDocker @('exec',$api,'touch','/tmp/start-summary-api')
        $null = Invoke-SummaryDocker ($compose + @('up','-d','--no-deps','web'))
        Assert-SummaryBridge @($api,$web)
        $client = Get-SummaryEndpoint $web
        if ($client.address -eq $server.address -or $server.gateway -ne $client.gateway) {
            throw 'Expected two different addresses on the same default bridge'
        }
        $env:SUMMARY_CONTAINER = $web
        $env:SUMMARY_CLIENT_IP = $client.address
        $env:SUMMARY_WEB = "http://127.0.0.1:$($client.port)"

        $health = $null
        $deadline = [datetime]::UtcNow.AddSeconds(60)
        do {
            try {
                $health = Invoke-WebRequest "$env:SUMMARY_WEB/api/v1/health" -NoProxy -TimeoutSec 3 -MaximumRedirection 0
                if ($health.StatusCode -eq 200) { break }
            } catch { }
            Start-Sleep -Milliseconds 500
        } while ([datetime]::UtcNow -lt $deadline)
        if (!$health -or $health.StatusCode -ne 200) { throw 'Default summary API did not become ready' }
        $denied = Invoke-WebRequest "$env:SUMMARY_WEB/api/mcp" -Method Post -Body '{}' -ContentType 'application/json' `
            -NoProxy -TimeoutSec 5 -MaximumRedirection 0 -SkipHttpErrorCheck
        if ($denied.StatusCode -ne 403) { throw 'Default summary Web gateway must deny MCP' }

        Assert-SummaryBridge @($api,$web)
        # The browser needs the test password only. Restore the server keys before Compose cleanup.
        $keys = @{ LAB_JWT = $env:LAB_JWT; LAB_WORKER = $env:LAB_WORKER; LAB_PG = $env:LAB_PG }
        try {
            foreach ($key in $keys.Keys) { [Environment]::SetEnvironmentVariable($key, $null) }
            & node (Join-Path $PSScriptRoot '../../web/e2e/mcp-summary.mjs') 2>&1 | ForEach-Object {
                Write-Host (($_.ToString().Replace($env:LAB_PASSWORD,'[password]')) -replace 'cscan_(pat|mcp)_\S+', '[token]')
            }
            if ($LASTEXITCODE -ne 0) { throw "Default summary browser check failed (exit $LASTEXITCODE)" }
        } finally {
            foreach ($key in $keys.Keys) { [Environment]::SetEnvironmentVariable($key, $keys[$key]) }
        }
        Assert-SummaryBridge @($api,$web)
        Assert-SummaryDatabases
        $result = [ordered]@{
            project = $child; network = $network; driver = 'bridge'; web = $env:SUMMARY_WEB
            apiIP = $server.address; clientIP = $client.address; gateway = $server.gateway
            defaultRoute = $true; loopbackDatabases = $true; externalMCP = $denied.StatusCode
        }
    } finally {
        try {
            if ($started) {
                $null = Invoke-SummaryDocker ($compose + @('down','--volumes','--timeout','10'))
                if (Invoke-SummaryDocker $list) { throw 'Summary project cleanup incomplete' }
            }
        } finally {
            try {
                if ($createdNetwork) { $null = Invoke-SummaryDocker @('network','rm',$createdNetwork) }
            } finally {
                foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
            }
        }
    }
    $result.cleanup = 'passed'
    return $result
}
