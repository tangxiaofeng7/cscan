# Run from the repository root. No exposed port, application database or external route.
$ErrorActionPreference = 'Stop'
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
$env:GOPROXY = 'off'
$env:GOTOOLCHAIN = 'local'
$env:GOFLAGS = '-mod=readonly'
$binary = Join-Path ([IO.Path]::GetTempPath()) ("cscan-inventory-" + [guid]::NewGuid().ToString('N') + ".test")
try {
    go test -c -o $binary ./api/internal/mcpbridge
    if ($LASTEXITCODE) { throw 'Build failed' }
    $id = docker run -d --rm --pull never --network none --tmpfs /data/db --tmpfs /data/configdb mongo:6
    if ($LASTEXITCODE -or $id -notmatch '^[a-f0-9]{64}$') { throw 'Cannot create disposable MongoDB' }
    try {
        $mode = docker inspect --format '{{.HostConfig.NetworkMode}}' $id
        if ($LASTEXITCODE -or $mode -ne 'none') { throw 'Missing network isolation' }
        docker cp $binary "${id}:/tmp/inventory.test"
        if ($LASTEXITCODE) { throw 'Cannot copy test binary' }
        docker exec $id chmod 700 /tmp/inventory.test
        if ($LASTEXITCODE) { throw 'Cannot set test file permissions' }
        $result = docker exec -e CSCAN_TEST_MONGO_PORT=27017 -e CSCAN_TEST_REQUIRE_ISOLATION=1 $id /tmp/inventory.test '-test.v' '-test.run=^TestRegisteredInventoryObservationsMongo$' '-test.count=3'
        $exitCode = $LASTEXITCODE
        $result
        if ($exitCode -or @($result -match '^--- PASS: TestRegisteredInventoryObservationsMongo ').Count -ne 3) {
            throw 'Three isolated catalog runs must pass'
        }
    } finally {
        docker stop --timeout 8 $id
        if ($LASTEXITCODE) { throw 'Failed to stop disposable MongoDB' }
    }
} finally {
    if (Test-Path -LiteralPath $binary -PathType Leaf) { Remove-Item -LiteralPath $binary }
}
