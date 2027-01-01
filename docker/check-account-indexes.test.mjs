import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import test from 'node:test'

// These databases exist only inside an offline test container. No URI, credentials
// or volumes from a developer's environment are passed to mongosh.
const seed = `
  for (const name of ['clean', 'duplicate']) {
    const fixture = db.getSiblingDB(name)
    fixture.user.insertMany([
      { username: 'private-a', role: 'superadmin' },
      { username: 'private-b', role: 'admin' },
      { username: 'private-c', role: 'admin' }
    ])
    fixture.role.insertOne({ name: 'private-role' })
    fixture.role.createIndex({ name: 1 })
    const slot = { user_id: 'private-id', session_version: 1, quota_slot: 1, status: 'enable' }
    fixture.user_tokens.insertMany([
      { ...slot, token_hash: 'private-d' },
      { ...slot, token_hash: 'private-e', session_version: 2 },
      { ...slot, token_hash: 'private-f', status: 'disable' },
      { token_hash: 'private-g', status: 'enable' },
      { token_hash: 'private-h', status: 'enable' }
    ])
    if (name === 'duplicate') {
      fixture.user.insertMany([{ username: 'private-a', role: 'superadmin' }, { username: 'private-b' }])
      fixture.role.insertOne({ name: 'private-role' })
      fixture.user_tokens.insertMany([
        { ...slot, token_hash: 'private-d' },
        { user_id: 'private-id', quota_slot: 1, status: 'enable' },
        { ...slot, session_version: null, token_hash: null }
      ])
    }
  }
`

const snapshot = `
  for (const name of ['empty', 'clean', 'duplicate']) {
    const fixture = db.getSiblingDB(name)
    const indexes = fixture.getCollectionNames().sort().map(c => fixture.getCollection(c).getIndexes())
    print(EJSON.stringify([fixture.runCommand({ dbHash: 1 }).md5, indexes]))
  }
`

test('the upgrade check reports duplicate groups privately and preserves data and indexes', () => {
  const script = readFileSync(new URL('check-account-indexes.js', import.meta.url), 'utf8')
  const run = `
    cat >/tmp/check.js
    mongod --fork --bind_ip 127.0.0.1 --logpath /tmp/mongod.log >/dev/null
    mongosh --norc --quiet --eval "$1" >/dev/null
    before=$(mongosh --norc --quiet --eval "$2")
    for name in empty clean duplicate; do
      code=0
      echo "BEGIN $name"
      mongosh "$name" --norc --quiet --file /tmp/check.js || code=$?
      echo "END $name $code"
    done
    after=$(mongosh --norc --quiet --eval "$2")
    test -n "$before" && test "$before" = "$after"
  `
  const result = spawnSync('docker', [
    'run', '--rm', '--network', 'none', '-i', '--tmpfs', '/data/db:rw,size=512m',
    '--tmpfs', '/data/configdb:rw,size=32m', '--entrypoint', 'sh', 'mongo:6',
    '-eu', '-c', run, 'check', seed, snapshot,
  ], { input: script, encoding: 'utf8', timeout: 120_000 })
  assert.ifError(result.error)
  assert.equal(result.status, 0, result.stderr || 'Check the fixture snapshots')
  assert.doesNotMatch(result.stdout + result.stderr, /private-/)
  assert.match(result.stdout, /END empty 2/)
  assert.match(result.stdout, /END clean 0/)
  assert.match(result.stdout, /END duplicate 1/)
  assert.equal(result.stdout.match(/: 0 duplicate groups/g)?.length, 5)
  assert.match(result.stdout, /user\.username: 2 duplicate groups/)
  assert.match(result.stdout, /user\.role \(superadmin\): 1 duplicate group/)
  assert.match(result.stdout, /role\.name: 1 duplicate group/)
  assert.match(result.stdout, /user_tokens\.token_hash: 2 duplicate groups/)
  assert.match(result.stdout, /user_tokens\.active_token_slot: 2 duplicate groups/)
})
