import { expect, test } from 'vitest'
import { canExportVersion, matchesPreview } from './preview'
import { taskReportRow } from './listQuery'

const weekly = {
  kind: 'periodic', source: 'current', versionId: 'version', generatedAt: '2024-03-01 12:00:00',
  period: 'weekly', start: '2024-02-23', end: '2024-02-29',
  newAssets: 0, fixed: 0, newVulns: 0, newVulnsBySeverity: {}, topItems: [],
  trend: { newAssetsDelta: 0, newVulnsDelta: 0, fixedDelta: 0 }
}
const monthly = { ...weekly, period: 'monthly', start: '2024-02-01' }
const daily = { ...weekly, period: 'daily', start: weekly.end }

test.each([
  weekly,
  daily,
  { ...weekly, start: '2023-12-28', end: '2024-01-03', prevStart: '2023-12-21', prevEnd: '2023-12-27' },
  { ...weekly, start: '2024-02-23 00:00:00', end: '2024-02-29T23:59:59.123456789Z' },
  { ...daily, start: '2024-02-29T00:00:00+08:00', end: '2024-02-29 00:00:00.5' },
  { ...monthly, prevStart: '2024-01-01', prevEnd: '2024-01-31' },
  { ...monthly, end: '2024-02-09', prevStart: '2024-01-01', prevEnd: '2024-01-09' },
  { ...monthly, start: '2024-03-01', end: '2024-03-30', prevStart: '2024-02-01', prevEnd: '2024-02-29' }
])('合法自然日、时间串及月中保存的版本可查看并导出 %#', data => {
  const end = data.period === 'monthly' ? data.start : data.end.slice(0, 10)
  expect(matchesPreview(data, { period: data.period, end }, true)).toBe(true)
  expect(matchesPreview(data, { period: data.period, end: '' }, true)).toBe(true)
  expect(matchesPreview(data, { versionId: data.versionId }, true)).toBe(true)
  expect(canExportVersion(data, true)).toBe(true)
  expect(taskReportRow(data, true)).toEqual({ invalid: true })
})

test.each([
  ...[undefined, null, '', ' ', 0, {}, ['2024-02-29'], '2024-2-29', '2023-02-29', '2024-02-30',
    '0001-01-01', '2024-02-29x', '2024-02-29 24:00:00', '2024-02-29T12:60:01Z', '2024-02-29T12:00:00+08:60']
    .flatMap(value => [{ ...daily, start: value }, { ...daily, end: value }]),
  { ...weekly, start: '2024-03-01' },
  { ...weekly, start: '2024-02-24' },
  { ...weekly, period: 'daily' },
  { ...weekly, period: 'monthly' },
  { ...weekly, period: 'yearly' },
  { ...weekly, prevStart: '2024-02-16' },
  { ...weekly, prevStart: '2024-02-15', prevEnd: '2024-02-21' },
  { ...monthly, end: '2024-03-01' },
  { ...monthly, prevStart: '2024-01-01', prevEnd: '2024-01-30' },
  { ...daily, start: '2024-02-29 23:59:59', end: '2024-02-29 00:00:00' },
  { ...daily, start: '2024-02-29T12:00:00.000000002Z', end: '2024-02-29T12:00:00.000000001Z' }
])('无效区间禁止预览、导出，历史行不暴露字段 %#', data => {
  expect(matchesPreview(data, { versionId: data.versionId }, true)).toBe(false)
  expect(canExportVersion(data, true)).toBe(false)
  expect(taskReportRow(data, true)).toEqual({ invalid: true })
})

test.each([
  [daily, { period: 'weekly', end: daily.end }],
  [daily, { period: 'daily', end: '2024-02-28' }],
  [weekly, { period: 'weekly', end: '2024-03-01' }],
  [monthly, { period: 'monthly', end: '2023-02-01' }],
  [monthly, { period: 'monthly', end: '2024-02-30' }],
  [monthly, { period: 'monthly', end: ['2024-02-01'] }],
  [monthly, { period: 'monthly', end: 0 }]
])('拒绝错期或截止条件无效的回执 %#', (data, params) => {
  expect(matchesPreview(data, params, true)).toBe(false)
})
