import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { EventEmitter, once } from 'node:events'
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { resolve, sep } from 'node:path'
import { test } from 'node:test'
import { load } from 'js-yaml'
import { createLogger, createServer as createViteServer } from 'vite'

function workflow(file) {
  return load(readFileSync(new URL('../../.github/workflows/' + file, import.meta.url), 'utf8'))
}

test('开发代理保留转发路径，连接失败日志不含路径或查询参数', async t => {
  async function listen(server) {
    server.listen(0, '127.0.0.1')
    await once(server, 'listening')
    t.after(() => server.close())
    return `http://127.0.0.1:${server.address().port}`
  }

  const forwarded = []
  const target = await listen(createServer(req => {
    forwarded.push(req.url)
    req.socket.destroy()
  }))
  const diagnostics = []
  const vite = await createViteServer({
    root: resolve(import.meta.dirname, '..'),
    customLogger: { ...createLogger('silent'), error: (...args) => diagnostics.push(args) },
    optimizeDeps: { noDiscovery: true },
    server: { middlewareMode: true, hmr: false, watch: null, proxy: { '/api/': { target }, '/static/': { target } } }
  })
  t.after(() => vite.close())
  const origin = await listen(createServer(vite.middlewares))
  for (const prefix of ['/api/', '/static/']) {
    const path = prefix + 'private-record?filter=private-query'
    const result = await fetch(origin + path)
    assert.equal(result.status, 500)
    assert.equal(forwarded.at(-1), path)
  }
  assert.equal(diagnostics.length, 2)
  assert.doesNotMatch(JSON.stringify(diagnostics), /private-record|private-query/)

  const proxy = new EventEmitter()
  vite.config.server.proxy['/api/'].configure(proxy)
  const error = { code: 'ECONNREFUSED' }
  const req = { url: '/api/private-record' }
  proxy.emit('error', error, req, new EventEmitter()) // WebSocket
  const http = {
    writeHead(code) { this.status = code },
    end(body) { this.body = JSON.parse(body) }
  }
  proxy.emit('error', error, req, http)
  assert.equal(http.status, 502)
  assert.equal(http.body.code, 502)
  assert.equal(req.url, '/api/private-record')
  vite.config.logger.error('unrelated build error')
  assert.equal(diagnostics.at(-1)[0], 'unrelated build error')
})

test('项目位于 src 子目录时覆盖率只统计本项目的源码，包含未执行文件', () => {
  const web = resolve(import.meta.dirname, '..')
  const temp = mkdtempSync(resolve(web, 'test-results-coverage-'))
  const root = resolve(temp, 'src', '[QA] demo', 'web')
  try {
    const source = resolve(root, 'src')
    mkdirSync(resolve(source, 'config'), { recursive: true })
    mkdirSync(resolve(source, 'tests'))
    copyFileSync(resolve(web, 'vite.config.js'), resolve(root, 'vite.config.js'))
    for (const name of ['config/application-defaults.json', 'tests/setup.js']) {
      copyFileSync(resolve(web, 'src', name), resolve(source, name))
    }
    writeFileSync(resolve(root, 'helper.js'), 'export const expected = 7')
    writeFileSync(resolve(source, 'value.js'), 'export const value = 7')
    writeFileSync(resolve(source, 'unused.js'), 'export const unused = 0')
    writeFileSync(resolve(source, 'tests/value.test.js'), [
      "import { value } from '../value.js'",
      "import { expected } from '../../helper.js'",
      "test('value', () => expect(value).toBe(expected))"
    ].join('\n'))
    execFileSync(process.execPath, [
      resolve(web, 'node_modules/vitest/vitest.mjs'), 'run', '--coverage', '--maxWorkers=1'
    ], { cwd: root })
    const coverage = JSON.parse(readFileSync(resolve(root, 'coverage/coverage-final.json'), 'utf8'))
    const hits = Object.fromEntries(Object.entries(coverage).map(([file, data]) =>
      [resolve(file), Object.values(data.s).some(count => count > 0)]))
    assert.deepEqual(hits, { [resolve(source, 'value.js')]: true, [resolve(source, 'unused.js')]: false })
  } finally {
    assert.equal(resolve(temp, '..'), web)
    rmSync(temp, { recursive: true, force: true })
  }
})

