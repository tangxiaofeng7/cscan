import { afterEach, expect, test } from 'vitest'
import { nextTick, reactive } from 'vue'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import LogViewer from '@/components/logs/LogViewer.vue'
import zh from '@/i18n/locales/zh-CN.json'

let viewer
function render(props) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  viewer = mount(LogViewer, {
    attachTo: document.body, props: { label: '日志', ...props }, global: { plugins: [i18n] }
  })
  return viewer.get('.log-box')
}

afterEach(() => viewer?.unmount())

test('任务保留节点、子任务前缀和多行缩进，完整信息显示毫秒、时区和任务标识', async () => {
  const timestamp = '2026-12-25T08:10:01.100+08:00'
  const message = '[Sub-12] processing\n    second line'
  const box = render({ lines: [{ workerName: 'worker-a', taskId: 'task-id-12', message, timestamp, level: 'WARN' }] })
  expect(box.get('.log-time').text()).toBe('12-25 08:10:01')
  expect(box.get('.log-context').text()).toBe('worker-a')
  expect(box.get('.log-body').text()).toBe(message)
  await viewer.get('.log-tools button:last-child').trigger('click')
  expect(box.get('.log-time').text()).toBe(timestamp)
  expect(box.get('.log-context').text()).toContain('task-id-12')
  expect(box.get('.log-context').text()).toContain('worker-a')
})

test('搜索按字面量匹配，保留大小写和长行尾部，不执行标签内容', () => {
  const message = '<img src=x onerror="alert(1)"> [a.*] ' + '[A.*]'.repeat(3000) + '尾部'
  const box = render({ keyword: '[A.*]', lines: [{ message }] })
  expect(box.find('img').exists()).toBe(false)
  expect(box.get('mark').text()).toBe('[a.*]')
  expect(box.findAll('mark').length).toBeLessThan(10)
  expect(box.get('.log-body').text()).toBe(message)
})

test.each([true, false])('刷新同一日志时保留向上阅读的位置，点击到底后继续跟随 · compact=%s', async compact => {
  const lines = reactive([{ message: 'a' }, { message: 'b' }])
  const box = render({ lines, compact })
  const el = box.element
  Object.defineProperties(el, {
    clientHeight: { value: 100 },
    scrollHeight: { value: 500 }
  })
  await nextTick()
  expect(el.scrollTop).toBe(500)
  el.scrollTop = 90
  await box.trigger('scroll')
  if (compact) {
    lines.push({ message: 'c' })
    lines.shift()
  } else {
    await viewer.setProps({ lines: [...lines, { message: 'c' }] })
  }
  await nextTick()
  expect(el.scrollTop).toBe(90)
  await viewer.get('.scroll-bottom-btn').trigger('click')
  expect(document.activeElement).toBe(el)
  expect(el.scrollTop).toBe(500)
  expect(viewer.find('.scroll-bottom-btn').exists()).toBe(false)
  el.scrollTop = 400
  await viewer.setProps({ lines: [{ message: 'd' }] })
  expect(el.scrollTop).toBe(500)
})

function rollingWindow(start, raw) {
  return Array.from({ length: 10 }, (_, index) => {
    const id = start + index
    return raw
      ? { number: id, source: '[INFO] repeated', body: 'repeated', level: 'INFO' }
      : { number: index + 1, time: '10:00:' + id, taskId: 'task', body: 'repeated', level: 'INFO' }
  })
}

test.each([true, false])('自动刷新滚动窗口保留阅读行及行内偏移，回到底部后继续跟随 · raw=%s', async raw => {
  const box = render({ live: true, raw, keyword: 'repeat', lines: rollingWindow(10, raw) })
  const el = box.element
  const rows = box.get('.log-rows').element.children
  Object.defineProperties(el, {
    clientHeight: { value: 60 },
    scrollHeight: { get: () => rows.length * 20 }
  })
  for (const row of rows) {
    Object.defineProperties(row, {
      offsetTop: { get: () => Array.from(rows).indexOf(row) * 20 },
      offsetHeight: { value: 20 }
    })
  }
  await nextTick()
  el.scrollTop = 87
  await box.trigger('scroll')
  await viewer.setProps({ lines: rollingWindow(12, raw) })
  expect(el.scrollTop).toBe(47)
  expect(viewer.find('.scroll-bottom-btn').exists()).toBe(true)
  await viewer.setProps({ lines: rollingWindow(16, raw) })
  expect(el.scrollTop).toBe(0)
  await viewer.get('.scroll-bottom-btn').trigger('click')
  await viewer.setProps({ lines: [...rollingWindow(17, raw), { number: 27, body: 'repeated' }] })
  expect(el.scrollTop).toBe(220)
  expect(viewer.find('.scroll-bottom-btn').exists()).toBe(false)
})
