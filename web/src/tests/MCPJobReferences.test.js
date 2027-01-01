import { afterEach, expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useUserStore } from '@/stores/user'
import { clearMCPJobs, personalJobReferences, rememberMCPJob } from '@/utils/mcpJobReferences'
import { jobTools } from '@/views/settings/mcp/catalog'

const owner = { authenticated: true, id: 'A', session: 'private-page', revision: 7, path: '/poc/batchValidate' }
const user = { userId: owner.id, loginSessionId: owner.session, loginRevision: owner.revision }
const batchId = 'bbd3f410-39db-4c73-bfc4-cf21c4f7bbb2'
const taskId = '6cbb2442-f798-4485-aa99-232887765727'
const data = { code: 0, mcpBound: true, batchId, taskId, details: 'private-data' }
const current = () => personalJobReferences(user, jobTools)

afterEach(() => {
  clearMCPJobs()
  vi.useRealTimers()
  localStorage.clear()
  sessionStorage.clear()
})

test('只显示服务端已确认的作业编号，忽略普通结果、轮询和无效编号', () => {
  for (const attrs of [{ code: 400 }, { mcpBound: false }, { mcpBound: 'true' }, { mcpBound: undefined }, { batchId: taskId.toUpperCase() },
    { batchId: '00000000-0000-0000-0000-000000000000' }, { batchId: '' }, { batchId: undefined }, { batchId: [taskId] }]) {
    rememberMCPJob(owner, { ...data, ...attrs })
  }
  for (const attrs of [{ path: '/poc/queryResult' }, { id: '' }, { path: '/fingerprint/batchResult' }, { authenticated: false }]) {
    rememberMCPJob({ ...owner, ...attrs }, data)
  }
  expect(current()).toEqual([])
})

test('只在当前登录和获授权的类别内展示，读取不能延长可见时间', () => {
  vi.useFakeTimers()
  const before = [JSON.stringify(localStorage), JSON.stringify(sessionStorage)]
  rememberMCPJob(owner, data)
  expect(current()).toMatchObject([{ field: 'batchId', label: 'validationBatch', id: batchId }])
  expect(JSON.stringify(current())).not.toContain('private-data')
  expect(JSON.stringify(current())).not.toContain(taskId)
  expect(personalJobReferences(user, jobTools.slice(0, 2))).toEqual([])
  for (const attrs of [{ userId: 'B' }, { loginSessionId: 'next' }, { loginRevision: 8 }]) {
    expect(personalJobReferences({ ...user, ...attrs }, jobTools)).toEqual([])
  }
  vi.advanceTimersByTime(1000)
  rememberMCPJob({ ...owner, path: '/poc/custom/validate' }, data)
  rememberMCPJob({ ...owner, path: '/fingerprint/batchValidate' }, data)
  expect(current().map(row => row.field)).toEqual(['taskId', 'taskId', 'batchId'])
  expect(personalJobReferences(user, [jobTools[1]])).toMatchObject([{ label: 'fingerprintJob' }])
  vi.advanceTimersByTime(86400000 - 1000)
  expect(current().map(row => row.label)).toEqual(['fingerprintJob', 'validationJob'])
  vi.advanceTimersByTime(1000)
  expect(current()).toEqual([])
  expect([JSON.stringify(localStorage), JSON.stringify(sessionStorage)]).toEqual(before)
})

test('账号、角色和登录版本变化时从内存清空旧编号', () => {
  setActivePinia(createPinia())
  const store = useUserStore()
  for (const key of ['userId', 'role', 'loginRevision', 'loginSessionId', 'token']) {
    rememberMCPJob(owner, data)
    expect(current()).toHaveLength(1)
    store[key] = key === 'loginRevision' ? 9 : 'changed'
    expect(current()).toEqual([])
  }
})
