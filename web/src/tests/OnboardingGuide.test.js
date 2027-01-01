import { describe, test, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import OnboardingGuide from '@/components/OnboardingGuide.vue'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push })
}))

const quickCreateTask = vi.fn()
vi.mock('@/api/task', () => ({
  quickCreateTask: (...args) => quickCreateTask(...args)
}))

const completeOnboarding = vi.fn()
vi.mock('@/api/auth', () => ({
  completeOnboarding: (...args) => completeOnboarding(...args)
}))

const i18n = createI18n({
  legacy: false,
  locale: 'zh-CN',
  messages: { 'zh-CN': zhCN, 'en-US': enUS }
})

function mounted() {
  return mount(OnboardingGuide, {
    global: { plugins: [i18n, ElementPlus] },
    attachTo: document.body
  })
}

afterEach(() => {
  vi.useRealTimers()
})

const OB_KEYS = [
  'title', 'subtitle', 'skip', 'step1', 'step2', 'step3', 'targetLabel',
  'targetPlaceholder', 'targetHint', 'modeLabel', 'modeQuick', 'modeFull',
  'modeQuickHint', 'modeFullHint', 'summaryTarget', 'summaryTargets', 'summaryMode',
  'startHint', 'next', 'prev', 'start', 'invalid', 'success', 'failed', 'skipped',
  'scanGuideBtn', 'unavailable', 'notCreated', 'checkFailed', 'skipFailed'
]

describe('OnboardingGuide i18n parity', () => {
  test('all onboarding keys present in both locales', () => {
    for (const k of OB_KEYS) {
      expect(zhCN.onboarding).toHaveProperty(k)
      expect(enUS.onboarding).toHaveProperty(k)
    }
  })
})

describe('OnboardingGuide render', () => {
  test('renders 3 steps, target input and skip button', () => {
    const wrapper = mounted()
    expect(wrapper.findAll('.el-step').length).toBe(3)
    expect(wrapper.find('.el-textarea__inner').exists()).toBe(true)
    expect(wrapper.find('.og-skip').exists()).toBe(true)
  })
})

