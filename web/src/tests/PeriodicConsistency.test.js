import { expect, test } from 'vitest'
import { canExportVersion, matchesPreview, periodicItemTime } from '@/components/report/preview'

const item = {refType: 'vul', key: 'item.invalid', severity: 'high', createTime: '2026-02-26 12:00:00'}
const sample = {
  source: 'current', versionId: 'saved', period: 'weekly', start: '2026-02-22', end: '2026-02-28',
  newAssets: 2, fixed: 1, newVulns: 2, newVulnsBySeverity: {high: 1, low: 1}, topItems: [item]
}
test.each([
  {newVulns: 0, newVulnsBySeverity: {}}, {newVulns: 3}, {fixed: -1},
  {newVulnsBySeverity: {high: 3, medium: -1}}, {newVulnsBySeverity: {low: 2}},
  {topItems: [item, item]}, {topItems: [{...item, createTime: '2026-03-01 00:00:00'}]},
  {topItems: [{...item, createTime: '2026-02-28T16:00:00Z'}]},
  {topItems: [{...item, severity: 'low'}]}, {topItems: [{...item, refType: 'cert'}]},
  {newVulns: 11, newVulnsBySeverity: {high: 11}, topItems: Array(11).fill(item)},
  {topItems: {}}, {topItems: [null]}, {newVulnsBySeverity: null}
])('invalid periodic report cannot be presented or exported %o', patch => {
  const data = {...sample, ...patch}
  expect(matchesPreview(data, {}, true)).toBe(false)
  expect(canExportVersion(data, true)).toBe(false)
})
test('matching weekly data is exportable, incomplete preview is read only', () => {
  expect(matchesPreview(sample, {}, true)).toBe(true)
  expect(canExportVersion(sample, true)).toBe(true)
  const partial = {...sample, unavailable: ['trend'], versionId: ''}
  expect(matchesPreview(partial, {}, true)).toBe(true)
  expect(canExportVersion(partial, true)).toBe(false)
})

test('未知读取方式不能生成可信版本，旧版仍允许查看', () => {
  for (const readConsistency of ['snapshot', 'rechecked', undefined, 'unsupported', null, 1]) {
    const valid = ['snapshot', 'rechecked', undefined].includes(readConsistency)
    const data = { ...sample, readConsistency }
    expect(matchesPreview(data, {}, true)).toBe(valid)
    expect(canExportVersion(data, true)).toBe(valid)
  }
})

test('只有提供完整环比、或明确注明环比不可用时，才展示带对比期的报告', () => {
  const data = { ...sample, prevStart: '2026-02-15', prevEnd: '2026-02-21' }
  for (const trend of [undefined, null, {}, { newVulnsDelta: 0, fixedDelta: 1 }]) {
    expect(matchesPreview({ ...data, trend }, {}, true)).toBe(false)
    expect(canExportVersion({ ...data, trend }, true)).toBe(false)
  }
  const partial = { ...data, unavailable: ['trend'], versionId: '' }
  expect(matchesPreview(partial, {}, true)).toBe(true)
  expect(canExportVersion(partial, true)).toBe(false)
})

test('old records without comparison dates are valid, missing totals cannot be reported as zero', () => {
  const legacy = { ...sample, prevStart: '', prevEnd: '', topItems: null, newVulns: 0, newVulnsBySeverity: {} }
  expect(canExportVersion(legacy, true)).toBe(true)
  expect(canExportVersion({ ...legacy, prevStart: '2026-02-15' }, true)).toBe(false)
  for (const key of ['newVulns', 'newVulnsBySeverity', 'newAssets', 'fixed']) {
    const data = { ...legacy }
    delete data[key]
    expect(canExportVersion(data, true)).toBe(false)
    expect(matchesPreview(data, {}, true)).toBe(false)
  }
  expect(periodicItemTime('2026-02-21T16:00:00Z')).toBe('2026-02-22 00:00:00')
  expect(periodicItemTime('2026-02-26 12:00:00')).toBe('2026-02-26 12:00:00')
})
