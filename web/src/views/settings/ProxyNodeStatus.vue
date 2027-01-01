<template>
  <div class="node-status">
    <el-tooltip v-if="status?.error" :content="status.error" placement="top">
      <el-tag type="danger" size="small">{{ text('unusable') }}</el-tag>
    </el-tooltip>
    <el-tag v-else :type="status?.ok ? 'success' : 'info'" size="small">
      {{ text(status?.ok ? 'usable' : 'unchecked') }}
    </el-tag>
    <template v-if="status?.ok">
      <p v-for="link in checkLinks(status)" :key="link.key" :title="link.error">{{ describe(link) }}</p>
    </template>
    <p v-else-if="status">{{ formatResultTime(status.checkedAt) }}</p>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { formatResultTime } from '@/components/asset/targetViewUtils'
import messages from './proxyMessages'
import { checkLinks } from './proxyLinks'

defineProps({ status: { type: Object, default: undefined } })
const { t: text } = useI18n({ useScope: 'local', messages })

// describe 一条链路一行：名称、耗时与该地区的出口；不可达时只写名称，原因放在 title 里。
function describe(link) {
  const label = link.key ? text(link.key) + ' ' : ''
  if (!link.ok) return label + text('linkUnreachable')
  return label + text('latency', { ms: link.latencyMs }) +
    (link.exitIp ? ` · ${link.exitIp}${link.region ? ` (${link.region})` : ''}` : '')
}
</script>

<style scoped>
.node-status { display: grid; gap: 4px; justify-items: start; }
p { margin: 0; font-size: 12px; color: var(--ui-muted); line-height: 1.5; overflow-wrap: anywhere; }
</style>