describe('OnboardingGuide navigation & start', () => {
  beforeEach(() => {
    push.mockClear()
    quickCreateTask.mockReset()
    completeOnboarding.mockReset()
  })

  test('next disabled when target empty, enabled after input', async () => {
    const wrapper = mounted()
    expect(wrapper.find('.el-button--primary').classes()).toContain('is-disabled')
    await wrapper.find('.el-textarea__inner').setValue('example.com')
    await flushPromises()
    expect(wrapper.find('.el-button--primary').classes()).not.toContain('is-disabled')
  })

  test.each(['网络中断', '内层失败'])('完成偏好%s时分别提示操作结果和偏好异常，不重复操作', async kind => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
    quickCreateTask.mockResolvedValue({ code: 0, taskId: 'fixture' })
    if (kind === '网络中断') completeOnboarding.mockRejectedValue(new Error('offline'))
    else completeOnboarding.mockResolvedValue({ code: 0, data: { code: 500 } })
    const wrapper = mounted()
    try {
      await wrapper.get('textarea').setValue('fixture.invalid')
      await wrapper.vm.onStart()
      await wrapper.vm.onStart()
      expect(success).toHaveBeenCalledWith(zhCN.onboarding.success)
      expect(warning).toHaveBeenCalledWith(expect.stringContaining('引导完成状态'))
      expect(quickCreateTask).toHaveBeenCalledOnce()
      expect(completeOnboarding).toHaveBeenCalledOnce()
      vi.advanceTimersByTime(1500)
      expect(push).toHaveBeenCalledOnce()
    } finally {
      wrapper.unmount()
    }
  })

  test.each(['操作回执', '完成回执', '跳过回执', '跳转倒计时'])('等待%s时卸载不再提示或跳转', async phase => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
    const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    const gate = Promise.withResolvers()
    const receipt = { code: 0, taskId: 'fixture' }
    quickCreateTask.mockResolvedValue(phase === '操作回执' ? gate.promise : receipt)
    completeOnboarding.mockResolvedValue(phase === '跳转倒计时' ? { code: 0 } : gate.promise)
    const wrapper = mounted()
    await wrapper.get('textarea').setValue('fixture.invalid')
    const reading = phase === '跳过回执' ? wrapper.vm.onSkip() : wrapper.vm.onStart()
    await flushPromises()
    if (phase === '跳转倒计时') expect(success).toHaveBeenCalledOnce()
    wrapper.unmount()
    gate.resolve(phase === '操作回执' ? receipt : { code: 500 })
    await reading
    vi.advanceTimersByTime(1500)
    if (phase === '操作回执') expect(completeOnboarding).not.toHaveBeenCalled()
    if (phase !== '跳转倒计时') expect(success).not.toHaveBeenCalled()
    expect(warning).not.toHaveBeenCalled()
    expect(push).not.toHaveBeenCalled()
    expect(wrapper.emitted('finished')).toBeUndefined()
  })

  test.each(['http', 'business'])('%s 404 不会完成引导或跳转', async kind => {
    if (kind === 'http') quickCreateTask.mockRejectedValue({ response: { status: 404 } })
    else quickCreateTask.mockResolvedValue({ code: 404 })
    const wrapper = mounted()
    await wrapper.get('textarea').setValue('fixture.invalid')
    for (let i = 0; i < 3; i++) await wrapper.get('.el-button--primary').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('unavailable')).toHaveLength(1)
    expect(wrapper.emitted('finished')).toBeUndefined()
    expect(completeOnboarding).not.toHaveBeenCalled()
    expect(push).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  test('full flow creates task, completes onboarding and redirects', async () => {
    quickCreateTask.mockResolvedValue({ code: 0, taskId: 'xyz789' })
    completeOnboarding.mockResolvedValue({ code: 0 })
    const wrapper = mounted()

    // 步骤1：输入目标
    await wrapper.find('.el-textarea__inner').setValue('example.com, 8.8.8.8')
    await wrapper.find('.el-button--primary').trigger('click')
    await flushPromises()
    expect(wrapper.find('.el-radio-group').exists()).toBe(true)

    // 步骤2：选深度模式
    const radios = wrapper.findAll('input[type="radio"]')
    await radios[1].setChecked(true)
    await flushPromises()
    await wrapper.find('.el-button--primary').trigger('click')
    await flushPromises()
    expect(wrapper.find('.og-summary').exists()).toBe(true)

    // 步骤3：开始
    await wrapper.find('.el-button--primary').trigger('click')
    await flushPromises()
    expect(quickCreateTask).toHaveBeenCalledTimes(1)
    const arg = quickCreateTask.mock.calls[0][0]
    expect(arg.targets.split('\n')).toEqual(['example.com', '8.8.8.8'])
    expect(arg.mode).toBe('full')
    expect(completeOnboarding).toHaveBeenCalledTimes(1)

    await new Promise(resolve => { setTimeout(resolve, 1400) })
    expect(push).toHaveBeenCalledWith('/task/detail?id=xyz789')
    expect(wrapper.emitted('finished')).toBeTruthy()
  })
})

describe('OnboardingGuide skip', () => {
  beforeEach(() => {
    completeOnboarding.mockReset()
    push.mockClear()
  })
  test('skip calls completeOnboarding and emits finished (no redirect)', async () => {
    completeOnboarding.mockResolvedValue({ code: 0 })
    const wrapper = mounted()
    await wrapper.find('.og-skip').trigger('click')
    await flushPromises()
    expect(completeOnboarding).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('finished')).toBeTruthy()
    expect(push).not.toHaveBeenCalled()
  })
  test('跳过未保存时仍能关闭，提示失败且不会重复提交', async () => {
    const warn = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    const info = vi.spyOn(feedback, 'info').mockImplementation(() => {})
    const pending = Promise.withResolvers()
    completeOnboarding.mockReturnValue(pending.promise)
    const wrapper = mounted()
    try {
      await wrapper.get('.og-skip').trigger('click')
      await wrapper.get('.og-skip').trigger('click')
      pending.resolve({ code: 500 })
      await flushPromises()
      expect(completeOnboarding).toHaveBeenCalledOnce()
      expect(info).not.toHaveBeenCalled()
      expect(warn).toHaveBeenCalledWith(zhCN.onboarding.skipFailed)
      expect(wrapper.emitted('finished')).toHaveLength(1)
    } finally {
      wrapper.unmount()
      warn.mockRestore()
      info.mockRestore()
    }
  })
})
