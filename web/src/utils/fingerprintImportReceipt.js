// A file can contain many records. Keep confirmed counts separate from file numbers.
export function fingerprintImportReceipt(replies) {
  let imported = 0
  let skipped = 0
  let unknown = false
  const issues = []
  for (const [i, reply] of replies.entries()) {
    const { code, imported: added, skipped: ignored } = reply ?? {}
    if (reply?.data !== undefined ||
        !Number.isSafeInteger(added) || added < 0 || !Number.isSafeInteger(ignored) || ignored < 0 ||
        !Number.isSafeInteger(imported + skipped + added + ignored) ||
        !(code === 0 && added + ignored > 0 || code === 206 && added > 0 ||
          (code === 400 || code === 500) && added === 0)) {
      unknown = true
      issues.push(i + 1)
      continue
    }
    imported += added
    skipped += ignored
    if (code !== 0) issues.push(i + 1)
  }
  const key = unknown || !replies.length ? 'filesUnknown'
    : issues.length ? (imported ? 'filesPartial' : 'filesRejected')
      : imported ? 'filesImported' : 'filesSkipped'
  return { key, imported, skipped, issues }
}
