import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { checkedLogResponse, useLogRefresh } from '@/composables/useLogRefresh'

let scope
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  scope = effectScope()
})
afterEach(() => {
  scope.stop()
  vi.useRealTimers()
})

const advance = ms => vi.advanceTimersByTimeAsync(ms)

function reader() {
  const ready = ref('worker-a')
  const covered = ref(false)
  const apply = vi.fn()
  const pull = vi.fn().mockResolvedValue(apply)
  const active = vi.fn(() => true)
  const revoke = vi.fn()
  const state = scope.run(() => useLogRefresh(ready, pull, { active, revoke }, () => covered.value))
  return { ready, covered, apply, pull, active, revoke, state }
}

test('慢查询只发一次，完成后再计时，成功才更新检查时间', async () => {
  const { pull, apply, state } = reader()
  const initial = state.checked
  const pending = Promise.withResolvers()
  pull.mockReturnValueOnce(pending.promise)
  expect(state.interval).toBe(3)
  await advance(2999)
  expect(pull).not.toHaveBeenCalled()
  await advance(12000)
  expect(pull).toHaveBeenCalledOnce()
  expect(state.checked).toBe(initial)
  pending.resolve(apply)
  await advance(2999)
  expect(apply).toHaveBeenCalledOnce()
  expect(state.checked).not.toBe(initial)
  await advance(1)
  expect(apply).toHaveBeenCalledTimes(2)
})

test('暂停会取消在途读取，恢复后立即补读，迟到的失败不污染状态', async () => {
  const { pull, apply, state, revoke } = reader()
  const pending = Promise.withResolvers()
  pull.mockReturnValueOnce(pending.promise)
  await advance(3000)
  state.paused = true
  expect(pull.mock.calls[0][0].aborted).toBe(true)
  await advance(30000)
  expect(pull).toHaveBeenCalledOnce()
  state.paused = false
  await advance(0)
  expect(apply).toHaveBeenCalledOnce()
  pending.reject({ code: 403 })
  await advance(0)
  expect(revoke).not.toHaveBeenCalled()
  expect(state.stale).toBe(false)
})

test('直接切换来源和关闭窗口均阻止旧快照提交', async () => {
  const { ready, pull, apply, state } = reader()
  const first = Promise.withResolvers()
  const second = Promise.withResolvers()
  pull.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
  await advance(3000)
  ready.value = 'worker-b'
  expect(pull.mock.calls[0][0].aborted).toBe(true)
  await advance(3000)
  first.resolve(apply)
  await advance(0)
  expect(apply).not.toHaveBeenCalled()
  ready.value = ''
  expect(pull.mock.calls[1][0].aborted).toBe(true)
  second.resolve(apply)
  await advance(30000)
  expect(pull).toHaveBeenCalledTimes(2)
  expect(apply).not.toHaveBeenCalled()
  expect(state.checked).toBe('')
  expect(state.stale).toBe(false)
})

test('失败按 6、12、24、30 秒退避，恢复后回到 3 秒', async () => {
  const { pull, apply, state } = reader()
  const initial = state.checked
  const delays = [6000, 12000, 24000, 30000, 30000]
  for (const delay of delays) pull.mockRejectedValueOnce(new Error('offline ' + delay))
  await advance(3000)
  for (const [i, delay] of delays.entries()) {
    expect(state.stale).toBe(true)
    expect(state.retryIn).toBe(delay / 1000)
    expect(state.checked).toBe(initial)
    await advance(delay - 1)
    expect(pull).toHaveBeenCalledTimes(i + 1)
    await advance(1)
  }
  expect(state.stale).toBe(false)
  expect(apply).toHaveBeenCalledOnce()
  await advance(3000)
  expect(apply).toHaveBeenCalledTimes(2)
})

test.each([401, 403])('业务或 HTTP 拒绝授权 %i 时撤销访问，停止重试', async code => {
  const { pull, apply, revoke, state } = reader()
  if (code === 401) pull.mockImplementationOnce(() => checkedLogResponse({ code: 0, data: { code } }))
  else pull.mockRejectedValueOnce({ response: { status: code } })
  await advance(60000)
  expect(pull).toHaveBeenCalledOnce()
  expect(revoke).toHaveBeenCalledOnce()
  expect(apply).not.toHaveBeenCalled()
  expect(state.stale).toBe(false)
})

test('返回时登录已失效则不提交，也不再请求', async () => {
  const { active, pull, apply } = reader()
  const pending = Promise.withResolvers()
  pull.mockReturnValueOnce(pending.promise)
  await advance(3000)
  active.mockReturnValue(false)
  pending.resolve(apply)
  await advance(30000)
  expect(apply).not.toHaveBeenCalled()
  expect(pull).toHaveBeenCalledOnce()
})

test('页面隐藏或被抽屉遮挡时暂停，完全可见才补读，卸载后移除监听并取消读取', async () => {
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  const remove = vi.spyOn(document, 'removeEventListener')
  const { covered, pull, apply } = reader()
  hidden.mockReturnValue(true)
  document.dispatchEvent(new Event('visibilitychange'))
  await advance(12000)
  covered.value = true
  hidden.mockReturnValue(false)
  document.dispatchEvent(new Event('visibilitychange'))
  await advance(12000)
  expect(pull).not.toHaveBeenCalled()
  const pending = Promise.withResolvers()
  pull.mockReturnValueOnce(pending.promise)
  covered.value = false
  await advance(0)
  expect(pull).toHaveBeenCalledOnce()
  scope.stop()
  expect(remove).toHaveBeenCalledWith('visibilitychange', expect.any(Function))
  expect(pull.mock.calls[0][0].aborted).toBe(true)
  pending.resolve(apply)
  await advance(30000)
  expect(apply).not.toHaveBeenCalled()
  expect(pull).toHaveBeenCalledOnce()
})