test('不同端口的浏览器测试不能清空彼此的生产构建、截图或报告', async () => {
  const previous = process.env.CSCAN_E2E_PORT
  const directories = []
  try {
    for (const port of [17777, 18657, 18658]) {
      process.env.CSCAN_E2E_PORT = String(port)
      const { default: config } = await import('../playwright.config.js?port=' + port)
      const { command, url, reuseExistingServer } = config.webServer
      assert.equal(url, 'http://127.0.0.1:' + port)
      assert.equal(reuseExistingServer, false)
      const builds = [...command.matchAll(/--outDir (\S+)/g)].map(match => match[1])
      assert.equal(builds.length, 2)
      assert.equal(builds[0], builds[1], 'preview must serve this build')
      const html = config.reporter.find(([name]) => name === 'html')[1].outputFolder
      for (const path of [builds[0], config.outputDir ?? 'test-results', html]) {
        const directory = resolve(path) + sep
        for (const other of directories) {
          assert.ok(!directory.startsWith(other) && !other.startsWith(directory),
            'overlapping output directories ' + other + ' and ' + directory)
        }
        directories.push(directory)
      }
    }
  } finally {
    if (previous === undefined) delete process.env.CSCAN_E2E_PORT
    else process.env.CSCAN_E2E_PORT = previous
  }
})

// These are standalone steps. Only accept a direct invocation so comments,
// shell conditionals and pipelines cannot satisfy the check by substring.
const discovery = {
  go: /^go test .* -list '\^Test' -json /,
  web: /^npm run test -- list /,
  e2e: /^PLAYWRIGHT_JSON_OUTPUT_FILE=\S+ npm run test:e2e -- --list /
}

function mandatory(item) {
  return !Object.hasOwn(item, 'if') && !item['continue-on-error']
}

// Alternation inside a quoted Go test selector is not a shell pipeline.
const workerRace = /^go test -race -count=1 -json -run '\^Test\(([A-Za-z]+(?:\|[A-Za-z]+)+)\)' \.\/worker\/internal\/worker \| python3 ci\/check\.py race-worker$/
const coreRace = 'go test -race -count=1 -json ./pkg/cache ./internal/logprivacy ./pkg/notify | python3 ci/check.py race-core'
const shellLint = "git ls-files -z -- '*.sh' '*.bash' | xargs -0 shellcheck --norc --severity=warning --"
const connectionRace = "go test -race -count=1 -json -run '^TestWorkerConnection' ./api/internal/handler/worker | python3 ci/check.py race-api"

