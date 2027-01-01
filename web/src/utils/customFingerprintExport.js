import { dump } from 'js-yaml'
import { fetchAllPages } from './pagedRequest'

export async function customFingerprintYaml(query, expectedTotal) {
  const filter = { ...query, isBuiltin: false }
  const rows = await fetchAllPages('/fingerprint/list', (page, pageSize) => ({ ...filter, page, pageSize }))
  if (!rows.length || rows.length !== expectedTotal) throw new Error('Export size changed')

  const ids = new Set()
  const records = rows.map(({ id, name, rule, isBuiltin }) => {
    if (isBuiltin !== false || ids.has(id) ||
        [id, name, rule].some(value => typeof value !== 'string' || !value.trim())) {
      throw new Error('Invalid custom record')
    }
    ids.add(id)
    return { name, rule }
  })
  return dump(records, { lineWidth: -1, noRefs: true })
}
