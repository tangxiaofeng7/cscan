import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'
import { test } from 'node:test'
import { ESLint } from 'eslint'
import { load } from 'js-yaml'
import { createI18n } from 'vue-i18n'
import { localeKeys } from './locale-keys.mjs'
import {
  actions, buildId, compatibleGo, imageBuilds, imageJobs, isNative, missingMinifier,
  mongoLimits, nginxVersion, unbufferedAPI, webBuild
} from './release-checks.mjs'

// Never import, install or run archived code. Resolve abbreviations only
// among the audited commits, even if a later branch has a colliding prefix.
const repo = process.env.CSCAN_HISTORY_REPO || resolve(import.meta.dirname, '../..')
const git = (...args) => execFileSync('git', ['-C', repo, ...args], { encoding: 'utf8' })
const commits = git('rev-list', 'f50ecad6de0ec9eeac03006be3e912976147a35c').trim().split('\n')
const completed = new Map()
function control(id, name, check) {
  test(id + ' ' + name, async () => {
    const matches = commits.filter(rev => rev.startsWith(id))
    assert.equal(matches.length, 1, 'Unique repair and full history required')
    for (const repaired of [false, true]) {
      const rev = matches[0] + (repaired ? '' : '^')
      await check(file => git('cat-file', 'blob', rev + ':' + file), repaired)
    }
    completed.set(id, (completed.get(id) ?? 0) + 1)
  })
}

// A removed declaration or an empty parameter list can make a test file
// pass with fewer controls. Count only pairs that reached both assertions.
test.after(() => {
  for (const id of [
    '9c9a3a3', 'f0b50ea', 'c349a60', '8fdceba', 'd19339d', '1314bd3', '17d6f99', 'd9545cc', 'eea8fba',
    '724f58e', '53a5181', '8f5bc7c', '25cde75', 'c0cf0db', 'eb7ef8c', 'd751e0f', 'a45000c', '9493c97',
    'a541ce9', 'd5c78da', '95cd054'
  ]) assert.ok(completed.get(id) >= (id === '9c9a3a3' ? 2 : 1), 'missing historical comparison for ' + id)
})

const eslint = new ESLint({ allowInlineConfig: false })
for (const [id, filePath, rule, expected] of [
  ['9c9a3a3', 'src/views/User.vue', 'vue/no-undef-components', 1],
  ['9c9a3a3', 'src/views/Workspace.vue', 'vue/no-undef-components', 1],
  ['f0b50ea', 'src/router/index.js', 'no-restricted-syntax', 19],
  ['c349a60', 'src/views/CronTaskCreate.vue', 'no-restricted-syntax', 1]
]) {
  control(id, rule + ' in ' + filePath, async (read, repaired) => {
    const [file] = await eslint.lintText(read('web/' + filePath), { filePath })
    assert.equal(file.fatalErrorCount, 0)
    assert.equal(file.messages.filter(msg => msg.ruleId === rule && msg.severity === 2).length,
      repaired ? 0 : expected)
  })
}

const locales = ['zh-CN', 'en-US']
const catalog = (read, locale) => JSON.parse(read('web/src/i18n/locales/' + locale + '.json'))
for (const [id, path, keys] of [
  ['8fdceba', 'layouts/MainLayout.vue', ['common.switchingWorkspace']],
  ['d19339d', 'views/TaskCreate.vue', ['task.packetsPerSecond', 'task.skipIfExceeded']],
  ['1314bd3', 'views/Task.vue', ['task.scanStrategy', 'task.enabledModules']],
  ['17d6f99', 'views/TaskCreate.vue', ['task.retries', 'task.warmUpTimeHint']],
  ['d9545cc', 'views/Task.vue', ['task.scanEngine', 'task.allServices']]
]) {
  control(id, 'missing translations in ' + path, (read, repaired) => {
    const used = localeKeys(read('web/src/' + path), path).map(entry => entry.key)
    for (const key of keys) assert.ok(used.includes(key), 'missing call to ' + key)
    for (const locale of locales) {
      const messages = { [locale]: catalog(read, locale) }
      const i18n = createI18n({ legacy: false, locale, messages }).global
      for (const key of keys) assert.equal(i18n.te(key), repaired, locale + ' ' + key)
    }
  })
}

control('eea8fba', 'literal pipes must compile in both languages', (read, repaired) => {
  for (const locale of locales) {
    const { fingerprint } = catalog(read, locale)
    const i18n = createI18n({ legacy: false, locale }).global
    for (const key of ['simplifiedRulePlaceholder', 'arlFormatPlaceholder']) {
      assert.equal(typeof fingerprint[key], 'string')
      const compile = () => i18n.rt(fingerprint[key])
      if (repaired) assert.doesNotThrow(compile)
      else assert.throws(compile, { name: 'SyntaxError', message: /Plural/i })
    }
  }
})

const jobs = read => imageJobs(load(read('.github/workflows/build-images.yml')))
control('724f58e', 'native images omit incompatible manifests', (read, repaired) => {
  const images = jobs(read).flatMap(imageBuilds).filter(isNative)
  assert.ok(images.length > 0)
  for (const image of images) assert.equal(image.provenance === false, repaired)
})
control('53a5181', 'native builds omit emulation', (read, repaired) => {
  const native = jobs(read).filter(job => imageBuilds(job).every(isNative))
  assert.ok(native.length > 0)
  for (const job of native) assert.equal(actions(job, 'docker/setup-qemu-action').length === 0, repaired)
})
control('8f5bc7c', 'web build ID', (read, repaired) => {
  assert.equal(buildId.test(webBuild(jobs(read))['build-args'] ?? ''), repaired)
})
control('25cde75', 'web cache', (read, repaired) => {
  assert.equal(webBuild(jobs(read))['no-cache'] === true, repaired)
})
control('c0cf0db', 'versioned nginx runtime', (read, repaired) => {
  assert.equal(nginxVersion.test(read('web/Dockerfile')), repaired)
})
control('eb7ef8c', 'Compose tags', (read, repaired) => {
  const { services } = load(read('docker-compose.yaml'))
  for (const name of ['cscan-api', 'cscan-rpc']) {
    assert.equal(services[name].image.endsWith('/' + name + ':latest'), repaired)
  }
})
control('d751e0f', 'API request and response buffering', (read, repaired) => {
  assert.equal(unbufferedAPI(read('web/nginx.conf')), repaired)
})
for (const [id, resource] of [['a45000c', 'memory'], ['9493c97', 'files']]) {
  control(id, 'MongoDB ' + resource, (read, repaired) => {
    const { mongodb } = load(read('docker-compose.yaml')).services
    assert.equal(mongoLimits(mongodb)[resource], repaired)
  })
}
control('a541ce9', 'both MongoDB limits were lost together', (read, regressed) => {
  const { mongodb } = load(read('docker-compose.yaml')).services
  assert.deepEqual(mongoLimits(mongodb), { memory: !regressed, files: !regressed })
})
control('d5c78da', 'production minifier dependency', (read, repaired) => {
  assert.equal(missingMinifier(read('web/vite.config.js'), JSON.parse(read('web/package.json'))), !repaired)
})
control('95cd054', 'Go module minimum', (read, repaired) => {
  const module = read('go.mod')
  for (const image of ['api', 'rpc', 'worker']) {
    assert.equal(compatibleGo(module, read('docker/Dockerfile.' + image)), repaired, image)
  }
})
