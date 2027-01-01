import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { copyFile, mkdir, mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'

async function fixture(t) {
  const root = await mkdtemp(join(tmpdir(), 'cscan-env-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  await mkdir(join(root, 'docker'))
  const script = join(root, 'docker', 'init-env.mjs')
  const template = join(root, '.env.example')
  await copyFile(new URL('./init-env.mjs', import.meta.url), script)
  await copyFile(new URL('../.env.example', import.meta.url), template)
  return {
    path: join(root, '.env'), template,
    run: () => spawnSync(process.execPath, [script], { cwd: tmpdir(), encoding: 'utf8' }),
  }
}

test('fresh installs use distinct, private credentials and never overwrite existing settings', async t => {
  const { path, run } = await fixture(t)
  const result = run()
  assert.equal(result.status, 0, result.stderr)
  const data = await readFile(path, 'utf8')
  const values = data.match(/(?<==)[0-9a-f]{64}$/gm)
  assert.match(data, /^CSCAN_MONGO_ROOT_USERNAME=cscan_admin$/m)
  assert.match(data, /^CSCAN_AI_CONFIG_KEY=[0-9a-f]{64}$/m)
  assert.match(data, /^CSCAN_MONGO_WORKER_PASSWORD=[0-9a-f]{64}$/m)
  assert.equal(values?.length, 6)
  assert.equal(new Set(values).size, 6)
  for (const value of values) assert.ok(!(result.stdout + result.stderr).includes(value))
  if (process.platform !== 'win32') assert.equal((await stat(path)).mode & 0o077, 0)
  assert.notEqual(run().status, 0)
  assert.equal(await readFile(path, 'utf8'), data)
})

test('a malformed template fails before creating any settings', async t => {
  const { path, template, run } = await fixture(t)
  await writeFile(template, 'CSCAN_JWT_SECRET=\nCSCAN_JWT_SECRET=\n')
  assert.notEqual(run().status, 0)
  await assert.rejects(stat(path), { code: 'ENOENT' })
})
