// 手动运行 node --test docker/deployment.test.mjs。只用本地镜像和临时存储，禁止拉取镜像。
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../', import.meta.url))
const read = file => readFileSync(new URL('../' + file, import.meta.url), 'utf8').replaceAll('\r', '')
const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^(CSCAN|COMPOSE)_/i.test(k)))
const values = {
  CSCAN_MONGO_ROOT_USERNAME: 'fixture', CSCAN_MONGO_ROOT_PASSWORD: 'fixture',
  CSCAN_MONGO_WORKER_PASSWORD: 'worker-only-fixture',
  CSCAN_REDIS_PASSWORD: 'test password with spaces', CSCAN_JWT_SECRET: 'test-only',
  CSCAN_WORKER_KEY: 'fixture', CSCAN_SERVER: 'http://127.0.0.1', CSCAN_KEY: 'fixture',
  CSCAN_MONGO_URI: 'mongodb://127.0.0.1', CSCAN_REDIS_ADDR: '127.0.0.1:6379'
}

function docker(args, extra = {}) {
  const result = spawnSync('docker', args, {
    cwd: root, env, windowsHide: true, encoding: 'utf8', timeout: 30000, ...extra
  })
  if (result.error) throw result.error
  return result
}

function compose(file, settings) {
  return docker(['compose', '--env-file', '.env.example', '-f', file, 'config', '--format', 'json'], {
    env: { ...env, ...settings }
  })
}

// 容器不挂载宿主目录，不映射端口。密钥、证书和日志只存在于测试进程和容器内。
function isolated(image, folders, script, options = []) {
  const mounts = folders.flatMap(dir => ['--tmpfs', dir + ':rw,nosuid,nodev,size=8m'])
  const result = docker([
    'run', '--rm', '--pull', 'never', '--read-only', '--network', 'none', ...mounts, ...options,
    '--entrypoint', '/bin/sh', '-i', image, '-s'
  ], { input: 'set -eu\n' + script + '\n' })
  assert.equal(result.status, 0, image + ' isolated test failed. ' + result.stderr.slice(-500))
  return result.stdout
}

const probe = ['wget', '-q', '-Y', 'off', '-t', '1', '-T', '5', '-O', '/dev/null', 'http://127.0.0.1:8888/health']
const nginxDirs = ['/tmp', '/var/run', '/var/cache/nginx', '/etc/nginx/conf.d']

test('Compose 拒绝缺失的必填项，独立 Worker 仍可不配置 Redis', () => {
  const required = {
    'docker-compose.yaml': [
      'CSCAN_MONGO_ROOT_USERNAME', 'CSCAN_MONGO_ROOT_PASSWORD', 'CSCAN_MONGO_WORKER_PASSWORD',
      'CSCAN_REDIS_PASSWORD', 'CSCAN_JWT_SECRET', 'CSCAN_WORKER_KEY'
    ],
    'docker-compose-worker.yaml': ['CSCAN_SERVER', 'CSCAN_KEY', 'CSCAN_MONGO_URI']
  }
  for (const [file, keys] of Object.entries(required)) {
    for (const key of keys) {
      const invalid = compose(file, { ...values, [key]: '' })
      assert.notEqual(invalid.status, 0)
      assert.ok(invalid.stderr.includes(key + ' must be set'), key)
    }
  }
  const standalone = compose('docker-compose-worker.yaml', {
    ...values, CSCAN_REDIS_ADDR: '', CSCAN_REDIS_PASSWORD: ''
  })
  assert.equal(standalone.status, 0)
})