function invocation(step) {
  const line = step.run?.trim()
  // An explicit Bash shell on Actions enables pipefail. Accept only the
  // reviewed pipelines, so neither command can silently fail.
  if (step.shell === 'bash' && line &&
      (required.staticcheck(line) || line === shellLint || line === coreRace ||
        line === connectionRace || workerRace.test(line))) return line
  if (!line || /[\n#;|&`]/.test(line) || line.includes('$(')) return ''
  return line.replace(/[ \t]+/g, ' ')
}

const vetPackages = ['api', 'internal', 'pkg', 'worker', 'tools', 'ci'].map(dir => './' + dir + '/...')
const allPackages = line => vetPackages.every(pkg => line.split(' ').includes(pkg))
const required = {
  'workflow self-test': line => /^node --test /.test(line) && line.split(' ').includes('scripts/workflows.test.mjs'),
  lint: line => line === 'npm run lint',
  'dev launcher': line => line === 'pwsh -NoProfile -NonInteractive -File tools/test_dev_launcher.ps1',
  'console runtime': line => line === 'pwsh -NoProfile -NonInteractive -File tools/test_console_node.ps1',
  shellcheck: line => line === shellLint,
  'API entrypoint': line => line === 'bash tools/test_entrypoint.sh',
  'core race': line => line === coreRace,
  'connection race': line => line === connectionRace,
  'worker race': line => {
    const match = workerRace.exec(line)
    return match && ['WS', 'ResultQueue', 'IdleQueue', 'WorkerPeriodic', 'WorkerPullTaskSlot',
      'AsyncWriterDeadline', 'WorkerClosesDatabasePools', 'OwnedControlCancellation', 'TaskLoggerLifetime']
      .every(name => match[1].split('|').includes(name))
  },
  'go vet': line => line.startsWith('go vet ') && !/ -tags[ =]/.test(line) && allPackages(line),
  'Windows vet': line => line.startsWith('GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ') && allPackages(line),
  actionlint: line => /^go run github\.com\/rhysd\/actionlint\/cmd\/actionlint@v\d+\.\d+\.\d+$/.test(line),
  staticcheck: line => /^go run honnef\.co\/go\/tools\/cmd\/staticcheck@v\d+\.\d+\.\d+ -tags localconsole,regressionhistory -checks 'SA\*' -fail 'all,-SA1019,-SA4006,-SA5008,-SA6005,-SA9003' -f json (.+)$/.exec(line)?.[1] ===
    vetPackages.join(' ') + ' | python3 ci/staticcheck.py',
  errcheck: line => /^go run github\.com\/kisielk\/errcheck@v\d+\.\d+\.\d+ -blank -ignoretests -exclude ci\/errcheck\.txt \.\/pkg\/notify\/\.\.\. \.\/pkg\/response\/\.\.\.$/.test(line),
  'localconsole vet': line => line.startsWith('go vet ') && / -tags[ =]localconsole,regressionhistory( |$)/.test(line) &&
    ['./api/cmd/localconsole', './ci/...', './tools/guardrails'].every(pkg => line.split(' ').includes(pkg)),
  docs: line => /^python3 (?:-X utf8 )?tools\/check_docs\.py$/.test(line),
  compose: line => line === 'python3 tools/check_compose.py all',
  history: line => line === 'python3 ci/check.py history >> "$GITHUB_STEP_SUMMARY"',
  'build history': line => line === 'python3 -m unittest ci.history_contracts.HistoricalContracts.test_markdown_column_loss ci.history_contracts.HistoricalContracts.test_native_build_dependencies ci.history_contracts.HistoricalContracts.test_development_port_exposure',
  'Go history': line => line === `go test -tags regressionhistory -count=1 -json -run '^TestHistorical' ./ci/historytest ./ci/privacy ./tools/guardrails > "$RUNNER_TEMP/go-history.jsonl"`,
  'Go history report': line => line === 'python3 ci/check.py go-history "$RUNNER_TEMP/go-history.jsonl"',
  'web history': line => line === 'node --test scripts/history.test.mjs',
  'history tests': line => line === "python3 -m unittest discover -s ci -p 'test_*.py'",
  compare: line => /^python3 (?:-X utf8 )?tools\/check_regressions\.py compare$/.test(line),
  'Python tests': line => /^python3 (?:-X utf8 )?-m unittest discover /.test(line) &&
    / -s tools( |$)/.test(line) && / -p (['"])test_\*\.py\1( |$)/.test(line)
}

// The extra catalog comparison can be omitted for manual runs.
function comparesAllEvents(condition) {
  const clauses = String(condition).split('||')
  const events = clauses.map(clause => /^\s*github\.event_name\s*==\s*'([^']+)'\s*$/.exec(clause)?.[1])
  return ['pull_request', 'merge_group', 'push'].every(event => events.includes(event))
}

function requiredSteps({ jobs }) {
  return Object.values(jobs).filter(mandatory).flatMap(job => job.steps ?? [])
}

function checkStatic(checks) {
  const steps = requiredSteps(checks)
  for (const [name, matches] of Object.entries(required)) {
    assert.ok(steps.some(step => {
      if (step['continue-on-error'] || (step.shell && !['bash', 'sh'].includes(step.shell))) return false
      if (!mandatory(step) && !(name === 'compare' && comparesAllEvents(step.if))) return false
      const line = invocation(step)
      if (/ (?:--?help|-h|-n|-k|--test-only|--test-name-pattern)(?:[ =]|$)/.test(line)) return false
      return matches(line)
    }), 'missing mandatory ' + name)
  }
}

function checkRuns({ jobs }) {
  const scripts = Object.values(jobs).filter(mandatory).map(job =>
    (job.steps ?? []).filter(mandatory).map(invocation).filter(Boolean))
  for (const [runner, enumerate] of Object.entries(discovery)) {
    const verify = new RegExp('^python3 (?:\\.\\./)?tools/check_regressions\\.py ' + runner + ' (\\S+) ')
    const history = runner === 'go' ? 'ci/check.py go' : '../ci/check.py ' + (runner === 'web' ? 'web' : 'browser')
    assert.ok(scripts.some(lines => {
      const index = lines.findIndex(line => enumerate.test(line))
      if (index < 0 || (runner === 'go' && !allPackages(lines[index]))) return false
      const after = lines.slice(index + 1)
      return after.some(line => {
        const report = verify.exec(line)?.[1]
        return report && after.includes('python3 ' + history + ' ' + report) &&
          / --discovered \S+/.test(line) &&
          (runner !== 'go' || / --packages \S+/.test(line)) &&
          (runner !== 'web' || / --coverage \S+/.test(line))
      })
    }), runner + ' missing mandatory report check')
  }
}

function checkHistory({ jobs }) {
  const withHistory = name => {
    const job = Object.values(jobs).find(job =>
      mandatory(job) && job.steps?.some(step => mandatory(step) && required[name](invocation(step))))
    assert.ok(job, 'missing ' + name + ' job')
    const index = job.steps.findIndex(step => mandatory(step) && required[name](invocation(step)))
    const checkout = job.steps.slice(0, index).findLast(step => step.uses?.startsWith('actions/checkout@'))
    assert.ok(checkout && mandatory(checkout) && checkout.with?.['fetch-depth'] === 0, name + ' needs all commits')
    assert.equal(checkout.with['persist-credentials'], false)
    return job
  }
  withHistory('build history')
  const controls = withHistory('Go history')
  const runs = controls.steps.findIndex(step => required['Go history'](invocation(step)))
  assert.ok(controls.steps.slice(runs + 1).some(step =>
    mandatory(step) && required['Go history report'](invocation(step))), 'missing Go history report after tests')
  withHistory('web history')
  const job = withHistory('history')
  assert.equal(job.env?.CI_BASE_SHA,
    '${{ github.event.pull_request.base.sha || github.event.merge_group.base_sha || github.event.before }}')
  for (const name of ['history', 'compare']) {
    const step = job.steps.find(step => required[name](invocation(step)))
    assert.ok(step && !Object.hasOwn(step.env ?? {}, 'CI_BASE_SHA'), name + ' overrides comparison base')
  }
}

test('历史检查必须取得完整提交图，两份清单都与整次变更的基线比较', () => {
  const checks = workflow('regressions.yml')
  checkHistory(checks)
  for (const name of ['contracts', 'go', 'web']) {
    const changed = structuredClone(checks)
    const checkout = changed.jobs[name].steps.find(step => step.uses?.startsWith('actions/checkout@'))
    checkout.with['fetch-depth'] = 2
    assert.throws(() => checkHistory(changed), /needs all commits/)
  }
  for (const mutate of [
    job => { delete job.env.CI_BASE_SHA },
    job => { job.steps.find(step => required.history(invocation(step))).env = { CI_BASE_SHA: '' } },
    job => { job.steps.find(step => required.compare(invocation(step))).env = { CI_BASE_SHA: 'HEAD^' } },
    job => { job.if = 'false' }
  ]) {
    const changed = structuredClone(checks)
    mutate(changed.jobs.contracts)
    assert.throws(() => checkHistory(changed), assert.AssertionError)
  }
  const changed = structuredClone(checks)
  const steps = changed.jobs.go.steps
  const idx = steps.findIndex(step => required['Go history report'](invocation(step)))
  steps.unshift(...steps.splice(idx, 1))
  assert.throws(() => checkHistory(changed), /missing Go history report after tests/)
})

test('工作流自检、静态检查和清单比较必须独立执行并传播失败', () => {
  const checks = workflow('regressions.yml')
  checkStatic(checks)
  for (const [name, matches] of Object.entries(required)) {
    for (const change of [
      step => { delete step.run },
      step => { step.if = 'false' },
      step => { step['continue-on-error'] = true },
      step => { step.run += ' || true' },
      step => { step.run += ' --help' }
    ]) {
      const changed = structuredClone(checks)
      const step = requiredSteps(changed).find(item => matches(invocation(item)))
      change(step)
      assert.throws(() => checkStatic(changed), new RegExp('missing mandatory ' + name))
    }
  }
})

test('ShellCheck 必须检查全部受版本控制的脚本，不能降低严重性或忽略管道失败', () => {
  const checks = workflow('regressions.yml')
  const step = requiredSteps(checks).find(item => required.shellcheck(invocation(item)))
  for (const command of [shellLint.replace('warning', 'error'), shellLint.replace('*.sh', 'dev.sh')]) {
    step.run = command
    assert.throws(() => checkStatic(checks), /missing mandatory shellcheck/)
  }
  step.run = shellLint
  delete step.shell
  assert.throws(() => checkStatic(checks), /missing mandatory shellcheck/)
})

test('Staticcheck 保留完整告警，并由 Bash 传播管道两端的失败', () => {
  const checks = workflow('regressions.yml')
  const step = requiredSteps(checks).find(item => required.staticcheck(invocation(item)))
  const original = step.run
  for (const change of [' | python3 ci/staticcheck.py', './api/... ', '-f json ', ',regressionhistory']) {
    step.run = original.replace(change, '')
    assert.throws(() => checkStatic(checks), /missing mandatory staticcheck/)
  }
  for (const excluded of ['SA1019', 'SA4006', 'SA5008']) {
    step.run = original.replace('SA*', 'SA*,-' + excluded)
    assert.throws(() => checkStatic(checks), /missing mandatory staticcheck/)
  }
  step.run = original
  delete step.shell
  assert.throws(() => checkStatic(checks), /missing mandatory staticcheck/)
})

test('三组竞态检查必须验证本次报告，并传播管道两端的错误', () => {
  for (const name of ['core race', 'connection race', 'worker race']) {
    const checks = workflow('regressions.yml')
    const step = requiredSteps(checks).find(item => required[name](invocation(item)))
    const original = step.run
    for (const change of ['-json ', / \| python3 ci\/check\.py race-\w+$/, 'race-']) {
      step.run = original.replace(change, '')
      assert.throws(() => checkStatic(checks), new RegExp('missing mandatory ' + name))
    }
    step.run = original
    delete step.shell
    assert.throws(() => checkStatic(checks), new RegExp('missing mandatory ' + name))
  }
})

test('Worker 竞态检查不得遗漏离线并发用例或将选择器改为管道', () => {
  const checks = workflow('regressions.yml')
  const step = requiredSteps(checks).find(item => required['worker race'](invocation(item)))
  const original = step.run
  for (const change of ['-race ', 'WS|', 'ResultQueue|', 'IdleQueue|', '|WorkerPeriodic',
    '|WorkerPullTaskSlot', '|AsyncWriterDeadline', '|WorkerClosesDatabasePools', '|OwnedControlCancellation', '|TaskLoggerLifetime', /'/g]) {
    step.run = original.replace(change, '')
    assert.throws(() => checkStatic(checks), /missing mandatory worker race/)
  }
})

test('每一种合并和发布事件均须比较清单，两种 Go 构建均须完整检查', () => {
  const checks = workflow('regressions.yml')
  for (const event of ['pull_request', 'merge_group', 'push']) {
    const changed = structuredClone(checks)
    const compare = requiredSteps(changed).find(step => required.compare(invocation(step)))
    compare.if = compare.if.replace(event, 'workflow_dispatch')
    assert.throws(() => checkStatic(changed), /missing mandatory compare/)
  }
  for (const arg of [...vetPackages, /-tags(?:\s+|=)localconsole/, ',regressionhistory',
    './api/cmd/localconsole', './tools/guardrails']) {
    const changed = structuredClone(checks)
    for (const step of requiredSteps(changed)) {
      if (invocation(step).startsWith('go vet ')) step.run = step.run.replace(arg, '')
    }
    assert.throws(() => checkStatic(changed), /missing mandatory .*vet/)
  }
})

// Only unconditional, successful dependencies can guard a publish job.
// A skipped gate or an explicit always() must not silently open the path.
function checkRelease({ jobs }) {
  const gates = ['regressions.yml', 'go-format.yml'].map(file => {
    const entry = Object.entries(jobs).find(([, job]) => job.uses === './.github/workflows/' + file)
    assert.ok(entry, 'missing check ' + file)
    const [id, job] = entry
    assert.equal(job.secrets, undefined, id + ' must not inherit publishing credentials')
    assert.deepEqual(job.permissions, { contents: 'read' })
    return id
  })
  const releases = Object.entries(jobs).filter(([, job]) => job.steps?.some(step =>
    step.uses?.startsWith('docker/login-action@') ||
    (step.uses?.startsWith('docker/build-push-action@') && step.with?.push !== false)))
  assert.ok(releases.length, 'no registry jobs found')
  for (const [id] of releases) {
    const visited = new Set()
    const visit = name => {
      if (visited.has(name)) return
      visited.add(name)
      const job = jobs[name]
      assert.ok(job, 'unknown job ' + name)
      assert.equal(job.if, undefined, 'conditional release path ' + name)
      assert.ok(!job['continue-on-error'], 'ignored failure ' + name)
      for (const need of [job.needs ?? []].flat()) visit(need)
    }
    visit(id)
    for (const gate of gates) assert.ok(visited.has(gate), id + ' bypasses ' + gate)
  }
}

test('镜像发布和仓库登录必须等待本次提交的回归检查与格式检查', () => {
  const release = workflow('build-images.yml')
  checkRelease(release)
  for (const file of ['regressions.yml', 'go-format.yml']) {
    const checks = workflow(file)
    for (const event of ['workflow_call', 'pull_request', 'merge_group']) {
      assert.ok(Object.hasOwn(checks.on, event), file + ' missing ' + event)
    }
  }
})

test('发布与检查工作流只读仓库，检出后不保留 Git 凭据', () => {
  for (const file of ['build-images.yml', 'regressions.yml', 'go-format.yml', 'acceptance.yml']) {
    const { permissions, jobs } = workflow(file)
    assert.deepEqual(permissions, { contents: 'read' }, file)
    for (const [name, job] of Object.entries(jobs)) {
      const label = file + ' / ' + name
      if (Object.hasOwn(job, 'permissions')) assert.deepEqual(job.permissions, permissions, label)
      for (const step of job.steps ?? []) {
        if (step.uses?.startsWith('actions/checkout@')) {
          assert.equal(step.with?.['persist-credentials'], false, label)
        }
      }
    }
  }
})

test('缺失依赖、忽略失败和向测试传递发布密钥均被拒绝', () => {
  const example = { jobs: {
    checks: { uses: './.github/workflows/regressions.yml', permissions: { contents: 'read' } },
    style: { uses: './.github/workflows/go-format.yml', permissions: { contents: 'read' } },
    prepare: { needs: ['checks', 'style'] },
    publish: { needs: 'prepare', steps: [{ uses: 'docker/login-action@v3' }] }
  } }
  checkRelease(example)
  for (const change of [
    jobs => { delete jobs.prepare.needs },
    jobs => { jobs.prepare.needs = 'style' },
    jobs => { jobs.publish.if = 'always()' },
    jobs => { jobs.prepare['continue-on-error'] = true },
    jobs => { jobs.checks.secrets = 'inherit' }
  ]) {
    const release = structuredClone(example)
    change(release.jobs)
    assert.throws(() => checkRelease(release), assert.AssertionError)
  }
})

test('Go、Vitest、Playwright 的独立枚举和报告核对不可改为可选', () => {
  const checks = workflow('regressions.yml')
  checkRuns(checks)
  for (const marker of ['--discovered', '--coverage', '--packages']) {
    const altered = structuredClone(checks)
    for (const job of Object.values(altered.jobs)) {
      for (const step of job.steps ?? []) {
        if (step.run?.includes(marker)) step['continue-on-error'] = true
      }
    }
    assert.throws(() => checkRuns(altered), /missing mandatory report check/)
  }
})

test('两份历史清单必须核对同一次测试报告，Go 枚举包含隐私规则', () => {
  for (const suite of ['go', 'web', 'browser']) {
    for (const change of [
      step => { step.if = 'false' },
      step => { step.run = step.run.replace('$RUNNER_TEMP', '$OTHER_REPORTS') },
      step => { step.run += ' || true' }
    ]) {
      const checks = workflow('regressions.yml')
      change(requiredSteps(checks).find(step => step.run?.includes('ci/check.py ' + suite + ' ')))
      assert.throws(() => checkRuns(checks), /missing mandatory report check/)
    }
  }
  const checks = workflow('regressions.yml')
  const list = requiredSteps(checks).find(step => discovery.go.test(step.run))
  list.run = list.run.replace('./ci/...', '')
  assert.throws(() => checkRuns(checks), /go missing mandatory report check/)
})

test('注释核对命令、吞掉退出码、移除或推迟独立枚举均被拒绝', () => {
  const checks = workflow('regressions.yml')
  for (const [runner, enumerate] of Object.entries(discovery)) {
    for (const mutate of [
      (list, verify) => { verify.run = '# ' + verify.run },
      (list, verify) => { verify.run = verify.run.trim() + ' || true' },
      list => { list.run = 'echo skipped' },
      list => { list.if = 'always()' },
      (list, verify) => { [list.run, verify.run] = [verify.run, list.run] }
    ]) {
      const changed = structuredClone(checks)
      const steps = Object.values(changed.jobs).flatMap(job => job.steps ?? [])
      const list = steps.find(step => enumerate.test(step.run))
      const verify = steps.find(step => step.run?.includes('check_regressions.py ' + runner + ' '))
      mutate(list, verify)
      assert.throws(() => checkRuns(changed), new RegExp(runner + ' missing mandatory report check'))
    }
  }
})
