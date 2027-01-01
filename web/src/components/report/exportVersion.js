import { exportReport } from '@/api/report'
import { downloadFile, validateWorkbook } from './download'
import { checkDownloadResponse, downloadError } from './errors'

function workbookName({ source, taskName, versionId }) {
  const prefix = source === 'current' ? 'ledger_reference' : 'report'
  const suffix = '_' + versionId + '.xlsx'
  const utf8 = new TextEncoder()
  // Leave room for browser collision suffixes and never split a code point.
  let remaining = 220 - utf8.encode(prefix + '_' + suffix).length
  let title = ''
  for (const symbol of taskName || '') {
    remaining -= utf8.encode(symbol).length
    if (remaining < 0) break
    title += symbol
  }
  return prefix + (title ? '_' + title : '') + suffix
}

// Both entry points export an existing version. Changing page or login cancels delivery.
export async function exportVersion(data, active) {
  const { taskId, versionId } = data
  try {
    const file = await exportReport({ taskId, versionId })
    if (!active()) return false
    await checkDownloadResponse(file)
    if (!active()) return false
    if (!await validateWorkbook(file, versionId, false)) throw new Error('Invalid workbook')
    if (!active()) return false
    downloadFile(file, workbookName({ source: data.source, taskName: data.taskName, versionId }))
    return true
  } catch (error) {
    if (!active()) return false
    throw await downloadError(error)
  }
}
