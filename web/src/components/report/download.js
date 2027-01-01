const spreadsheet = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main'
const office = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships'
const relationships = 'http://schemas.openxmlformats.org/package/2006/relationships'

async function readPart(zip, path, name, namespace = spreadsheet) {
  const xml = await zip.file(path)?.async('string')
  if (!xml) throw new Error('Missing workbook part')
  const doc = new DOMParser().parseFromString(xml, 'application/xml')
  const root = doc.documentElement
  if (doc.doctype || doc.querySelector('parsererror') || root.localName !== name || root.namespaceURI !== namespace) {
    throw new Error('Invalid workbook part')
  }
  return root
}

function children(parent, name) {
  return Array.from(parent.children).filter(child => child.localName === name && child.namespaceURI === parent.namespaceURI)
}

function only(items) {
  if (items.length !== 1) throw new Error('Missing or ambiguous workbook entry')
  return items[0]
}

function internalTarget(rels, kind, id) {
  const type = office + '/' + kind
  const entries = children(rels, 'Relationship')
  const ids = entries.map(item => item.getAttribute('Id'))
  if (ids.some(key => !key) || new Set(ids).size !== ids.length) throw new Error('Invalid relationship IDs')
  const rel = only(entries.filter(item => id ? item.getAttribute('Id') === id : item.getAttribute('Type') === type))
  const mode = rel.getAttribute('TargetMode')
  const target = rel.getAttribute('Target')
  if (!target || rel.getAttribute('Type') !== type || (mode && mode !== 'Internal')) throw new Error('Invalid relationship')
  return target
}

function sheetRelationId(sheet) {
  const id = sheet.getAttributeNS(office, 'id')
  if (id) return id
  // 部分 DOM 实现保留了属性的前缀，需确认前缀声明对应同一个命名空间。
  const namespace = sheet.getAttribute('xmlns:r') ?? sheet.parentElement.getAttribute('xmlns:r') ??
    sheet.ownerDocument.documentElement.getAttribute('xmlns:r')
  return namespace === office ? sheet.getAttribute('r:id') : null
}

// 概览页由工作簿里的名称和关联 ID 指定，不能假定第一个工作表就是概览。
function overviewPath(book, rels) {
  const sheets = children(only(children(book, 'sheets')), 'sheet')
  const overview = only(sheets.filter(sheet => sheet.getAttribute('name') === '概览'))
  const id = sheetRelationId(overview)
  if (!id || sheets.some(sheet => sheet !== overview && sheetRelationId(sheet) === id)) throw new Error('Invalid overview')
  const path = internalTarget(rels, 'worksheet', id).replace(/^\/xl\//, '')
  if (!/^worksheets\/sheet\d+\.xml$/.test(path)) throw new Error('Invalid worksheet path')
  return 'xl/' + path
}

function stringValue(item) {
  if (item.getElementsByTagNameNS(spreadsheet, 'f').length) throw new Error('Invalid version formula')
  const parts = Array.from(item.children)
  // 普通文本或多个格式化片段。不得把公式、注音等其他节点的内容合并进版本号。
  const texts = parts.length && parts.every(part => part.localName === 'r' && part.namespaceURI === spreadsheet)
    ? parts.map(part => only(children(part, 't')))
    : [only(parts)]
  if (texts.some(text => text.localName !== 't' || text.namespaceURI !== spreadsheet || text.childElementCount)) {
    throw new Error('Invalid version text')
  }
  return texts.map(text => text.textContent).join('')
}

async function reportVersion(zip, rels, sheet, rowNumber) {
  const data = only(children(sheet, 'sheetData'))
  const row = only(children(data, 'row').filter(item => item.getAttribute('r') === rowNumber))
  const ref = 'B' + rowNumber
  const cells = Array.from(data.getElementsByTagNameNS(spreadsheet, 'c'))
  const cell = only(cells.filter(item => item.getAttribute('r')?.toUpperCase() === ref))
  if (cell.parentElement !== row || cell.getAttribute('r') !== ref) throw new Error('Invalid version cell')

  // 只接受一个字符串值。带公式的单元格即使缓存了相同结果也不能作为版本凭据。
  const value = only(cell.children)
  if (value.namespaceURI !== spreadsheet) throw new Error('Invalid cell content')
  if (cell.getAttribute('t') === 'inlineStr' && value.localName === 'is') return stringValue(value)
  if (cell.getAttribute('t') !== 's' || value.localName !== 'v' || value.childElementCount ||
      !/^(0|[1-9]\d*)$/.test(value.textContent)) throw new Error('Invalid shared string index')
  const path = internalTarget(rels, 'sharedStrings').replace(/^\/xl\//, '')
  if (path !== 'sharedStrings.xml') throw new Error('Invalid shared strings path')
  const strings = await readPart(zip, 'xl/sharedStrings.xml', 'sst')
  const entry = children(strings, 'si')[Number(value.textContent)]
  if (!entry) throw new Error('Missing shared string')
  return stringValue(entry)
}

// HTTP 200 也可能是业务错误或其他版本的文件，下载前核对预览时选中的版本。
export async function validateWorkbook(blob, expectedVersion, periodic = false) {
  if (typeof expectedVersion !== 'string' || !expectedVersion.trim()) return false
  const mime = blob?.type?.split(';')[0].trim().toLowerCase()
  if (!['application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', 'application/octet-stream'].includes(mime)) return false
  if (!blob?.size || blob.size < 22) return false
  try {
    const { default: JSZip } = await import('jszip')
    const zip = await JSZip.loadAsync(new Uint8Array(await blob.arrayBuffer()), { checkCRC32: true })
    await readPart(zip, '[Content_Types].xml', 'Types', 'http://schemas.openxmlformats.org/package/2006/content-types')
    const root = await readPart(zip, '_rels/.rels', 'Relationships', relationships)
    if (!['xl/workbook.xml', '/xl/workbook.xml'].includes(internalTarget(root, 'officeDocument'))) return false
    const book = await readPart(zip, 'xl/workbook.xml', 'workbook')
    const rels = await readPart(zip, 'xl/_rels/workbook.xml.rels', 'Relationships', relationships)
    const path = overviewPath(book, rels)
    const first = 'xl/worksheets/sheet1.xml'
    if (path !== first) await readPart(zip, first, 'worksheet')
    const sheet = await readPart(zip, path, 'worksheet')
    return (await reportVersion(zip, rels, sheet, periodic ? '16' : '10')) === expectedVersion
  } catch {
    return false
  }
}

export function downloadFile(blob, name) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = name.replace(/[\\/:*?"<>|]/g, '_')
  document.body.appendChild(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
