import { expect, test } from 'vitest'
import { fingerprintImportReceipt } from '@/utils/fingerprintImportReceipt'

const ok = { code: 0, imported: 2, skipped: 0 }
const skipped = { code: 0, imported: 0, skipped: 3 }
const rejected = { code: 500, imported: 0, skipped: 1 }
const partial = { code: 206, imported: 1, skipped: 2 }

test.each([
  [[ok, skipped], 'filesImported', 2, 3, []],
  [[skipped], 'filesSkipped', 0, 3, []],
  [[ok, rejected, partial], 'filesPartial', 3, 3, [2, 3]],
  [[rejected, { ...rejected, code: 400 }], 'filesRejected', 0, 2, [1, 2]],
  [[partial, null, rejected], 'filesUnknown', 1, 3, [1, 2, 3]]
])('核对多文件回执 %j', (replies, key, imported, skipped, issues) => {
  expect(fingerprintImportReceipt(replies)).toEqual({ key, imported, skipped, issues })
})

test.each([
  null, {}, { ...ok, data: { code: 500 } }, { ...ok, code: 500 }, { ...ok, code: 403 },
  { ...ok, imported: 0 }, { ...ok, skipped: -1 }, { ...ok, skipped: '1' },
  { ...skipped, code: 206 }, { ...ok, imported: 1.5 }, { ...ok, skipped: Number.MAX_SAFE_INTEGER }
])('未确认的回执不计入成功 %j', reply => {
  expect(fingerprintImportReceipt([reply])).toEqual({ key: 'filesUnknown', imported: 0, skipped: 0, issues: [1] })
})
