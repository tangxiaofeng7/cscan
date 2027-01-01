import { afterEach, expect, test, vi } from 'vitest'
import { feedback } from '@/utils/feedback'
import request from '@/api/request'
import { exportReport, exportPeriodicReport } from '@/api/report'

const user = vi.hoisted(() => ({ token: 'fixture', isCurrentLogin: () => true, logout: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/router', () => ({ default: { push: async () => {} } }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: key => key } } }))
vi.mock('@/utils/feedback', () => ({ feedback: vi.fn() }))

const previous = request.defaults.adapter
afterEach(() => {
  request.defaults.adapter = previous
  vi.clearAllMocks()
})

test.each([401, 403, 404, 409, 422, 429, 500, 502])('两类报告导出错误由页面提示，401 仍由全局处理 %i', async status => {
  request.defaults.adapter = async config => {
    throw { config, response: { config, status } }
  }
  for (const download of [exportReport, exportPeriodicReport]) {
    await expect(download({ versionId: 'fixture' })).rejects.toMatchObject({ response: { status } })
    expect(feedback).toHaveBeenCalledTimes(status === 401 ? 1 : 0)
    expect(user.logout).toHaveBeenCalledTimes(status === 401 ? 1 : 0)
    vi.clearAllMocks()
  }
})
