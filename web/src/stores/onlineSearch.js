import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { privateCacheRevision, sessionCache } from '@/utils/sessionPrivacy'

function loadFormFromStorage(cache) {
  try {
    const saved = cache.get()
    if (saved) {
      const parsed = JSON.parse(saved)
      return {
        source: parsed.source || 'fofa',
        query: parsed.query || '',
        page: 1,
        size: parsed.size || 50
      }
    }
  } catch { cache.remove() }
  return null
}

export const useOnlineSearchStore = defineStore('onlineSearch', () => {
  // Pinia 生命周期长于单次登录，登录批次变化后再绑定新的缓存。
  const formCache = computed(() => sessionCache('form'))
  const searchForm = ref(loadFormFromStorage(formCache.value) || {
    source: 'fofa',
    query: '',
    page: 1,
    size: 50
  })

  // 搜索结果
  const tableData = ref([])
  const total = ref(0)

  // 仅在本标签页保留当前登录批次的条件，不保存页码或结果。
  function persistForm() {
    const { source, query, size } = searchForm.value
    if (source === 'fofa' && !query && size === 50) return formCache.value.remove()
    formCache.value.set(JSON.stringify({ source, query, size }))
  }

  // 监听表单变化自动持久化
  watch(searchForm, () => persistForm(), { deep: true })
  watch(privateCacheRevision, clearState, { flush: 'sync' })

  // 保存搜索状态
  function saveState(form, data, totalCount) {
    searchForm.value = { ...form }
    tableData.value = data
    total.value = totalCount
  }

  // 清空状态
  function clearState() {
    searchForm.value = {
      source: 'fofa',
      query: '',
      page: 1,
      size: 50
    }
    tableData.value = []
    total.value = 0
  }

  return {
    searchForm,
    tableData,
    total,
    saveState,
    clearState
  }
})
