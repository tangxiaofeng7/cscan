import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import { i18n } from '@/i18n'
import request from '@/api/request'
import { DEFAULT_AVATAR, useUserStore } from '@/stores/user'
import { feedback } from '@/utils/feedback'
import MainLayout from '@/layouts/MainLayout.vue'
import Profile from '@/views/Profile.vue'
import AccountAvatar from '@/views/settings/AccountAvatar.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

// Inspect the exact source passed to the UI library without creating an image.
const avatar = {
  props: ['src'],
  template: '<span data-avatar :data-src="src"><slot v-if="!src" /></span>'
}
const slot = { template: '<div><slot /></div>' }
const legacy = 'https://tracker.invalid/avatar.png'
const uploaded = '/static/avatars/ac-01_A.png'
let page, pinia, user

beforeEach(() => {
  Object.assign(localStorage, { token: 'fixture', userId: 'u', role: 'user', username: 'alice', avatar: legacy })
  pinia = createPinia()
  setActivePinia(pinia)
  user = useUserStore()
  request.post.mockReset().mockResolvedValue({ code: 0, done: true })
})

afterEach(() => {
  page?.unmount()
  page = null
  localStorage.clear()
})

async function plugins() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/profile', component: { render: () => null } }]
  })
  await router.push('/profile')
  return [pinia, router, i18n, ElementPlus]
}

test('布局首屏阻止缓存头像外链，替换及清空头像后立即更新', async () => {
  vi.spyOn(user, 'refreshProfile').mockResolvedValue(undefined)
  page = shallowMount(MainLayout, {
    global: {
      plugins: await plugins(),
      stubs: { teleport: true, ElContainer: slot, ElDropdown: slot, ElAvatar: avatar }
    }
  })
  const image = page.get('[data-avatar]')
  expect(image.attributes('data-src')).toBeUndefined()
  expect(image.text()).toBe('A')
  expect(localStorage.getItem('avatar')).toBe(legacy)
  user.setAvatar(uploaded)
  await nextTick()
  expect(image.attributes('data-src')).toBe(uploaded)
  user.setAvatar('')
  await nextTick()
  expect(image.attributes('data-src')).toBeUndefined()
  expect(image.text()).toBe('A')
})

test('头像显示值拒绝外链但保留原始账号资料', () => {
  expect(user.avatar).toBe(legacy)
  expect(user.avatarSrc).toBe(DEFAULT_AVATAR)
  user.setAvatar(uploaded)
  expect(user.avatarSrc).toBe(uploaded)
  user.setAvatar('//tracker.invalid/new.jpg')
  expect(user.avatarSrc).toBe(DEFAULT_AVATAR)
  expect(user.avatar).toBe('//tracker.invalid/new.jpg')
  expect(localStorage.getItem('avatar')).toBe(user.avatar)
})

test('资料和用户列表头像仅显示后端支持的本地文件，非法地址回退到首字母', async () => {
  page = mount(AccountAvatar, {
    props: { name: 'alice' },
    global: { stubs: { ElAvatar: avatar, ElIcon: true } }
  })
  const image = page.get('[data-avatar]')
  for (const file of ['a.jpg', 'x.JpEg', 'ab_2-3.png', 'a.GIF', 'z'.repeat(128) + '.webp']) {
    const src = '/static/avatars/' + file
    await page.setProps({ src })
    expect(image.attributes('data-src')).toBe(src)
  }
  for (const src of [
    legacy, '//tracker.invalid/a.png', 'data:image/png;base64,AA==', 'blob:fixture', 'a.png',
    '/STATIC/avatars/a.png', '/static/avatars/../a.jpg', '/static/avatars/a%2Fb.jpg',
    '/static/avatars/a\\b.jpg', '/static/avatars/a.png?ref=x', '/static/avatars/a.gif#ref',
    '/static/avatars/.jpg', '/static/avatars/a.svg', '/static/avatars/a.b.jpg',
    '/static/avatars/a.png\n', '/static/avatars/' + 'a'.repeat(129) + '.png', ''
  ]) {
    await page.setProps({ src })
    expect(image.attributes('data-src'), src).toBeUndefined()
    expect(image.text()).toBe('A')
  }
})

test('保存邮箱时不清空或重写资料中未修改的旧头像地址', async () => {
  const profile = { code: 0, id: 'u', role: 'user', username: 'alice', status: 'enable', avatar: legacy, email: '', phone: '' }
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  request.post.mockImplementation(async (path, body) => {
    if (path === '/user/profile/get') return { ...profile }
    if (path === '/user/profile/update') {
      Object.assign(profile, body)
      return { code: 0 }
    }
    return { code: 0, list: [] }
  })
  page = shallowMount(Profile, { global: { plugins: await plugins() } })
  await flushPromises()
  expect(page.vm.profileForm.avatar).toBe(legacy)
  page.vm.profileFormRef = { validate: async () => true }
  page.vm.profileForm.email = 'alice@example.invalid'
  await page.vm.handleSaveProfile()
  const updates = request.post.mock.calls.filter(([path]) => path === '/user/profile/update')
  expect(updates.map(([, body]) => body)).toEqual([{ email: 'alice@example.invalid' }])
  expect(page.vm.profileForm.avatar).toBe(legacy)
  expect(user.avatar).toBe(legacy)
})
