import { Blob } from 'node:buffer'
import { readFileSync } from 'node:fs'
import JSZip from 'jszip'
import { expect, test } from 'vitest'
import { validateWorkbook } from './download'

const original = readFileSync('e2e/fixtures/report.xlsx')
const type = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
const book = 'xl/workbook.xml'
const rels = 'xl/_rels/workbook.xml.rels'
const sheet = 'xl/worksheets/sheet1.xml'
const office = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships'
const spreadsheet = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main'
const inline = '<c r="B10" t="inlineStr"><is><t>version-a</t></is></c>'

// 只改写内存里的虚构工作簿，生成有正确 CRC 的不同版本和异常结构。
async function makeWorkbook(change) {
  const zip = await JSZip.loadAsync(original)
  const edit = async (path, transform) => zip.file(path, transform(await zip.file(path).async('string')))
  await change(zip, edit)
  return new Blob([await zip.generateAsync({ type: 'uint8array' })], { type })
}

function withCell(cell) {
  return makeWorkbook((_, edit) => edit(sheet, xml => xml.replace(inline, cell)))
}

test('必须传入明确的预览版本，工作簿类型和版本逐字匹配', async () => {
  const blob = new Blob([original], { type })
  expect(await validateWorkbook(blob, 'version-a')).toBe(true)
  expect(await validateWorkbook(blob, 'version-a', true)).toBe(false)
  for (const version of [undefined, null, 1, '', ' ', 'version-b', 'Version-a', ' version-a']) {
    expect(await validateWorkbook(blob, version)).toBe(false)
  }
  const binary = new Blob([original], { type: 'application/octet-stream; charset=binary' })
  expect(await validateWorkbook(binary, 'version-a')).toBe(true)
  expect(await validateWorkbook(new Blob([original], { type: 'text/html' }), 'version-a')).toBe(false)
})

test('周期版本只取 B16，内联文本可分成多个格式化片段', async () => {
  const blob = await makeWorkbook((_, edit) => edit(sheet, xml => xml.replace('</sheetData>',
    '<row r="16"><c r="B16" t="inlineStr"><is><r><t>version-</t></r><r><t>b</t></r></is></c></row></sheetData>')))
  expect(await validateWorkbook(blob, 'version-b', true)).toBe(true)
  expect(await validateWorkbook(blob, 'version-a', true)).toBe(false)
  expect(await validateWorkbook(blob, 'version-b')).toBe(false)
})

test.each([
  ['缺少版本格', ''],
  ['值仅出现在相邻格', inline.replace('B10', 'C10')],
  ['版本格重复', inline + inline],
  ['缓存值来自公式', '<c r="B10" t="str"><f>1+1</f><v>version-a</v></c>'],
  ['内联值同时包含公式', inline.replace('<is>', '<f>1+1</f><is>')],
  ['格式化片段里包含公式', inline.replace('<t>version-a</t>', '<r><f>1+1</f><t>version-a</t></r>')],
  ['两个内联值', inline.replace('</c>', '<is><t>version-a</t></is></c>')],
  ['版本号多出空格', inline.replace('version-a', 'version-a ')],
  ['未声明字符串类型', '<c r="B10"><v>version-a</v></c>']
])('%s时拒绝下载', async (_, cell) => {
  expect(await validateWorkbook(await withCell(cell), 'version-a')).toBe(false)
})

function sharedWorkbook(value, { omitTable = false, omitLink = false, duplicateId = false } = {}) {
  return makeWorkbook(async (zip, edit) => {
    await edit(sheet, xml => xml.replace(inline, `<c r="B10" t="s">${value}</c>`))
    const id = duplicateId ? 'rId2' : 'rId4'
    if (!omitLink) await edit(rels, xml => xml.replace('</Relationships>',
      `<Relationship Id="${id}" Type="${office}/sharedStrings" Target="/xl/sharedStrings.xml"/></Relationships>`))
    if (!omitTable) zip.file('xl/sharedStrings.xml',
      `<sst xmlns="${spreadsheet}"><si><t>version-b</t></si><si><t>version-a</t></si></sst>`)
  })
}

test('Excelize 共享字符串按从零开始的索引读取，不搜索整张字符串表', async () => {
  const first = await sharedWorkbook('<v>0</v>')
  expect(await validateWorkbook(first, 'version-b')).toBe(true)
  expect(await validateWorkbook(first, 'version-a')).toBe(false)
  expect(await validateWorkbook(await sharedWorkbook('<v>1</v>'), 'version-a')).toBe(true)
})

test.each(['', '<v>-1</v>', '<v>2</v>', '<v>1.0</v>', '<v>1a</v>', '<v>1</v><v>1</v>', '<f>1</f><v>1</v>'])(
  '共享字符串索引缺失、异常或来自公式时拒绝下载 %#', async value => {
    expect(await validateWorkbook(await sharedWorkbook(value), 'version-a')).toBe(false)
  })

test.each(['omitTable', 'omitLink', 'duplicateId'])('共享字符串表或关联异常时拒绝下载 %s', async key => {
  expect(await validateWorkbook(await sharedWorkbook('<v>1</v>', { [key]: true }), 'version-a')).toBe(false)
})

test('以概览页的工作簿关联为准，第一页同坐标出现预览版本仍不通过', async () => {
  const blob = await makeWorkbook(async (zip, edit) => {
    await edit(book, xml => xml.replace('name="概览"', 'name="其他页"').replace('</sheets>',
      `<sheet xmlns:r="${office}" name="概览" sheetId="2" r:id="rId4"/></sheets>`))
    await edit(rels, xml => xml.replace('</Relationships>',
      `<Relationship Id="rId4" Type="${office}/worksheet" Target="worksheets/sheet2.xml"/></Relationships>`))
    zip.file('xl/worksheets/sheet2.xml', (await zip.file(sheet).async('string')).replace('version-a', 'version-b'))
  })
  expect(await validateWorkbook(blob, 'version-b')).toBe(true)
  expect(await validateWorkbook(blob, 'version-a')).toBe(false)
})

test.each([
  ['缺少概览', book, 'name="概览"', 'name="其他页"'],
  ['概览重名', book, '</sheets>', `<sheet xmlns:r="${office}" name="概览" sheetId="2" r:id="rId4"/></sheets>`],
  ['工作表关联不存在', book, 'r:id="rId1"', 'r:id="rId9"'],
  ['工作表关联的命名空间错误', book, `xmlns:r="${office}"`, 'xmlns:r="urn:wrong"'],
  ['重复关联', rels, 'Id="rId2"', 'Id="rId1"'],
  ['外部关联', rels, 'Id="rId1"', 'Id="rId1" TargetMode="External"'],
  ['行与单元格不一致', sheet, 'row r="10"', 'row r="11"'],
  ['同一行号重复', sheet, '</sheetData>', '<row r="10"/></sheetData>'],
  ['XML 损坏', sheet, '</row>', '</invalid>']
])('%s时即使含有版本号也拒绝下载', async (_, path, before, after) => {
  const blob = await makeWorkbook((_zip, edit) => edit(path, xml => xml.replace(before, after)))
  expect(await validateWorkbook(blob, 'version-a')).toBe(false)
})