test('Compose 探活要求 Redis 返回 PONG，健康检查命令不含密码', () => {
  for (const file of ['docker-compose.yaml', 'docker-compose.dev.yaml', 'docker/console/compose.yaml', 'docker/mcp/jobs.yaml']) {
    const result = compose(file, { ...values, LAB_PG: 'fixture' })
    assert.equal(result.status, 0, file)
    const { services } = JSON.parse(result.stdout)
    const redis = services.redis ?? services.cache
    assert.deepEqual(redis.healthcheck.test, ['CMD-SHELL', 'redis-cli -h 127.0.0.1 ping | grep -qx PONG'])
    if (file !== 'docker-compose.yaml') continue
    assert.ok(!JSON.stringify(redis.command).includes(values.CSCAN_REDIS_PASSWORD), 'Redis command contains a password')
    assert.ok(!JSON.stringify(redis.command).includes('--requirepass'), 'Redis must read requirepass from stdin')
    assert.equal(redis.environment.REDISCLI_AUTH, values.CSCAN_REDIS_PASSWORD)
    assert.ok(redis.volumes.some(v => v.source === 'cscan_redis_data' && v.target === '/data'))
    assert.deepEqual(services['cscan-api'].healthcheck.test, ['CMD', ...probe])
  }
})

test('Redis 启动参数保密，特殊字符认证、健康检查和重建后持久化', t => {
  // Use the exact unexpanded command from the production service, with a
  // private volume and no network or published ports. Never start the stack.
  const endpoint = docker(['context', 'inspect', '--format', '{{(index .Endpoints "docker").Host}}'])
  assert.ok(!env.DOCKER_HOST && /^(unix|npipe):\/\//.test(endpoint.stdout), 'A local Docker engine is required')
  const raw = docker(['compose', '--env-file', '.env.example', '-f', 'docker-compose.yaml',
    'config', '--no-interpolate', '--no-env-resolution', '--format', 'json'])
  assert.equal(raw.status, 0)
  const { command, environment, healthcheck } = JSON.parse(raw.stdout).services.redis
  const project = 'cscan-redis-test-' + randomUUID()
  const marker = randomUUID()
  const escapedMarker = [...Buffer.from(marker)].map(byte => '\\x' + byte.toString(16)).join('')
  const password = '  ' + marker + ' $VAR # " \' \\ \t 口令\n#end  '
  const fixture = JSON.stringify({
    services: { redis: {
      image: 'redis:7-alpine', pull_policy: 'never', network_mode: 'none', read_only: true,
      command, environment, volumes: ['store:/data'], healthcheck: { ...healthcheck, interval: '1s' }
    } },
    volumes: { store: {} }
  })
  const run = (...args) => docker(['compose', '--env-file', '.env.example', '-p', project, '-f', '-', ...args], {
    input: fixture, env: { ...env, CSCAN_REDIS_PASSWORD: password }, timeout: 60000
  })
  const checkEmpty = () => {
    for (const prefix of [['ps', '-a'], ['volume', 'ls'], ['network', 'ls']]) {
      const list = docker([...prefix, '-q', '--filter', 'label=com.docker.compose.project=' + project])
      assert.equal(list.status, 0)
      assert.equal(list.stdout.trim(), '', 'Expected no test resources for ' + project)
    }
  }
  checkEmpty()
  try {
    let firstId
    for (const phase of ['start', 'restart', 'recreate']) {
      if (phase === 'restart') assert.equal(run('restart', 'redis').status, 0)
      const up = run('up', '--no-build', '--pull', 'never', '--wait', '--wait-timeout', '25',
        ...(phase === 'recreate' ? ['--force-recreate'] : []))
      assert.equal(up.status, 0, 'Redis must become healthy')
      const id = run('ps', '-q', 'redis').stdout.trim()
      assert.match(id, /^[0-9a-f]{12,64}$/)
      if (phase === 'start') firstId = id
      else assert.equal(id === firstId, phase === 'restart')
      for (const args of [
        ['inspect', '--format', '{{json .Config.Cmd}} {{json .Args}} {{json .Config.Healthcheck.Test}}', id],
        ['exec', id, 'cat', '/proc/1/cmdline'], ['logs', id]
      ]) {
        const result = docker(args)
        assert.equal(result.status, 0)
        const text = result.stdout + result.stderr
        assert.ok(!text.includes(marker) && !text.replaceAll('\\\\', '\\').includes(escapedMarker), 'Redis exposed the password')
      }
      const uid = docker(['exec', id, 'cat', '/proc/1/status'])
      assert.match(uid.stdout, /^Uid:\s+[1-9]/m, 'Redis should run with reduced privileges')
      const cli = (...args) => {
        // Independently supply the original password through the environment.
        const result = docker(['exec', '-e', 'REDISCLI_AUTH', id, 'redis-cli', '--raw', ...args],
          { env: { ...env, REDISCLI_AUTH: password } })
        assert.equal(result.status, 0)
        return result.stdout.trim()
      }
      assert.equal(cli('ping'), 'PONG')
      assert.deepEqual(cli('config', 'get', 'appendonly').split(/\r?\n/), ['appendonly', 'yes'])
      const unauthenticated = docker(['exec', id, 'sh', '-c', 'unset REDISCLI_AUTH; redis-cli --raw ping'])
      assert.match(unauthenticated.stdout, /^NOAUTH\b/)
      if (phase === 'start') assert.equal(cli('set', 'fixture', 'retained'), 'OK')
      else assert.equal(cli('get', 'fixture'), 'retained')
      t.diagnostic(phase + ' passed health, command and log privacy, reduced UID, authentication and AOF checks')
    }
  } finally {
    assert.equal(run('down', '--volumes').status, 0, 'Failed to remove ' + project)
    checkEmpty()
    t.diagnostic('No project containers, volumes or networks remain')
  }
})

test('健康检查直接访问 IPv4 回环地址，忽略代理并拒绝 503', () => {
  const log = isolated('nginx:alpine', nginxDirs, `
cat > /etc/nginx/conf.d/default.conf <<'CONF'
server {
  listen 8888;
  access_log /dev/stdout combined;
  location = /health {
    if ($request_method != GET) { return 405; }
    if (-f /tmp/unavailable) { return 503; }
    return 200 "ready";
  }
}
CONF
nginx
export http_proxy=http://127.0.0.1:9
${probe.join(' ')}
touch /tmp/unavailable
if ${probe.join(' ')}; then exit 1; fi
nginx -s quit
`)
  assert.match(log, /GET \/health HTTP\/1\.[01]" 200 /)
  assert.match(log, /GET \/health HTTP\/1\.[01]" 503 /)
})

const entry = `cat >/tmp/entry.sh <<'ENTRY'
${read('docker/entrypoint.sh')}
ENTRY
`

test('JWT 密钥复用、轮换和并发首装，拒绝空文件、目录及符号链接', () => {
  isolated('nginx:alpine', ['/tmp', '/app/data'], entry + `
umask 022
cd /app/data
CSCAN_JWT_SECRET=initial sh /tmp/entry.sh true
test "$(stat -c %a .jwt_secret)" = 600
sh /tmp/entry.sh sh -ec 'test "$CSCAN_JWT_SECRET" = initial'
CSCAN_JWT_SECRET=rotated sh /tmp/entry.sh true
sh /tmp/entry.sh sh -ec 'test "$CSCAN_JWT_SECRET" = rotated'
mv .jwt_secret original
pids=
for n in 1 2 3 4 5 6 7 8; do
  sh /tmp/entry.sh sh -ec 'test "$CSCAN_JWT_SECRET" = "$(cat .jwt_secret)"' &
  pids="$pids $!"
done
for pid in $pids; do wait "$pid"; done
test "$(stat -c %a .jwt_secret)" = 600
test "$(wc -c < .jwt_secret)" -ge 32
test "$(find . -name '.jwt_secret.*' | wc -l)" = 0
: > .jwt_secret
if sh /tmp/entry.sh true; then exit 1; fi
mv .jwt_secret empty
mkdir .jwt_secret
if CSCAN_JWT_SECRET=unused sh /tmp/entry.sh true; then exit 1; fi
rmdir .jwt_secret
ln -s original .jwt_secret
if sh /tmp/entry.sh true; then exit 1; fi
if CSCAN_JWT_SECRET=unused sh /tmp/entry.sh true; then exit 1; fi
test -L .jwt_secret
test "$(cat original)" = rotated
`)
})

test('只读卷无法写入时警告，未提供可用密钥时拒绝启动', () => {
  isolated('nginx:alpine', ['/tmp'], entry + `
CSCAN_JWT_SECRET=example sh /tmp/entry.sh sh -ec 'test "$CSCAN_JWT_SECRET" = example' 2>/tmp/err
grep -q 'cannot persist' /tmp/err
if sh /tmp/entry.sh true; then exit 1; fi
`, ['--tmpfs', '/app/data:ro,nosuid,nodev,size=2m'])
})

test('仅空卷可生成证书，缺失一半或链接失效时保留已有文件', () => {
  const script = read('web/docker-entrypoint.sh').replace('exec nginx -g "daemon off;"', 'exit 0')
  isolated('mongo:6', ['/tmp', '/etc/nginx/ssl'], `
cat > /tmp/web.sh <<'SCRIPT'
${script}
SCRIPT
cd /etc/nginx/ssl
sh /tmp/web.sh >/tmp/first.log 2>&1
test "$(stat -c %a server.key)" = 600
openssl x509 -in server.crt -noout -checkend 86400
cp server.crt /tmp/cert
cp server.key /tmp/key
sh /tmp/web.sh
cmp server.crt /tmp/cert
cmp server.key /tmp/key
mv server.crt /tmp/oldcert
if sh /tmp/web.sh; then exit 1; fi
cmp server.key /tmp/key
test ! -e server.crt
mv server.key /tmp/oldkey
mv /tmp/oldcert server.crt
if sh /tmp/web.sh; then exit 1; fi
cmp server.crt /tmp/cert
test ! -e server.key
mv server.crt /tmp/oldcert
ln -s /tmp/absent server.crt
if sh /tmp/web.sh; then exit 1; fi
test ! -e /tmp/absent
`)
})

test('Nginx 端口映射、IPv6、访问日志脱敏', () => {
  const pair = isolated('mongo:6', ['/tmp'], `
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -keyout /tmp/key -out /tmp/cert -subj '/CN=localhost' >/dev/null 2>&1
cat /tmp/cert
echo '--split--'
cat /tmp/key
`).split('--split--\n')
  assert.equal(pair.length, 2)
  const logs = isolated('nginx:alpine', [...nginxDirs, '/etc/nginx/ssl'], `
cat > /etc/nginx/ssl/server.crt <<'CERT'
${pair[0].trim()}
CERT
cat > /etc/nginx/ssl/server.key <<'KEY'
${pair[1].trim()}
KEY
cat > /etc/nginx/conf.d/default.conf <<'CONF'
${read('web/nginx.conf')}
CONF
nginx -t
nginx
for host in 'localhost:3000' 'localhost' 'localhost:80' '[::1]:3000'; do
  printf 'GET /example?test=1 HTTP/1.1\\r\\nHost: %s\\r\\nUser-Agent: private-agent\\r\\nReferer: https://example.invalid/private-url\\r\\nConnection: close\\r\\n\\r\\n' "$host" | nc -w 2 127.0.0.1 80 | grep -i '^Location:'
done
nginx -s quit
`, ['--add-host', 'cscan-api:127.0.0.1']).split(/\r?\n/)
  const access = logs.filter(line => line.includes('GET /example'))
  assert.equal(access.length, 4)
  for (const line of access) assert.doesNotMatch(line, /test=1|private-/)
  assert.deepEqual(logs.filter(line => /^Location:/.test(line)), [
    'localhost:7777', 'localhost', 'localhost', '[::1]:7777'
  ].map(host => 'Location: https://' + host + '/example?test=1'))
})
