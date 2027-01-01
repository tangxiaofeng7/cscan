<template>
  <div class="target-switcher">
    <el-select
      :model-value="targetName ? targetId : undefined"
      filterable
      remote
      :remote-method="searchTargets"
      :loading="loading"
      :aria-label="$t('asset.targetView.switcherPlaceholder')"
      :placeholder="$t('asset.targetView.switcherPlaceholder')"
      class="switcher-select"
      popper-class="target-switcher-popper"
      @change="handleChange"
      @visible-change="handleVisible"
    >
      <template #prefix>
        <el-icon class="switcher-icon">
          <Sort />
        </el-icon>
      </template>
      <template #label>{{ targetName }}</template>
      <el-option
        v-for="opt in options"
        :key="opt.id"
        :value="opt.id"
        :label="opt.targetValue"
      >
        <div class="option-row">
          <el-icon v-if="opt.targetType === 'domain'" class="option-icon" color="#3b82f6">
            <MapLocation />
          </el-icon>
          <el-icon v-else class="option-icon" color="#f97316">
            <Monitor />
          </el-icon>
          <span class="option-value">{{ opt.targetValue }}</span>
          <el-icon v-if="opt.id === targetId" class="option-check" color="#67c23a">
            <Check />
          </el-icon>
        </div>
      </el-option>
      <template #empty>
        <div class="empty-tip" role="status">{{ loading ? $t('common.loading') : failed ? label('fetchFailed') : $t('asset.targetView.switcherNoMatch') }}</div>
      </template>
    </el-select>
    <div v-if="failed" role="alert" class="switch-error">
      {{ label('fetchFailed') }}
      <el-button link type="primary" @click="searchTargets(lastQuery, true)">{{ $t('asset.attackSurface.retry') }}</el-button>
    </div>
    <div v-else-if="emptyList" role="status" class="empty-tip">{{ $t('asset.targetView.switcherNoMatch') }}</div>
  </div>
</template>

<script setup>
import { onUnmounted, ref } from 'vue'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { successfulResponse } from '@/composables/useReadState'
import { useInventoryText } from '@/i18n/review-inventory'
import { Sort, Check, MapLocation, Monitor } from '@element-plus/icons-vue'
import { getAssetTargetList } from '@/api/asset'

const props = defineProps({
  targetId: { type: String, required: true },
  targetName: { type: String, default: '' },
})

const emit = defineEmits(['select'])

const options = ref([])
const loading = ref(false)
const failed = ref(false)
const emptyList = ref(false)
const label = useInventoryText()
let searchRequestSeq = 0
let lastQuery = ''

async function searchTargets(query, force = false) {
  lastQuery = query
  const seq = ++searchRequestSeq
  loading.value = true
  failed.value = false
  emptyList.value = false
  try {
    const res = await getAssetTargetList({
      page: 1,
      pageSize: 50,
      query: query || undefined,
      refresh: force || undefined,
    })
    if (seq !== searchRequestSeq) return
    // 响应拦截器返回 {code,msg,total,list}（顶层无 data 包裹）
    const payload = res?.data ?? res
    if (!successfulResponse(res) || !Array.isArray(payload?.list) || payload.list.some(item =>
      typeof item?.id !== 'string' || !item.id.trim() ||
      typeof item.targetValue !== 'string' || !item.targetValue.trim()
    )) throw new Error('Invalid target list')
    options.value = payload.list
    emptyList.value = !query && !payload.list.length
  } catch {
    if (seq !== searchRequestSeq) return
    failed.value = true
    options.value = []
  } finally {
    if (seq === searchRequestSeq) loading.value = false
  }
}

usePageRefresh(() => searchRequestSeq > 0 && searchTargets(lastQuery, true))

function handleVisible(visible) {
  if (visible && !loading.value && options.value.length === 0) {
    searchTargets('')
  }
}

function handleChange(id) {
  if (id && id !== props.targetId) {
    emit('select', id)
  }
}

onUnmounted(() => {
  searchRequestSeq += 1
})
</script>

<style scoped lang="scss">
.target-switcher {
  width: 260px;
  max-width: 100%;

  .switcher-select {
    width: 100%;

    :deep(.el-input__wrapper) {
      font-weight: 600;
      font-size: 16px;
    }
  }

  .switcher-icon {
    color: var(--el-text-color-secondary);
  }
}

.option-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;

  .option-icon {
    flex-shrink: 0;
  }

  .option-value {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .option-check {
    flex-shrink: 0;
  }
}

.empty-tip {
  padding: 12px;
  text-align: center;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.switch-error { font-size: 13px; color: var(--ui-text); overflow-wrap: anywhere; }
</style>
