import { expect, test, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { useReadState, useTableRead, readList, readConfig } from '@/composables/useReadState'

test('a failed refresh revokes write access until a valid retry', async () => {
  const scope = effectScope()
  const state = scope.run(() => useReadState())
  const rows = []
  const load = res => state.run(() => res, value => rows.push(...readList(value)), () => rows.splice(0))
  expect(state.ready.value).toBe(false)
  expect(await load({ code: 0, data: { list: [1] } })).toBe(true)
  expect(rows).toEqual([1])
  expect(state.ready.value).toBe(true)
  for (const res of [{ code: 500, list: [] }, { code: 0, data: { code: 500, list: [] } }, {}, { code: 0, list: {} }, { code: 0 }, null]) {
    expect(await load(res)).toBe(false)
    expect(rows).toEqual([])
    expect(state.failed.value).toBe(true)
    expect(state.ready.value).toBe(false)
  }
  expect(await load({ code: 0, list: [] })).toBe(true)
  expect(state.failed.value).toBe(false)
  expect(state.ready.value).toBe(true)
  scope.stop()
})

test('zero is a result, missing rows or inconsistent counts are failures', async () => {
  const scope = effectScope()
  const rows = ref([])
  const page = { total: 0 }
  const { load, ready, failed } = scope.run(() => useTableRead(rows, page))
  expect(await load(() => ({ code: 0, list: [{ id: '1' }], total: 101 }))).toBe(true)
  expect(page.total).toBe(101)
  for (const data of [{ list: [1], total: 0 }, { list: [], total: -1 }, { list: [null], total: 1 }]) {
    expect(await load(() => ({ code: 0, data }))).toBe(false)
    expect(page.total).toBe(0)
    expect(rows.value).toEqual([])
    expect(failed.value).toBe(true)
  }
  expect(await load(() => ({ code: 0, data: { code: 0, list: [], total: 0 } }))).toBe(true)
  expect(ready.value).toBe(true)
  expect(readConfig({ enabled: false })).toEqual({ enabled: false })
  for (const bad of [null, undefined, [], 1]) expect(() => readConfig(bad)).toThrow()
  scope.stop()
})

test('only the newest request in a mounted view can update state', async () => {
  const scope = effectScope()
  const { run, invalidate, loading, failed, ready } = scope.run(() => useReadState())
  const apply = vi.fn()
  const reset = vi.fn()
  const load = response => run(() => response, apply, reset)
  let finish
  const first = load(new Promise(resolve => { finish = resolve }))
  expect(loading.value).toBe(true)
  await load({ code: 0, n: 2 })
  finish({ code: 500 })
  expect(await first).toBe(false)
  expect(ready.value).toBe(true)
  expect(reset).not.toHaveBeenCalled()
  expect(await load(Promise.reject(new Error('offline')))).toBe(false)
  expect(reset).toHaveBeenCalledOnce()
  expect(failed.value).toBe(true)
  invalidate()
  expect(failed.value).toBe(false)
  const late = load(new Promise(resolve => { finish = resolve }))
  scope.stop()
  finish({ code: 0, n: 3 })
  expect(await late).toBe(false)
  expect(apply).toHaveBeenCalledExactlyOnceWith({ code: 0, n: 2 })
  expect(loading.value || ready.value).toBe(false)
})
