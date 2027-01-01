import { readFileSync } from 'node:fs'
import { load } from 'js-yaml'
import { expect, test } from 'vitest'

const read = path => readFileSync('../' + path, 'utf8')
const pipeline = load(read('.github/workflows/build-images.yml'))
// Reusable checks have job-level uses and no inline steps.
const builds = Object.values(pipeline.jobs).flatMap(job => job.steps ?? [])
  .filter(step => step.uses?.startsWith('docker/build-push-action@') && step.with.push)
  .map(step => step.with)

test('部署用的应用镜像名称和标签与发布工作流一致', () => {
  const tags = builds.flatMap(build => build.tags.split(/[,\n]/))
    .map(tag => tag.trim().replace(/\$\{\{\s*env\.REGISTRY\s*\}\}/, pipeline.env.REGISTRY))
  const { services } = load(read('docker-compose.yaml'))
  for (const name of ['cscan-api', 'cscan-web', 'cscan-worker']) {
    expect(tags).toContain(services[name].image)
  }
})

test('阿里云单架构发布不附加不兼容的证明清单', () => {
  expect(builds.length).toBeGreaterThan(0)
  for (const build of builds) {
    expect(build.provenance, build.file).toBe(false)
  }
})

test('原生架构发布不拉取多余的 QEMU 镜像', () => {
  // On hosted Ubuntu, a native build needs no extra binfmt image pull.
  // A job that also publishes a foreign architecture may need emulation.
  expect(builds.length).toBeGreaterThan(0)
  for (const [id, job] of Object.entries(pipeline.jobs)) {
    const runner = /^ubuntu-(?:latest|\d+\.\d+)(-arm)?$/.exec(job['runs-on'])
    if (!runner) continue
    const native = runner[1] ? 'linux/arm64' : 'linux/amd64'
    const steps = job.steps ?? []
    const targets = steps.filter(step => step.uses?.startsWith('docker/build-push-action@'))
      .flatMap(step => (step.with?.platforms || native).split(/[,\n]/))
      .map(platform => platform.trim()).filter(Boolean)
    if (targets.length && targets.every(platform => platform === native)) {
      expect(steps.some(step => /^docker\/setup-qemu-action@/i.test(step.uses)), id).toBe(false)
    }
  }
})

test('发布前端时禁用构建缓存并传入本轮构建标识', () => {
  const web = builds.find(build => build.file === 'web/Dockerfile')
  expect(web['no-cache']).toBe(true)
  expect(web['build-args']).toMatch(/^BUILD_TIME=\$\{\{\s*github\.run_id\s*\}\}$/m)
  const source = read(web.file)
  expect(source).toMatch(/^ARG\s+BUILD_TIME\s*$/im)
  expect(source).toMatch(/^ENV\s+BUILD_TIME=\$\{?BUILD_TIME\}?\s*$/im)
})
