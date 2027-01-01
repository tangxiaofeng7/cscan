import { shallowRef } from 'vue'

const kinds = new Map([
  ['/fingerprint/batchValidate', ['fingerprintJob', 'taskId']],
  ['/poc/custom/validate', ['validationJob', 'taskId']],
  ['/poc/batchValidate', ['validationBatch', 'batchId']]
])
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/
const latest = shallowRef([])
const lifetime = 24 * 60 * 60 * 1000
let timer

function prune() {
  clearTimeout(timer)
  const now = Date.now()
  latest.value = latest.value.filter(job => job.until > now)
  if (latest.value.length) timer = setTimeout(prune, Math.min(...latest.value.map(job => job.until)) - now)
}

export function clearMCPJobs() {
  clearTimeout(timer)
  latest.value = []
}

// Only the latest bound ID of each kind stays in this tab. Never retain the
// request, the full result, a credential, or the target alongside the ID.
export function rememberMCPJob(owner, data) {
  const kind = kinds.get(owner?.path)
  if (!kind || !owner.authenticated || !owner.id || data?.code !== 0 || data.mcpBound !== true) return
  const [label, field] = kind
  const id = data[field]
  if (typeof id !== 'string' || !uuid.test(id) || id === '00000000-0000-0000-0000-000000000000') return
  const now = Date.now()
  const item = { label, field, id, at: Math.floor(now / 1000), until: now + lifetime,
    account: owner.id, session: owner.session, revision: owner.revision }
  latest.value = [item, ...latest.value.filter(job => job.label !== label)]
  prune()
}

export function personalJobReferences(user, tools) {
  if (!tools?.length) return []
  return latest.value.filter(job => job.account === user.userId && job.session === user.loginSessionId &&
    job.revision === user.loginRevision && job.until > Date.now() && (job.label === 'fingerprintJob'
      ? tools.includes('get_fingerprint_batch_progress') || tools.includes('get_fingerprint_batch_result')
      : tools.includes('get_validation_result')))
}
