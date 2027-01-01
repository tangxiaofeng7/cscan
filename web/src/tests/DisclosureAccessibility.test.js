import { afterEach, expect, test, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import DisclosureSection from '@/components/common/DisclosureSection.vue'
import { useTableAccessibility } from '@/composables/useTableAccessibility'
import { focusFirstInvalidField } from '@/utils/formFocus'
import en from '@/i18n/locales/en-US.json'
import zh from '@/i18n/locales/zh-CN.json'

let wrapper
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.unstubAllGlobals()
})

function settings() {
  wrapper = mount({
    components: { DisclosureSection },
    data: () => ({ open: ['two'], label: 'Preferences', summary: 'Daily', enabled: false }),
    template: `<form>
      <DisclosureSection v-model="open" name="one" :label="label" :summary="summary">
        <template #control="{ label: name }"><el-switch v-model="enabled" :aria-label="name" /></template>
        <div class="el-form-item"><input aria-label="Frequency"></div>
      </DisclosureSection>
      <DisclosureSection v-model="open" name="two" label="Display"><p>Example</p></DisclosureSection>
    </form>`
  }, { attachTo: document.body, global: { plugins: [ElementPlus] } })
  return wrapper
}

test('each disclosure has its own heading, button, panel and optional description', () => {
  const form = settings()
  const triggers = form.findAll('h3 > button')
  expect(triggers).toHaveLength(2)
  for (const trigger of triggers) {
    const id = trigger.attributes('aria-controls')
    expect(trigger.attributes('type')).toBe('button')
    expect(trigger.element.parentElement.children).toHaveLength(1)
    expect(trigger.find('input, button, [role="switch"]').exists()).toBe(false)
    expect(document.getElementById(id).getAttribute('aria-labelledby')).toBe(trigger.attributes('id'))
  }
  expect(new Set(triggers.map(b => b.attributes('aria-controls'))).size).toBe(2)
  expect(document.getElementById(triggers[0].attributes('aria-describedby')).textContent).toBe('Daily')
  expect(triggers[1].attributes('aria-describedby')).toBeUndefined()
})

test('the setting and the disclosure are independent, and existing open sections remain open', async () => {
  const form = settings()
  const button = form.get('button')
  const panel = document.getElementById(button.attributes('aria-controls'))
  const field = form.get('input[aria-label="Frequency"]').element
  expect(button.attributes('aria-expanded')).toBe('false')
  expect(panel.hasAttribute('inert')).toBe(true)
  await form.get('[role="switch"]').setValue(true)
  expect(form.vm.enabled).toBe(true)
  expect(form.vm.open).toEqual(['two'])
  await button.trigger('click')
  expect(form.vm.open).toEqual(['two', 'one'])
  expect(panel.hasAttribute('inert')).toBe(false)
  expect(button.attributes('aria-expanded')).toBe('true')
  field.value = '7'
  await button.trigger('click')
  expect(form.vm.open).toEqual(['two'])
  expect(form.vm.enabled).toBe(true)
  expect(panel.hasAttribute('inert')).toBe(true)
  await button.trigger('click')
  expect(form.get('input[aria-label="Frequency"]').element.value).toBe('7')
})

test('the switch handles Space and Enter without submitting or changing the open section', async () => {
  const form = settings()
  const control = form.get('[role="switch"]')
  for (const [key, repeat, expected] of [[' ', false, true], [' ', true, true], ['Enter', false, false]]) {
    const event = new KeyboardEvent('keydown', { key, repeat, bubbles: true, cancelable: true })
    control.element.dispatchEvent(event)
    await nextTick()
    expect(event.defaultPrevented).toBe(true)
    expect(form.vm.enabled).toBe(expected)
    expect(control.attributes('aria-checked')).toBe(String(expected))
    expect(control.element.checked).toBe(expected)
    expect(form.vm.open).toEqual(['two'])
  }
})

test('external state, localized names and optional descriptions stay synchronized', async () => {
  const form = settings()
  const id = form.get('button').attributes('aria-controls')
  expect(form.get('[role="switch"]').attributes('aria-label')).toBe('Preferences')
  await form.setData({ label: '偏好设置', summary: '', open: ['one'] })
  expect(form.get('button').text()).toBe('偏好设置')
  expect(form.get('[role="switch"]').attributes('aria-label')).toBe('偏好设置')
  expect(form.get('button').attributes('aria-controls')).toBe(id)
  expect(form.get('button').attributes('aria-describedby')).toBeUndefined()
  expect(form.findAll('button').map(b => b.attributes('aria-expanded'))).toEqual(['true', 'false'])
})

test('validation opens the first invalid field without changing its switch or closing other sections', async () => {
  const form = settings()
  const button = form.get('h3 button')
  const field = form.get('input[aria-label="Frequency"]').element
  field.closest('.el-form-item').classList.add('is-error')
  await focusFirstInvalidField(form.vm)
  expect(form.vm.open).toEqual(['two', 'one'])
  expect(form.vm.enabled).toBe(false)
  expect(button.attributes('aria-expanded')).toBe('true')
  expect(field.closest('[inert]')).toBeNull()
  expect(document.activeElement).toBe(field)
  await focusFirstInvalidField(form.vm)
  expect(form.vm.open).toEqual(['two', 'one'])
})

test('validation reveals nested disclosures from the outermost section first', async () => {
  wrapper = mount({
    components: { DisclosureSection },
    data: () => ({ open: [] }),
    template: `<form>
      <DisclosureSection v-model="open" name="parent" label="Preferences">
        <DisclosureSection v-model="open" name="child" label="Notes">
          <div class="el-form-item is-error">
            <input type="hidden"><input disabled><textarea aria-label="Notes"></textarea>
          </div>
        </DisclosureSection>
      </DisclosureSection>
    </form>`
  }, { attachTo: document.body, global: { plugins: [ElementPlus] } })
  await focusFirstInvalidField(wrapper.vm)
  expect(wrapper.vm.open).toEqual(['parent', 'child'])
  expect(wrapper.findAll('[inert]')).toHaveLength(0)
  expect(document.activeElement).toBe(wrapper.get('textarea').element)
})

