import { expect, test } from 'vitest'
import { mount } from '@vue/test-utils'
import { getIconDataUrl, handleIconError } from '@/utils/icon'
import { techIconUrl } from '@/utils/tech'
import TechTag from '@/components/common/TechTag.vue'

test('裸数据和完整图片地址使用同一格式白名单，保留换行的编码', () => {
  const png = 'iVBORw0KGgo='
  const url = 'data:image/png;base64,' + png
  expect(getIconDataUrl(png)).toBe(url)
  expect(getIconDataUrl(url)).toBe(url)
  expect(getIconDataUrl(' iVBORw0K\nGgo= ')).toBe(url)
  expect(getIconDataUrl('data:image/png;base64,iVBORw0K\nGgo=')).toBe(url)
})

test.each([
  null, '', '  ', 'https://example.invalid/icon.png', 'data:text/plain;base64,aGVsbG8=',
  'data:image/png;base64,aGVsbG8=', 'data:image/jpeg;base64,iVBORw0KGgo=', 'data:image/png,raw',
  'iVBORw0KGgo=,extra', 'data:image/png;base64,iVBORw0KGgo=,extra', 'iVBORw0KGg=', 'iVBORw0KG'
])('空值、未知或声明与内容不符的图标均不渲染 %#', source => {
  expect(getIconDataUrl(source)).toBe('')
})

test('图标读取失败隐藏占位且保持行宽', () => {
  const target = document.createElement('img')
  handleIconError({ target })
  expect(target.style.opacity).toBe('0')
  expect(target.style.width).toBe('16px')
  expect(() => handleIconError(null)).not.toThrow()
})

test('标签仅加载同源图标，重用组件时恢复新条目的图片', async () => {
  const view = mount(TechTag, {
    props: { tech: 'A&B / +#:1.0[source]' },
    global: { stubs: { ElTag: { template: '<div><slot /></div>' } } }
  })
  try {
    expect(view.get('img').attributes('src')).toBe('/api/v1/tech/icon?name=A%26B%20%2F%20%2B%23')
    expect(view.get('img').attributes('alt')).toBe('A&B / +#')
    await view.get('img').trigger('error')
    expect(view.find('img').exists()).toBe(false)
    expect(view.text()).toBe('A&B / +#')
    await view.setProps({ tech: 'Next', label: '新标签' })
    expect(view.get('img').attributes('src')).toBe('/api/v1/tech/icon?name=Next')
    expect(view.get('img').attributes('alt')).toBe('新标签')
    await view.setProps({ tech: '' })
    expect(view.find('img').exists()).toBe(false)
  } finally {
    view.unmount()
  }
})

test('不完整的 Unicode 标签只省略图标，不阻断其余界面渲染', () => {
  expect(techIconUrl('bad\ud800')).toBe('')
})
