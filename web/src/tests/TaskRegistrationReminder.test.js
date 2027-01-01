import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { ElButton } from 'element-plus'
import { nextTick, reactive } from 'vue'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import TaskRegistrationReminder from '@/components/TaskRegistrationReminder.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))

const entry = (fields = {}) => ({
  label: '一组',
  registration: { assetAffiliation: '平台组', responsiblePerson: '陈明', ...fields }
})
const advice = (fields = {}) => ({
  code: 0, missing: 0, incomplete: false, registrations: [entry()], ...fields
})
let user, wrapper, i18n
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  i18n = createI18n({ legacy: false, locale: 'zh-CN' })
  user = reactive({ token: 'test', userId: 'first', role: 'staff' })
  useUserStore.mockReturnValue(user)
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.useRealTimers()
  vi.resetAllMocks()
})
function render(props = { assetIds: ['group-1'] }) {
  wrapper = mount(TaskRegistrationReminder, { global: { plugins: [i18n], components: { ElButton } }, props })
}
const states = () => wrapper.emitted('review-change').map(([state]) => state)
const settle = () => vi.advanceTimersByTimeAsync(400)

describe('资产登记与父表单摘要', () => {
  test('无范围不发请求，正常结果仅回传状态，同值重绘不触发循环', async () => {
    request.post.mockResolvedValueOnce(advice())
    render({})
    await settle()
    expect(states()).toEqual(['idle'])
    expect(request.post).not.toHaveBeenCalled()
    await wrapper.setProps({ assetIds: ['group-1'] })
    expect(states()).toEqual(['idle', 'checking'])
    await settle()
    expect(wrapper.emitted('review-change')).toEqual([['idle'], ['checking'], ['reviewed']])
    expect(wrapper.get('[role="status"]').text()).toContain('登记')
    expect(wrapper.get('.advice-list').attributes('tabindex')).toBe('0')
    expect(wrapper.text()).toContain('平台组')
    expect(wrapper.text()).toContain('陈明')
    expect(wrapper.text()).not.toMatch(/授权|有效期|证据|审批|日期/)
    await wrapper.setProps({ assetIds: ['group-1'] })
    await settle()
    expect(request.post).toHaveBeenCalledOnce()
    await wrapper.setProps({ assetIds: [] })
    expect(states().at(-1)).toBe('idle')
    expect(wrapper.find('.advice-list').exists()).toBe(false)
  })

  test.each([
    ['资产所属', entry({ responsiblePerson: '' }), '平台组', '负责人'],
    ['负责人', entry({ assetAffiliation: '' }), '陈明', '资产所属'],
    ['仅登记状态', { label: '一组', registration: { registered: true } }, '已登记', '负责人']
  ])('只返回%s时亦为已登记，无需日期', async (_, item, shown, hidden) => {
    request.post.mockResolvedValueOnce(advice({ registrations: [item] }))
    render()
    await settle()
    expect(states()).toEqual(['checking', 'reviewed'])
    const list = wrapper.get('.advice-list')
    expect(list.text()).toContain(shown)
    expect(list.text()).not.toContain(hidden)
    expect(request.post).toHaveBeenCalledOnce()
  })

  test.each([
    advice({ registrations: [entry({ assetAffiliation: ' ', responsiblePerson: '' })] }),
    advice({ registrations: [entry({ assetAffiliation: {}, responsiblePerson: null })] }),
    advice({ registrations: [{ label: '旧分组', registration: { authorization: 'authorized' } }] }),
    advice({ registrations: [null, entry()] }),
    advice({ registrations: [] }),
    advice({ incomplete: true }),
    advice({ missing: undefined })
  ])('异常或不完整的数据不会误报为已登记 %#', async response => {
    request.post.mockResolvedValueOnce(response)
    render()
    await settle()
    expect(states()).toEqual(['checking', 'attention'])
    expect(wrapper.text()).not.toContain('[object Object]')
  })

  test('已登记与未登记组并存时显示缺失数量和现有资料', async () => {
    request.post.mockResolvedValueOnce(advice({ missing: 1 }))
    render()
    await settle()
    expect(states()).toEqual(['checking', 'attention'])
    expect(wrapper.text()).toContain('1 个目标组未登记')
    expect(wrapper.text()).toContain('平台组')
  })

  test.each([null, { code: 500 }, { code: 0, registrations: {} }])('回执结构不可用时清除旧信息 %#', async response => {
    request.post.mockResolvedValueOnce(advice()).mockResolvedValueOnce(response)
    render()
    await settle()
    await wrapper.setProps({ assetIds: ['group-2'] })
    expect(wrapper.text()).not.toContain('陈明')
    await settle()
    expect(states()).toEqual(['checking', 'reviewed', 'checking', 'unavailable'])
  })

  test.each(['userId', 'token', 'role'])('身份变化 %s 清空登记，迟到结果不能重新显示或再次提交旧内容', async field => {
    let complete
    request.post.mockResolvedValueOnce(advice()).mockImplementationOnce(() => new Promise(resolve => { complete = resolve }))
    render()
    await settle()
    expect(wrapper.text()).toContain('陈明')
    window.dispatchEvent(new Event('focus'))
    await settle()
    user[field] = field === 'token' ? '' : 'second'
    await nextTick()
    expect(states().at(-1)).toBe('unavailable')
    complete(advice())
    await flushPromises()
    expect(wrapper.find('.advice-list').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('陈明')
    window.dispatchEvent(new Event('focus'))
    await settle()
    expect(request.post).toHaveBeenCalledTimes(2)
  })

  test('切换语言只更新提示，不触发新读取或状态事件', async () => {
    request.post.mockResolvedValueOnce(advice())
    render()
    await settle()
    expect(wrapper.text()).toContain('资产登记')
    i18n.global.locale.value = 'en-US'
    await nextTick()
    expect(wrapper.text()).toMatch(/Asset registration/i)
    expect(wrapper.text()).not.toContain('负责人')
    expect(wrapper.text()).toContain('陈明')
    expect(states()).toEqual(['checking', 'reviewed'])
    expect(request.post).toHaveBeenCalledOnce()
  })
})