test('validation still reveals an existing Element Plus collapse item', async () => {
  wrapper = mount({
    data: () => ({ open: [] }),
    template: `<form><el-collapse v-model="open">
      <el-collapse-item name="first" title="Preferences">
        <div class="el-form-item is-error"><input aria-label="Name"></div>
      </el-collapse-item>
    </el-collapse></form>`
  }, { attachTo: document.body, global: { plugins: [ElementPlus] } })
  await focusFirstInvalidField(wrapper.vm)
  expect(wrapper.vm.open).toEqual(['first'])
  expect(document.activeElement).toBe(wrapper.get('input').element)
})

function table(width = 290, height = 110, initiallyEmpty = false) {
  let resized, mutated
  const observe = vi.fn()
  const unobserve = vi.fn()
  // The shared happy-dom setup replaces MutationObserver with a no-op.
  // Deliver the same childList records explicitly, just as for ResizeObserver.
  vi.stubGlobal('MutationObserver', class {
    constructor(callback) { mutated = callback }
    observe() {}
    disconnect() {}
  })
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback) { resized = callback }
    observe = observe
    unobserve = unobserve
    disconnect() {}
  })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount({
    setup() { useTableAccessibility() },
    template: `<div class="el-table__body-wrapper"><div class="el-scrollbar">
      <div class="el-scrollbar__wrap">${initiallyEmpty ? '' : '<div class="el-scrollbar__view"></div>'}</div>
    </div></div>`
  }, { attachTo: document.body, global: { plugins: [i18n] } })
  const region = wrapper.get('.el-scrollbar__wrap').element
  const bounds = { clientWidth: width, clientHeight: height, scrollWidth: width, scrollHeight: height }
  for (const key of Object.keys(bounds)) Object.defineProperty(region, key, { get: () => bounds[key] })
  const notify = (target = region) => resized([{ target }])
  const changed = (addedNodes = [], removedNodes = []) =>
    mutated([{ type: 'childList', target: region, addedNodes, removedNodes }])
  notify()
  return { region, bounds, notify, changed, mutated, observe, unobserve, i18n }
}

test('a late body is observed without needing a resize of the outer table', () => {
  const { region, bounds, changed, observe } = table(300, 100, true)
  bounds.scrollWidth = 450
  const body = document.createElement('div')
  body.className = 'el-scrollbar__view'
  region.appendChild(body)
  changed([body])
  expect(observe).toHaveBeenCalledWith(body)
  expect(region.tabIndex).toBe(0)
  expect(region.getAttribute('role')).toBe('region')
})

test('replacing the scroll body detaches the old observer and follows the new body', () => {
  const { region, bounds, notify, changed, observe, unobserve } = table()
  const previous = region.firstElementChild
  const current = previous.cloneNode()
  bounds.scrollHeight += 20
  notify(previous)
  expect(region.tabIndex).toBe(0)
  bounds.scrollHeight = bounds.clientHeight
  previous.replaceWith(current)
  changed([current], [previous])
  expect(unobserve).toHaveBeenCalledWith(previous)
  expect(observe).toHaveBeenCalledWith(current)
  expect(region.hasAttribute('tabindex')).toBe(false)
  bounds.scrollWidth += 1
  notify(current)
  expect(region.tabIndex).toBe(0)
  current.remove()
  bounds.scrollWidth = bounds.clientWidth
  changed([], [current])
  expect(region.hasAttribute('tabindex')).toBe(false)
  expect(unobserve).toHaveBeenCalledWith(current)
})

test('moving a view within one mutation batch keeps the new owner observed', () => {
  const { region, mutated, observe, unobserve } = table(300, 100, true)
  const sibling = region.cloneNode()
  const view = document.createElement('div')
  view.className = 'el-scrollbar__view'
  sibling.appendChild(view)
  region.parentElement.appendChild(sibling)
  try {
    // Register the destination before the source. Observer cleanup must run first.
    mutated([{ target: region.parentElement, addedNodes: [sibling], removedNodes: [] }])
    expect(observe).toHaveBeenCalledWith(view)
    region.appendChild(view)
    mutated([
      { target: sibling, addedNodes: [], removedNodes: [view] },
      { target: region, addedNodes: [view], removedNodes: [] }
    ])
    const lastCall = fn => fn.mock.invocationCallOrder[fn.mock.calls.findLastIndex(([target]) => target === view)]
    expect(lastCall(observe)).toBeGreaterThan(lastCall(unobserve) ?? 0)
  } finally {
    sibling.remove()
  }
})

test('a zero-height body has no keyboard stop until usable space is available', () => {
  const { region, bounds, notify } = table(320, 0)
  bounds.scrollHeight = 150
  notify()
  expect(region.hasAttribute('tabindex')).toBe(false)
  bounds.clientHeight = 80
  notify()
  expect(region.tabIndex).toBe(0)
})

test('scroll names follow locale and clear when all rows fit', async () => {
  const { region, bounds, notify, i18n } = table()
  bounds.scrollWidth++
  notify()
  expect(region.getAttribute('aria-label')).toBe(zh.common.scrollableRows)
  i18n.global.locale.value = 'en-US'
  await nextTick()
  expect(region.getAttribute('aria-label')).toBe(en.common.scrollableRows)
  bounds.scrollWidth--
  notify()
  for (const attr of ['tabindex', 'role', 'aria-label']) expect(region.hasAttribute(attr)).toBe(false)
})
