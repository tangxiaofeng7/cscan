// @vitest-environment node
import { readFileSync, readdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { load } from 'js-yaml'
import { describe, expect, it } from 'vitest'
import {
  actions, buildId, compatibleGo, imageBuilds, imageJobs, isNative, missingMinifier,
  mongoLimits, nginxVersion, unbufferedAPI, webBuild
} from '../../scripts/release-checks.mjs'

const root = resolve(import.meta.dirname, '../../..')
const read = path => readFileSync(resolve(root, path), 'utf8')
const yaml = path => load(read(path))
const release = yaml('.github/workflows/build-images.yml')
const checks = yaml('.github/workflows/regressions.yml')
const compose = yaml('docker-compose.yaml').services
const nginx = read('web/nginx.conf').replace(/#.*$/gm, '').replace(/\s+/g, ' ')
const builds = imageJobs(release)

function requiredComposeVariables(services) {
  const required = new Set()
  // Compose consumes each $$ as a literal dollar before considering the next token.
  for (const [, name] of JSON.stringify(services).matchAll(/\$\$|\$\{(\w+):\?/g)) {
    if (name) required.add(name)
  }
  return required
}

describe('release', () => {
  it('requires regression checks before all image jobs', () => {
    for (const event of ['pull_request', 'merge_group', 'workflow_call']) {
      expect(checks.on).toHaveProperty(event)
    }
    expect(checks.permissions).toEqual({ contents: 'read' })
    expect(release.jobs.regressions.uses).toBe('./.github/workflows/regressions.yml')
    expect(release.jobs.regressions.secrets).toBeUndefined()
    expect([release.jobs.prepare.needs].flat()).toContain('regressions')
    expect(builds).toHaveLength(Object.keys(compose).filter(name => name.startsWith('cscan-')).length)
    for (const job of builds) {
      expect([job.needs].flat()).toContain('prepare')
      expect(job.if).toBeUndefined()
    }
    expect(release.jobs.format.uses).toBe('./.github/workflows/go-format.yml')
    expect(release.jobs.prepare.needs).toContain('format')
    expect(checks.jobs.acceptance.uses).toBe('./.github/workflows/acceptance.yml')
    const required = ['contracts', 'windows', 'go', 'web', 'browser'].map(job => checks.jobs[job])
    for (const gate of [release.jobs.regressions, release.jobs.format, release.jobs.prepare, ...required]) {
      expect(gate.if).toBeUndefined()
      expect(gate['continue-on-error']).toBeFalsy()
      for (const step of gate.steps ?? []) {
        expect(step['continue-on-error']).toBeFalsy()
        if (step.run === 'python3 tools/check_regressions.py compare') {
          for (const event of ['push', 'pull_request', 'merge_group']) expect(step.if).toContain("'" + event + "'")
        } else {
          expect(step.if).toBeUndefined()
        }
      }
    }
  })

  it('runs static checks, regression suites and report validation', () => {
    const commands = job => job.steps.map(step => step.run ?? '').join('\n')
      .split('\n').map(line => line.trim()).filter(line => line && !line.startsWith('#'))
    const required = (job, patterns) => {
      const steps = commands(checks.jobs[job])
      for (const pattern of patterns) {
        expect(steps.some(step => pattern.test(step) && !/\|\||&&|;\s*true/.test(step)),
          `${job} must run ${pattern}`).toBe(true)
      }
    }
    required('contracts', [/^python3 tools\/check_docs\.py$/, /^python3 -m unittest discover -s tools /,
      /^python3 tools\/check_regressions\.py compare$/, /^python3 tools\/check_compose\.py all$/])
    required('go', [/^go vet \.\/api\/\.\.\./, /^go vet -tags localconsole,regressionhistory /, /^go test -race /,
      /^python3 tools\/check_regressions\.py go .*--packages .*--discovered /, /^npm run build /])
    required('web', [
      /^npm ci$/, /^npm run lint$/, /^npm run test:coverage .*--run\b/,
      /^python3 .*check_regressions\.py web .*--discovered .*--coverage /
    ])
    required('browser', [
      /npm run test:e2e .*--list/, /npm run test:e2e .*--reporter=list,json/,
      /^python3 .*check_regressions\.py e2e .*--discovered /
    ])
    const { scripts } = JSON.parse(read('web/package.json'))
    expect(scripts.lint).toMatch(/^eslint src .*--max-warnings 0(?: && |$)/)
    expect(scripts.test).toBe('vitest')
    expect(scripts['test:e2e']).toBe('playwright test')
    expect(scripts.build).toBe('vite build')
  })

  it('avoids QEMU on native runners', () => {
    expect(builds.length).toBeGreaterThan(0)
    for (const job of builds) {
      if (imageBuilds(job).every(isNative)) {
        expect(actions(job, 'docker/setup-qemu-action')).toHaveLength(0)
      }
    }
  })

  it('publishes native single-platform images without attestation manifests', () => {
    expect(builds.length).toBeGreaterThan(0)
    for (const job of builds) {
      for (const config of imageBuilds(job)) {
        if (isNative(config)) {
          expect(config.provenance).toBe(false)
        }
      }
    }
  })

  it('publishes the exact application image names consumed by Compose', () => {
    const tags = builds.flatMap(job => actions(job, 'docker/build-push-action'))
      .flatMap(step => step.with.tags.replaceAll(/\$\{\{\s*env\.REGISTRY\s*\}\}/g, release.env.REGISTRY).trim().split(/\s+/))
    for (const [name, service] of Object.entries(compose)) {
      if (name.startsWith('cscan-')) {
        expect(service.image).toBe(`${release.env.REGISTRY}/${name}:latest`)
        expect(tags).toContain(service.image)
      }
    }
  })

  it('invalidates web cache and injects the build ID before bundling', () => {
    const config = webBuild(builds)
    expect(config['no-cache']).toBe(true)
    expect(config['build-args']).toMatch(buildId)
    expect(config['build-args']).toMatch(/^VERSION=\$\{\{\s*needs\.prepare\.outputs\.version\s*\}\}$/m)
    const builder = read('web/Dockerfile').split(/^RUN npm run build\s*$/m)
    expect(builder).toHaveLength(2)
    expect(builder[0]).toMatch(/^ARG BUILD_TIME\s+ENV BUILD_TIME=\$BUILD_TIME$/m)
    expect(builder[0]).toMatch(/^ENV APP_VERSION=\$VERSION$/m)
    expect(builder[0]).toMatch(/^RUN npm ci$/m)
  })

  it('pins the nginx and Alpine versions', () => {
    expect(read('web/Dockerfile')).toMatch(nginxVersion)
  })

  it('declares the production minifier as a direct dependency', () => {
    expect(missingMinifier(read('web/vite.config.js'), JSON.parse(read('web/package.json')))).toBe(false)
  })

  it('uses Go builders compatible with the module', () => {
    for (const file of readdirSync(resolve(root, 'docker')).filter(f => f.startsWith('Dockerfile.'))) {
      expect(compatibleGo(read('go.mod'), read('docker/' + file)), file).toBe(true)
    }
  })
})

describe('deployment', () => {
  it.each([1, 2, 3, 4, 5, 6])('distinguishes Compose interpolation from escaped shell variables after %d dollars', count => {
    const services = {
      cache: {
        command: '$'.repeat(count) + '{SHELL_VAR:?required} ${HOST_VAR:?required} ${OPTIONAL:-}',
        environment: ['REDISCLI_AUTH=${HOST_VAR:?required}']
      }
    }
    const expected = count % 2 ? ['HOST_VAR', 'SHELL_VAR'] : ['HOST_VAR']
    expect(requiredComposeVariables(services)).toEqual(new Set(expected))
  })

  it('includes the default worker and waits for a healthy API', () => {
    const worker = compose['cscan-worker']
    expect(worker.profiles).toBeUndefined()
    expect(worker.depends_on['cscan-api'].condition).toBe('service_healthy')
    const api = compose['cscan-api']
    const { Port } = yaml('docker/cscan-api.yaml')
    expect(api.healthcheck.test.join(' ')).toContain(`http://127.0.0.1:${Port}/health`)
    expect(api.healthcheck.disable).not.toBe(true)
  })

  for (const file of readdirSync(root).filter(f => /^docker-compose.*\.ya?ml$/.test(f))) {
    it(`bounds log storage for every service in ${file}`, () => {
      const services = yaml(file).services
      expect(Object.keys(services).length).toBeGreaterThan(0)
      for (const [name, { logging }] of Object.entries(services)) {
        expect(['json-file', 'local'], name).toContain(logging?.driver)
        expect(String(logging.options['max-size']), name).toMatch(/^[1-9]\d*[kmg]?$/i)
        expect(String(logging.options['max-file']), name).toMatch(/^[1-9]\d*$/)
      }
    })
  }

  it('bounds MongoDB memory with an adjustable nonzero default', () => {
    expect(mongoLimits(compose.mongodb).memory).toBe(true)
    for (const mem_limit of [undefined, '0', '${CSCAN_MONGO_MEM_LIMIT}', '${CSCAN_MONGO_MEM_LIMIT:-0G}']) {
      expect(mongoLimits({ mem_limit }).memory).toBe(false)
    }
  })

  it('bounds every Worker deployment and lets it finish work before a restart', () => {
    const probe = yaml('docker-compose-worker.yaml').services['cscan-worker']
    for (const worker of [compose['cscan-worker'], probe]) {
      expect(worker.deploy.resources.limits.memory).toMatch(/^\$\{CSCAN_WORKER_MEM_LIMIT:-[1-9]\d*G\}$/)
      expect(worker.init).toBe(true)
      expect(worker.restart).toBe('unless-stopped')
      // Shutdown drains, interrupts and flushes for up to 80 seconds in total.
      expect(Number.parseInt(worker.stop_grace_period)).toBeGreaterThan(80)
    }
    const command = read('web/src/views/Worker.vue').match(/`docker run -d[\s\S]+?`/)[0]
    for (const option of ['--restart unless-stopped', '--init', '--stop-timeout 90', '--memory ', '--log-opt max-size=', ':/app/log ', 'CSCAN_NAME=']) {
      expect(command).toContain(option)
    }
  })

  it('gives MongoDB the required soft and hard file limits', () => {
    expect(mongoLimits(compose.mongodb).files).toBe(true)
    for (const nofile of [1024, { soft: 64000 }, { soft: 1024, hard: 64000 }, { soft: 90000, hard: 64000 }]) {
      expect(mongoLimits({ ulimits: { nofile } }).files).toBe(false)
    }
    expect(mongoLimits({ ulimits: { nofile: 65536 } }).files).toBe(true)
  })

  it('keeps database ports private and requires explicit production secrets', () => {
    const api = yaml('docker/cscan-api.yaml')
    expect(api.Auth.AccessSecret).toBe('')
    expect(api.Redis.Pass).toBe('')
    const mongo = new URL(api.Mongo.Uri)
    expect(mongo.username).toBe('')
    expect(mongo.password).toBe('')
    for (const name of ['redis', 'mongodb']) {
      expect(compose[name].ports ?? []).toEqual([])
      expect(compose[name].network_mode).not.toBe('host')
      for (const port of yaml('docker-compose.dev.yaml').services[name].ports) {
        expect(port).toMatch(/^127\.0\.0\.1:/)
      }
    }
    const required = requiredComposeVariables(compose)
    const example = new Set([...read('.env.example').matchAll(/^(\w+)=$/gm)].map(m => m[1]))
    // CSCAN_ALLOW_PLAINTEXT is the documented opt-in of the standalone probe compose, not of this file.
    expect(example).toEqual(new Set([...required, 'CSCAN_PROXY_KEY', 'CSCAN_MCP_PUBLIC_URL', 'CSCAN_AI_CONFIG_KEY', 'CSCAN_ALLOW_PLAINTEXT']))
    expect(compose['cscan-api'].environment).toContain('CSCAN_AI_CONFIG_KEY=${CSCAN_AI_CONFIG_KEY:-}')
    expect(required.has('CSCAN_AI_CONFIG_KEY')).toBe(false)
    for (const [service, config] of Object.entries(compose)) {
      if (service !== 'cscan-api') expect(JSON.stringify(config.environment ?? {})).not.toContain('CSCAN_AI_CONFIG_KEY')
    }
    expect(compose['cscan-api'].environment).toContain('CSCAN_MCP_PUBLIC_URL=${CSCAN_MCP_PUBLIC_URL:-}')
    expect(required.has('CSCAN_MCP_PUBLIC_URL')).toBe(false)
    for (const key of ['CSCAN_JWT_SECRET', 'CSCAN_MONGO_ROOT_PASSWORD', 'CSCAN_MONGO_WORKER_PASSWORD', 'CSCAN_REDIS_PASSWORD', 'CSCAN_WORKER_KEY']) {
      expect(required.has(key), key).toBe(true)
    }
    // The worker connects with its least-privilege account, never the database administrator.
    const workerMongo = compose['cscan-worker'].environment.find(line => line.startsWith('CSCAN_MONGO_URI='))
    expect(workerMongo).toContain('mongodb://cscan-worker:')
    expect(workerMongo).toContain('authSource=cscan')
    expect(compose.mongodb.environment).toContain('CSCAN_MONGO_WORKER_PASSWORD=${CSCAN_MONGO_WORKER_PASSWORD:?CSCAN_MONGO_WORKER_PASSWORD must be set}')
  })

  it('keeps the redirect and both quick starts on the published HTTPS port', () => {
    const published = target => {
      const ports = compose['cscan-web'].ports.filter(p => p.endsWith(':' + target))
      expect(ports).toHaveLength(1)
      return ports[0].split(':').at(-2)
    }
    const https = published(443)
    for (const [file, host] of [['README.md', '<主机地址>'], ['README_EN.md', '<host>']]) {
      expect(read(file), file).toContain(`https://${host}:${https}`)
      expect(read(file), file).not.toMatch(/https?:\/\/ip::|内置默认密钥|built-in default keys/i)
    }
    const [, suffix, rules] = nginx.match(/map \$http_host (\$\w+) \{([^}]+)\}/)
    expect(rules).toContain(` ~:${published(80)}$ :${https};`)
    expect(nginx).toContain(`return 301 https://$host${suffix}$request_uri;`)
  })

  it('does not log query strings or buffer large API responses on disk', () => {
    expect(yaml('docker/cscan-api.yaml').Log.Level).toMatch(/^(info|error|severe)$/)
    const [, format, fields] = nginx.match(/log_format (\w+) ([^;]+);/)
    expect(fields).not.toMatch(/\$(request|request_uri|args|query_string|http_referer)\b/)
    expect(nginx.split(`access_log /var/log/nginx/access.log ${format};`)).toHaveLength(3)
    expect(unbufferedAPI(nginx)).toBe(true)
  })
})
