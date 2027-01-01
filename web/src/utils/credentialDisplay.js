// List responses contain at most the first 12 characters. Keep the original
// prefix searchable, but omit the product name and never expand the preview.
export function credentialPreview(prefix) {
  if (typeof prefix !== 'string' || !prefix) return ''
  return prefix.slice(0, 12).replace(/^cscan_(?=(?:pat|mcp)_)/i, '…') + '…'
}
