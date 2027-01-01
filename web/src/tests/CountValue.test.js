import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import CountValue from '@/components/dashboard/CountValue.vue'

describe('CountValue', () => {
  let wrapper, motion, frames, now

  beforeEach(() => {
    // Drive performance.now() and RAF with the same clock, one frame at a time.
    now = 0
    let nextId = 1
    frames = new Map()
    vi.spyOn(performance, 'now').mockImplementation(() => now)
    vi.stubGlobal('requestAnimationFrame', callback => {
      const id = nextId++
      frames.set(id, callback)
      return id
    })
    vi.stubGlobal('cancelAnimationFrame', id => frames.delete(id))
    motion = Object.assign(new EventTarget(), { matches: false })
    vi.stubGlobal('matchMedia', query => {
      expect(query).toBe('(prefers-reduced-motion: reduce)')
      return motion
    })
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function render(props) {
    const i18n = createI18n({ legacy: false, locale: 'en-US' })
    wrapper = mount(CountValue, { props, global: { plugins: [i18n] } })
  }

  async function advance(ms) {
    now += ms
    for (const [id, callback] of [...frames]) {
      frames.delete(id)
      callback(now)
    }
    await nextTick()
    return Number(wrapper.text().replaceAll(',', ''))
  }

  it('从零递增，辅助文本立即读出目标，结束时显示千分位', async () => {
    render({ to: 10000 })
    expect(wrapper.text()).toBe('0')
    expect(wrapper.attributes('aria-label')).toBe('10,000')
    const first = await advance(120)
    const second = await advance(180)
    expect(first).toBeGreaterThan(0)
    expect(second).toBeGreaterThan(first)
    expect(second).toBeLessThan(10000)
    await advance(1000)
    expect(wrapper.text()).toBe('10,000')
    expect(frames.size).toBe(0)
  })

  it('新目标更低时从旧值递减，最终准确停在目标', async () => {
    render({ to: 150 })
    await advance(1000)
    await wrapper.setProps({ to: 30 })
    expect(wrapper.text()).toBe('150')
    const first = await advance(100)
    const second = await advance(180)
    expect(first).toBeLessThan(150)
    expect(second).toBeLessThan(first)
    expect(second).toBeGreaterThan(30)
    expect(await advance(1000)).toBe(30)
    expect(frames.size).toBe(0)
  })

  it('连续改目标时沿用当前显示值，取消旧帧且只有最后一个目标生效', async () => {
    render({ to: 400 })
    const rising = await advance(200)
    await wrapper.setProps({ to: 10 })
    expect(frames.size).toBe(1)
    expect(await advance(0)).toBe(rising)
    const falling = await advance(100)
    expect(falling).toBeLessThan(rising)
    await wrapper.setProps({ to: 620 })
    expect(frames.size).toBe(1)
    expect(await advance(0)).toBe(falling)
    expect(await advance(120)).toBeGreaterThan(falling)
    expect(await advance(1000)).toBe(620)
    expect(frames.size).toBe(0)
  })

  it('系统开启减少动态时，初始值与后续更新均立即呈现', async () => {
    motion.matches = true
    render({ to: 12.25, signed: true, precision: 2 })
    expect(wrapper.text()).toBe('+12.25')
    await wrapper.setProps({ to: -3.75 })
    expect(wrapper.text()).toBe('-3.75')
    await wrapper.setProps({ to: 0 })
    expect(wrapper.text()).toBe('0')
    expect(frames.size).toBe(0)
  })

  it('动画期间更改减少动态偏好立即结束，关闭后下一次更新恢复动画', async () => {
    render({ to: 100 })
    await advance(150)
    motion.matches = true
    motion.dispatchEvent(new Event('change'))
    await nextTick()
    expect(wrapper.text()).toBe('100')
    expect(frames.size).toBe(0)
    motion.matches = false
    motion.dispatchEvent(new Event('change'))
    await wrapper.setProps({ to: 200 })
    expect(frames.size).toBe(1)
    expect(await advance(1000)).toBe(200)
  })

  it('卸载时取消待执行帧并移除动态偏好监听', async () => {
    const add = vi.spyOn(motion, 'addEventListener')
    const remove = vi.spyOn(motion, 'removeEventListener')
    render({ to: 100 })
    await advance(120)
    expect(frames.size).toBe(1)
    expect(add).toHaveBeenCalledWith('change', expect.any(Function))
    wrapper.unmount()
    wrapper = null
    expect(frames.size).toBe(0)
    expect(remove).toHaveBeenCalledWith('change', add.mock.calls[0][1])
  })
})
