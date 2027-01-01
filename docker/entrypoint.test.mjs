import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import test from 'node:test'

// Feed just the current script to the API runtime image. Never mount a host data volume.
const read = name => readFileSync(new URL(name, import.meta.url), 'utf8').replaceAll('\r\n', '\n')
const runtime = read('Dockerfile.api').match(/^FROM (alpine:[\w.-]+)$/m)?.[1]

test('the API entrypoint shares a private key across concurrent starts and preserves invalid files', () => {
  assert.ok(runtime, 'Check the runtime stage of Dockerfile.api')
  const checks = String.raw`
    set -eu
    cat > /tmp/start.sh
    start() { sh /tmp/start.sh "$@"; }
    mkdir /app
    cd /app
    for i in 1 2 3 4 5 6 7 8; do
      start sh -ec '
        printf "%s" "$CSCAN_JWT_SECRET" | grep -Eq "^[a-zA-Z0-9]{32,64}$"
        test "$(cat data/.jwt_secret)" = "$CSCAN_JWT_SECRET"
        touch "pass-$1"
      ' _ "$i" >"/tmp/log-$i" 2>&1 &
    done
    wait
    test "$(ls pass-* | wc -l)" -eq 8
    test "$(ls -A data | wc -l)" -eq 1
    test "$(stat -c %a data/.jwt_secret)" = 600
    secret=$(cat data/.jwt_secret)
    start sh -c 'test "$(cat data/.jwt_secret)" = "$CSCAN_JWT_SECRET"' >/tmp/log-restart 2>&1
    test "$(cat data/.jwt_secret)" = "$secret"
    if grep -Fq -- "$secret" /tmp/log-*; then exit 1; fi
    echo 'Concurrent initialization, restart and redaction passed'

    chmod 644 data/.jwt_secret
    export CSCAN_JWT_SECRET='-n backslash\and+symbols#=$'
    start true >/tmp/log-override 2>&1
    test "$(cat data/.jwt_secret)" = "$CSCAN_JWT_SECRET"
    test "$(stat -c %a data/.jwt_secret)" = 600
    if grep -Fq -- "$CSCAN_JWT_SECRET" /tmp/log-override; then exit 1; fi
    unset CSCAN_JWT_SECRET
    echo 'Explicit override and private file mode passed'

    : >data/.jwt_secret
    if start true >/tmp/empty 2>&1; then exit 1; fi
    test ! -s data/.jwt_secret
    grep -q 'JWT secret file is empty' /tmp/empty
    mv data/.jwt_secret empty
    ln -s /app/missing data/.jwt_secret
    if start true >/tmp/link 2>&1; then exit 1; fi
    test ! -e /app/missing
    if CSCAN_JWT_SECRET=temporary start true >/tmp/override 2>&1; then exit 1; fi
    grep -q 'must be a regular file' /tmp/override
    test -L data/.jwt_secret
    test ! -e /app/missing
    echo 'Empty files and dangling links preserved'
  `
  const result = spawnSync('docker', ['run', '--rm', '--network', 'none', '-i', runtime, 'sh', '-c', checks], {
    input: read('entrypoint.sh'), encoding: 'utf8', timeout: 90_000,
  })
  assert.ifError(result.error)
  assert.equal(result.status, 0, result.stdout + result.stderr)
})
