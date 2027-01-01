import { randomBytes } from 'node:crypto'
import { readFile, writeFile } from 'node:fs/promises'

// Only fill the designated secrets. Leave optional settings and comments intact.
const secrets = [
  'CSCAN_JWT_SECRET',
  'CSCAN_AI_CONFIG_KEY',
  'CSCAN_MONGO_ROOT_PASSWORD',
  'CSCAN_MONGO_WORKER_PASSWORD',
  'CSCAN_REDIS_PASSWORD',
  'CSCAN_WORKER_KEY',
]

async function initialize() {
  let settings = await readFile(new URL('../.env.example', import.meta.url), 'utf8')
  for (const name of secrets) {
    const placeholder = new RegExp(`^${name}=$`, 'gm')
    if (settings.match(placeholder)?.length !== 1) {
      throw new Error(`Expected one empty ${name} in .env.example.`)
    }
    settings = settings.replace(placeholder, () => `${name}=${randomBytes(32).toString('hex')}`)
  }
  const username = /^CSCAN_MONGO_ROOT_USERNAME=$/gm
  if (settings.match(username)?.length !== 1) throw new Error('Expected one empty MongoDB username.')
  settings = settings.replace(username, 'CSCAN_MONGO_ROOT_USERNAME=cscan_admin')
  // An exclusive create also protects an existing symlink or a concurrent initializer.
  await writeFile(new URL('../.env', import.meta.url), settings, { flag: 'wx', mode: 0o600 })
  console.log('Created .env with independent random secrets. Keep it private and back it up.')
}

initialize().catch(error => {
  console.error(error.code === 'EEXIST' ? 'An existing .env was left unchanged.' : error.message)
  process.exitCode = 1
})
