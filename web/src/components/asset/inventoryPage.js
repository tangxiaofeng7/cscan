import { inventoryRowKey } from './inventoryCsv'

export class InventoryChangedError extends Error {}

// A failed business response can still arrive with HTTP 200.
export function readInventoryPage(response, params, expectedTotal) {
  const page = response?.data ?? response
  if (response?.code !== 0) throw response
  if (page.code != null && page.code !== 0) throw page
  if (!Array.isArray(page.list) || !Number.isSafeInteger(page.total) || page.total < 0 ||
      (page.page != null && page.page !== params.page) ||
      (page.pageSize != null && page.pageSize !== params.pageSize) ||
      (expectedTotal != null && page.total !== expectedTotal)) throw new InventoryChangedError('Invalid inventory page')
  const remaining = Math.max(0, page.total - (params.page - 1) * params.pageSize)
  if (page.list.length !== Math.min(params.pageSize, remaining)) throw new InventoryChangedError('Incomplete inventory page')
  const ids = page.list.map(row => row?.id)
  if (ids.some(id => typeof id !== 'string' || !id.trim()) || new Set(ids).size !== ids.length ||
      page.list.some(row => Object.hasOwn(row, 'updatedAtMs') && !Number.isSafeInteger(row.updatedAtMs))) {
    throw new InventoryChangedError('Invalid inventory rows')
  }
  return page
}

// Compare the stable, ordered export columns, including the absolute update
// time. Relative timestamps and unrelated TLS state can change between reads.
export async function readExportRows(snapshot, fetchPage, current, progress, serialize) {
  const rows = []
  const ids = new Set()
  const visible = snapshot.list.map(inventoryRowKey)
  const read = async page => {
    if (!current()) throw new Error('Inventory query changed')
    const params = { ...snapshot.params, page, pageSize: 100 }
    const response = await fetchPage(params)
    if (!current()) throw new Error('Inventory query changed')
    return readInventoryPage(response, params, snapshot.total).list
  }
  for (let page = 1; rows.length < snapshot.total; page++) {
    for (const row of await read(page)) {
      if (ids.has(row.id)) throw new InventoryChangedError('Duplicate inventory row')
      ids.add(row.id)
      rows.push({ key: inventoryRowKey(row), csv: serialize(row) })
    }
    progress(rows.length)
  }
  const start = (snapshot.params.page - 1) * snapshot.params.pageSize
  for (const [index, key] of visible.entries()) {
    const original = rows[start + index]
    if (original?.key !== key || original.csv !== serialize(snapshot.list[index])) throw new InventoryChangedError('Inventory changed')
  }
  // Equal counts and unique IDs alone cannot detect a replacement on a
  // previously downloaded page. Recheck the complete range before saving.
  for (let offset = 0; offset < rows.length; offset += 100) {
    progress(offset, true)
    const page = await read(offset / 100 + 1)
    for (const [index, row] of page.entries()) {
      const original = rows[offset + index]
      if (original.key !== inventoryRowKey(row) || original.csv !== serialize(row)) throw new InventoryChangedError('Inventory changed')
    }
  }
  return rows.map(row => row.csv)
}
