import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { clearTaskFilters, readTaskFilters, saveTaskFilters, taskListQuery, unavailableTaskFilters } from '@/utils/taskListQuery'

export function useTaskListFilters(user, blocked, reload) {
  const route = useRoute()
  const router = useRouter()
  const pagination = reactive({ page: 1, pageSize: 20, total: 0 })
  const archiveView = ref(false)
  const searchName = ref('')
  const filterName = ref('')
  const filterStatus = ref('')
  const filterOrg = ref('')
  const filterTags = ref([])
  const filterRef = ref('')
  const filterNotice = ref('')
  const namePending = computed(() => searchName.value.trim() !== filterName.value)
  const hasFilters = computed(() => !!(filterName.value || filterOrg.value || filterStatus.value || filterTags.value.length))
  const params = computed(() => {
    const query = { archived: archiveView.value, page: pagination.page, pageSize: pagination.pageSize }
    if (filterName.value) query.name = filterName.value
    if (filterStatus.value) query.status = filterStatus.value
    if (filterOrg.value) query.orgId = filterOrg.value
    if (filterTags.value.length) query.tags = [...filterTags.value]
    return query
  })
  const listQuery = computed(() => taskListQuery({
    archived: archiveView.value ? '1' : '', page: String(pagination.page), pageSize: String(pagination.pageSize),
    status: filterStatus.value, filters: filterRef.value
  }))

  function restore(query) {
    const saved = readTaskFilters(user, query.filters)
    const missing = query.filters && !saved
    filterNotice.value = missing ? 'task.lostFilters' : ''
    filterRef.value = saved ? query.filters : ''
    searchName.value = filterName.value = saved?.name || ''
    filterOrg.value = saved?.orgId || ''
    filterTags.value = saved?.tags || []
    filterStatus.value = query.status || ''
    archiveView.value = query.archived === '1'
    pagination.page = missing ? 1 : Number(query.page || 1)
    pagination.pageSize = Number(query.pageSize || 20)
  }

  function syncLocation() {
    if (route.path !== '/task' || blocked.value) return
    const query = { ...listQuery.value }
    if (route.query.preview === 'fantastic') query.preview = 'fantastic'
    if (JSON.stringify(route.query) !== JSON.stringify(query)) router.replace({ path: '/task', query })
  }

  function applyFilters() {
    const name = filterName.value
    const orgId = filterOrg.value
    const tags = filterTags.value
    filterRef.value = saveTaskFilters(user, { name, orgId, tags })
    const temporary = !filterRef.value && (name || tags.length || orgId)
    // 无法持久化时保留一个永远不会命中本地快照的引用，返回时必须提示并回到首页。
    if (temporary) filterRef.value = unavailableTaskFilters
    filterNotice.value = temporary ? 'task.temporaryFilters' : ''
    return changePage(1)
  }
  function applyName() {
    searchName.value = filterName.value = searchName.value.trim()
    return applyFilters()
  }
  function resetFilters() {
    searchName.value = filterName.value = filterOrg.value = filterStatus.value = ''
    filterTags.value = []
    return applyFilters()
  }
  function changeSize(size) {
    pagination.pageSize = size
    return changePage(1)
  }
  function changePage(page) {
    pagination.page = page
    syncLocation()
    return reload()
  }
  function forgetFilters() {
    clearTaskFilters()
    restore({})
  }

  if (blocked.value) forgetFilters()
  else restore(taskListQuery(route.query))
  watch(() => route.query, raw => {
    if (route.path !== '/task' || blocked.value) return
    const query = taskListQuery(raw)
    if (JSON.stringify(query) === JSON.stringify(listQuery.value)) return
    restore(query)
    if (filterNotice.value) syncLocation()
    reload()
  })

  return {
    pagination, archiveView, searchName, filterStatus, filterOrg, filterTags, filterNotice, namePending, hasFilters,
    params, listQuery, applyName, applyFilters, resetFilters, changePage, changeSize, forgetFilters, syncLocation
  }
}
