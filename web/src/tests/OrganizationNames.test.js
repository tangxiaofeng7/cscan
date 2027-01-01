import { expect, test, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import request from '@/api/request'
import { useRecordOrganizations } from '@/composables/useRecordOrganizations'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

test('51d845e 同名组织跨页归一化，短编号碰撞时改用完整编号', async () => {
  const rows = Array.from({ length: 101 }, (_, i) => ({ id: String(i), name: 'Group ' + i }))
  rows[0] = { id: '0000abcdef', name: 'Team  Ａ' }
  rows[100] = { id: '0001abcdef', name: 'team a' }
  request.post.mockResolvedValueOnce({ code: 0, list: rows.slice(0, 100), total: 101 })
    .mockResolvedValueOnce({ code: 0, list: rows.slice(100), total: 101 })
  const page = mount({ setup: useRecordOrganizations, template: '<div />' })
  try {
    await page.vm.loadOrganizations()
    const organizations = page.vm.organizations
    expect(organizations.map(row => row.id)).toEqual(rows.map(row => row.id))
    expect(organizations[0].name).toBe('Team  Ａ · 0000abcdef')
    expect(organizations[100].name).toBe('team a · 0001abcdef')
    expect(organizations[1].name).toBe('Group 1')
  } finally {
    page.unmount()
  }
})
