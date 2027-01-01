import { expect, test } from 'vitest'
import { applyPortPreset, readPortSettings, writePortSettings } from '@/utils/portSettings'
import stored from './fixtures/storedPortSettings.json'

test('旧超时仅在缺少当前字段时生效，缺省值保留原页面行为', () => {
  expect(readPortSettings({ timeout: 70 }, 1000)).toMatchObject({ portscanTargetTimeout: 70, portscanRate: 1000 })
  expect(readPortSettings({ timeout: 70, targetTimeout: 80 }, 1000).portscanTargetTimeout).toBe(80)
  expect(readPortSettings(null, 3000)).toMatchObject({ portscanTargetTimeout: 60, portscanRate: 3000 })
})

test('主动选择预设才联动，手填范围不改参数', () => {
  const form = readPortSettings(stored, 1000)
  for (const value of ['1234', 'constructor', '__proto__']) {
    applyPortPreset(form, value)
    expect(writePortSettings(form)).toStrictEqual(stored)
  }
  applyPortPreset(form, 'top100')
  expect(writePortSettings(form)).toStrictEqual({
    ...stored, rate: 3000, targetTimeout: 120, probeTimeoutMs: 1000, workers: 50, retries: 2
  })
})
