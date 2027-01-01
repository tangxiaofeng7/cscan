import { test, expect } from 'vitest'
import { normalizeSummary, securityScore, taskCompletionRows, taskStatusRows, taskTrendRows } from '@/components/dashboard/summary'

test('按原始状态区分成功、历史完成和待核对，保留精确的筛选项', () => {
  const data = { taskCompleted: 5, taskSuccess: 3, taskLegacyCompleted: 2, taskUnverified: 0 }
  const counts = taskStatusRows(data).filter(row => row.status)
  expect(counts.map(row => [row.status, row.value])).toEqual([['SUCCESS', 3], ['COMPLETED', 2], ['UNVERIFIED', 0]])
  expect(taskCompletionRows(data)[0]).toMatchObject({ key: 'taskSuccess', value: 3 })
  const unavailable = normalizeSummary({ ...data, unavailable: ['tasks'] })
  expect(taskStatusRows(unavailable).every(row => row.value === null)).toBe(true)
  expect(unavailable.taskLegacyCompleted).toBeNull()
  expect(unavailable.taskSuccess).toBeNull()
  expect(unavailable.taskUnverified).toBeNull()
})

test('旧接口、分项缺失或矛盾时只显示合计，不推算成功数和待核对数', () => {
  for (const extra of [{}, { taskSuccess: 3 }, { taskLegacyCompleted: 2 }, { taskSuccess: 4, taskLegacyCompleted: 2 }]) {
    const data = { ...extra, taskCompleted: 5 }
    expect(taskCompletionRows(data)).toEqual([{ key: 'taskCombined', value: 5 }])
    expect(taskStatusRows(data).find(row => row.key === 'taskUnverified').value).toBeNull()
  }
  expect(taskCompletionRows({ taskCompleted: 0 })).toEqual([{ key: 'taskCombined', value: 0 }])
  expect(taskCompletionRows({ taskCompleted: -1 })).toEqual([{ key: 'taskCombined', value: null }])
})

test('每日分项不与汇总重复绘制，缺失日期保留空值，旧接口只显示汇总', () => {
  const data = { trendDays: ['12-21', '12-22', '12-23'], trendCompleted: [6, null, 0], trendFailed: [1, null, 0] }
  const oldRows = taskTrendRows(data)
  expect(oldRows[0]).toEqual({ name: '12-21', completed: 6, failed: 1 })
  expect(oldRows[1].completed).toBeNull()
  const rows = taskTrendRows({ ...data, trendSuccess: [4, null, 0], trendLegacyCompleted: [2, null, 0] })
  expect(rows[0]).toEqual({ name: '12-21', taskSuccess: 4, taskLegacyCompleted: 2, failed: 1 })
  expect(rows[1]).toEqual({ name: '12-22', taskSuccess: null, taskLegacyCompleted: null, failed: null })
  expect(rows[2]).toEqual({ name: '12-23', taskSuccess: 0, taskLegacyCompleted: 0, failed: 0 })
  expect(taskTrendRows({ ...data, trendSuccess: [7], trendLegacyCompleted: [2] })[0].taskSuccess).toBeNull()
})

const clean = {
  vulnAccepted: 0, vulnDeferred: 0, vulnFalsePositive: 0,
  evaluated: true, evaluatedAssets: 10000, assetTotal: 10000, vulnTotal: 0, vulnFixed: 0, vulnIgnored: 0,
  vulnOpen: 0, vulnOpenCritical: 0, vulnOpenHigh: 0, vulnOpenMedium: 0, vulnOpenLow: 0, vulnOpenInfo: 0, vulnOpenUnknown: 0
}

test('缺乏评估证据和统计不完整时不评分', () => {
  expect(securityScore(clean)).toBe(100)
  expect(securityScore({ ...clean, evaluated: false })).toBeNull()
  expect(securityScore({ ...clean, assetTotal: 0 })).toBeNull()
  expect(securityScore({ ...clean, vulnTotal: 1 })).toBeNull()
  expect(securityScore({ ...clean, vulnAccepted: undefined })).toBeNull()
  expect(securityScore({ ...clean, vulnAccepted: -1, vulnFixed: 1 })).toBeNull()
  for (const section of ['tasks', 'vuln', 'assetOverview']) {
    expect(securityScore(normalizeSummary({ ...clean, unavailable: [section] }))).toBeNull()
  }
  expect(securityScore(normalizeSummary({ ...clean, unavailable: ['workers'] }))).toBe(100)
})
test.each([['Critical', 69], ['High', 89], ['Unknown', 89], ['Low', 99]])('待处理 %s 风险限制分数', (level, cap) => {
  expect(securityScore({ ...clean, vulnTotal: 1, vulnOpen: 1, ['vulnOpen' + level]: 1 })).toBe(cap)
})
test('已修复记录不计入待处理风险的扣分', () => {
  const fixed = { ...clean, evaluatedAssets: 3, assetTotal: 3, vulnTotal: 3, vulnFixed: 3, vulnCritical: 3 }
  expect(securityScore(fixed)).toBe(100)
  expect(securityScore({ ...fixed, vulnFixed: 2, vulnOpen: 1, vulnOpenCritical: 1 })).toBeLessThan(100)
})
test('忽略不计入修复奖励', () => {
  const current = { ...clean, evaluatedAssets: 20, assetTotal: 20, vulnTotal: 5, vulnOpen: 1, vulnOpenMedium: 1 }
  expect(securityScore({ ...current, vulnIgnored: 4 })).toBe(77)
  expect(securityScore({ ...current, vulnFixed: 4 })).toBe(81)
})

test('风险接受与暂缓限制评分，误报不计为修复或接受', () => {
  for (const key of ['vulnDeferred', 'vulnAccepted']) {
    expect(securityScore({ ...clean, vulnTotal: 1, [key]: 1 })).toBe(89)
  }
  expect(securityScore({ ...clean, vulnTotal: 1, vulnFalsePositive: 1 })).toBe(100)
})

test('缺少全量评估依据时暂停评分，风险接受不能得到优秀', () => {
  for (const evaluatedAssets of [undefined, 0, 9999]) {
    expect(securityScore({ ...clean, evaluatedAssets })).toBeNull()
  }
  expect(securityScore({ ...clean, vulnIgnored: 1, vulnTotal: 1 })).toBe(89)
})
