import { computed, onBeforeUnmount, ref } from 'vue'
import request from '@/api/request'
import { successfulResponse } from '@/composables/useReadState'
import { isAccessIssue, readIssue } from '@/utils/taskRead'

// 旧记录可能只在大小写、全半角或连续空格上有差异。取齐分页后再按组处理，
// 默认取编号末六位，发生碰撞时显示完整编号。
function distinguishOrganizations(items) {
  const groups = new Map()
  const key = item => item.name.normalize('NFKC').trim().replace(/\s+/gu, ' ').toUpperCase().toLowerCase()
  for (const item of items) {
    const name = key(item)
    if (!groups.has(name)) groups.set(name, [])
    groups.get(name).push(item.id.slice(-6))
  }
  return items.map(item => {
    const ids = groups.get(key(item))
    if (ids.length === 1) return item
    const id = new Set(ids).size === ids.length ? item.id.slice(-6) : item.id
    return { ...item, name: `${item.name} · ${id}` }
  })
}

// 组织清单要整批核对。刷新失败时保留已经选中的显示名，但不能据此作出新的选择。
export function useRecordOrganizations() {
  const organizations = ref([])
  const loadingOrgs = ref(false)
  const orgsUnavailable = ref(false)
  const enabledOrgs = computed(() => organizations.value.filter(org => org.status === 'enable'))
  let sequence = 0

  function resetOrganizations() {
    ++sequence
    organizations.value = []
    orgsUnavailable.value = loadingOrgs.value = false
  }
  onBeforeUnmount(resetOrganizations)

  async function loadOrganizations() {
    const seq = ++sequence
    loadingOrgs.value = true
    orgsUnavailable.value = false
    try {
      const options = new Map()
      let total
      const pageSize = 100
      for (let page = 1; ; page++) {
        const res = await request.post('/organization/list', { page, pageSize })
        if (seq !== sequence) return
        if (!successfulResponse(res)) throw res?.code === 0 ? res.data : res
        if (!Array.isArray(res.list)) throw new Error('Invalid organization list')
        const count = res.total ?? (page === 1 && res.list.length < pageSize ? res.list.length : null)
        if (!Number.isSafeInteger(count) || count < 0 || (total != null && total !== count) ||
            res.list.length !== Math.min(pageSize, count - options.size)) throw new Error('Incomplete organization page')
        total = count
        for (const item of res.list) {
          if (!item?.id || !item.name || options.has(item.id)) throw new Error('Invalid organization')
          options.set(item.id, item)
        }
        if (options.size === total) break
      }
      organizations.value = distinguishOrganizations([...options.values()])
    } catch (error) {
      if (seq !== sequence) return
      if (isAccessIssue(readIssue(error))) organizations.value = []
      orgsUnavailable.value = true
    } finally {
      if (seq === sequence) loadingOrgs.value = false
    }
  }

  return { organizations, enabledOrgs, loadingOrgs, orgsUnavailable, loadOrganizations, resetOrganizations }
}
