// Keep the comparison independent of CSV escaping. Array boundaries, an
// original apostrophe and a safety prefix can otherwise look identical.
export function inventoryRowKey(row) {
  return JSON.stringify([
    row.id, row.updatedAtMs, row.host, row.port, row.ip, row.ips, row.service, row.status,
    row.title, row.technologies, row.labels, row.domain, row.firstSeen, row.lastUpdatedFull,
  ])
}

export function csvCell(value) {
  if (value != null && typeof value !== 'string' && !Number.isFinite(value)) throw new TypeError('Invalid CSV value')
  let text = String(value ?? '')
  // A NUL may truncate a field in a spreadsheet. Blob would silently replace
  // a lone UTF-16 surrogate. Refuse to download a corrupted representation.
  if (/[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F-\u009F\uD800-\uDFFF]/u.test(text)) throw new TypeError('Invalid CSV text')
  // Excel and other readers can ignore whitespace and directional markers
  // before interpreting formula prefixes. Quoting alone does not prevent it.
  if (/^[\s\p{Cf}]*[=+@\-＝＋＠－−\t\r\n]/u.test(text)) text = "'" + text
  return /[",;\t\r\n]/.test(text) ? '"' + text.replaceAll('"', '""') + '"' : text
}

export function csvList(values, separator = ';') {
  if (!Array.isArray(values) || values.some(value => typeof value !== 'string')) throw new TypeError('Invalid CSV list')
  return values.join(separator)
}

// Keep the error separate from the cell value. A record can contain private data.
class CsvRecordError extends Error {
  constructor(position) {
    super('Invalid CSV record')
    this.position = position
  }
}

export function csvRecords(records, fields) {
  return records.map((row, index) => {
    try {
      if (!row || typeof row !== 'object' || Array.isArray(row)) throw new TypeError('Invalid CSV row')
      return fields(row).map(csvCell).join(',')
    } catch {
      throw new CsvRecordError(index + 1)
    }
  })
}

export function csvErrorMessage(t, error) {
  return error instanceof CsvRecordError
    ? t('asset.exportInvalidRecord', { position: error.position })
    : t('asset.exportFailed')
}

export function inventoryRowCsv(row) {
  return [
    row.host, row.port, row.ips?.length ? csvList(row.ips, ' ') : row.ip, row.service, row.status, row.title,
    csvList(row.technologies ?? [], ' '), csvList(row.labels ?? [], ' '), row.domain, row.firstSeen, row.lastUpdatedFull,
  ].map(csvCell).join(',')
}

export function inventoryCsvBlob(header, rows) {
  const csv = [header.map(csvCell).join(','), ...rows].join('\r\n')
  return new Blob(['\uFEFF', csv, '\r\n'], { type: 'text/csv;charset=utf-8' })
}

// Rows are already encoded with csvCell, as in inventoryRowCsv.
export function downloadInventoryCsv(filename, header, rows) {
  const link = document.createElement('a')
  const url = URL.createObjectURL(inventoryCsvBlob(header, rows))
  try {
    link.href = url
    link.download = filename
    document.body.appendChild(link)
    link.click()
  } finally {
    link.remove()
    URL.revokeObjectURL(url)
  }
}
