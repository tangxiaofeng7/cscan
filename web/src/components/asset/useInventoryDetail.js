import { onBeforeUnmount, ref, watch } from 'vue'

// 先在抽屉里展示列表摘要。关闭、切换记录或退出页面后忽略在途的详情响应。
export function useInventoryDetail(loadDetail) {
  const detailVisible = ref(false)
  const currentDetail = ref({})
  const detailError = ref('')
  let sequence = 0
  watch(detailVisible, open => {
    if (!open) ++sequence
  }, { flush: 'sync' })
  onBeforeUnmount(() => { ++sequence })

  async function showDetail(row) {
    const seq = ++sequence
    detailError.value = ''
    currentDetail.value = row
    detailVisible.value = true
    if (row.request || row.response || !row.id) return

    try {
      const res = await loadDetail({ id: row.id })
      if (seq !== sequence) return
      if (res?.code !== 0 || res.data?.id !== row.id) throw res
      currentDetail.value = res.data
    } catch (error) {
      if (seq !== sequence) return
      if ([401, 403].includes(error?.response?.status ?? error?.code)) {
        currentDetail.value = { id: row.id }
        detailError.value = 'forbidden'
      } else {
        detailError.value = 'failed'
      }
    }
  }

  return { currentDetail, detailVisible, detailError, showDetail }
}
