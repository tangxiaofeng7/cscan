<template>
  <div ref="root" :class="type === 'severity' ? 'ring-plot' : 'plot'" role="img" :aria-label="description"></div>
</template>

<script>
import { init, graphic, use } from 'echarts/core'
import { BarChart, LineChart, PieChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'

use([BarChart, LineChart, PieChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])
</script>

<script setup>
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useThemeStore } from '@/stores/theme'

const props = defineProps({
  type: { type: String, required: true },
  rows: { type: Array, required: true },
  bars: Boolean,
  // type 为 series 时：keys 是每行里画成曲线的字段，labels 是字段到图例文字的映射。
  keys: { type: Array, default: undefined },
  labels: { type: Object, default: undefined }
})
const { t, locale } = useI18n()
const theme = useThemeStore()
const root = ref()
const reduced = window.matchMedia('(prefers-reduced-motion: reduce)')
let chart, observer, resizeFrame
const colors = ['#407bff', '#29c7b1', '#9071ff', '#ffb547', '#fa6b7b', '#54baf2', '#6571b8', '#ec82be']
const trendColors = { completed: '#3979ff', taskSuccess: '#3979ff', taskLegacyCompleted: '#8290a7', partiallyCompleted: '#d99a15', failed: '#ef536b' }
const trendKeys = computed(() => props.keys || Object.keys(trendColors).filter(key => Object.hasOwn(props.rows[0] || {}, key)))
const isTrend = computed(() => props.type === 'trend' || props.type === 'series')
const seriesLabel = key => props.labels?.[key] ?? t('dashboard.' + key)
const seriesColor = key => props.keys ? colors[trendKeys.value.indexOf(key) % colors.length] : trendColors[key]
const description = computed(() => props.rows.map(row => isTrend.value
  ? [row.name, ...trendKeys.value.map(key => seriesLabel(key) + ' ' + (row[key] ?? t('dashboard.unavailable')))].join(' ')
  : row.name + ' ' + row.count).join(', '))

function trendOption(muted, border) {
  const series = trendKeys.value.map(key => {
    const color = seriesColor(key)
    return {
      id: key,
      name: seriesLabel(key),
      type: props.bars ? 'bar' : 'line',
      data: props.rows.map(item => item[key]),
      smooth: .32,
      smoothMonotone: 'x',
      symbol: 'circle',
      symbolSize: 7,
      showSymbol: false,
      barMaxWidth: 26,
      lineStyle: { color, width: 3 },
      itemStyle: { color, borderRadius: [4, 4, 0, 0] },
      areaStyle: {
        color: new graphic.LinearGradient(0, 0, 0, 1, [
          { offset: 0, color: color + '60' }, { offset: 1, color: color + '03' }
        ])
      }
    }
  })
  const seriesCount = trendKeys.value.length
  return {
    legend: seriesCount > 1
      ? { type: 'scroll', left: 0, right: 0, top: 0, itemWidth: 9, itemHeight: 9, icon: 'circle', itemGap: 14, textStyle: { color: muted } }
      : undefined,
    grid: { left: 4, right: 20, bottom: 4, top: seriesCount > 1 ? 46 : 12, containLabel: true },
    xAxis: {
      type: 'category', boundaryGap: props.bars, data: props.rows.map(row => row.name),
      axisTick: { show: false }, axisLine: { show: false },
      axisLabel: { color: muted, margin: 14, hideOverlap: true }
    },
    yAxis: {
      type: 'value', splitNumber: 4, minInterval: 1, axisLabel: { color: muted, margin: 12 },
      splitLine: { lineStyle: { color: border, type: 'dashed' } }
    },
    series
  }
}

function option() {
  const style = getComputedStyle(root.value)
  const muted = style.getPropertyValue('--ui-muted')
  const border = style.getPropertyValue('--ui-border')
  const surface = style.getPropertyValue('--ui-surface')
  const text = style.color
  const axis = ['trend', 'ports', 'series'].includes(props.type)
  const common = {
    animation: !reduced.matches,
    animationDuration: 550,
    animationDurationUpdate: 350,
    color: colors,
    tooltip: {
      confine: true, trigger: axis ? 'axis' : 'item', renderMode: 'richText',
      backgroundColor: surface, borderColor: border, textStyle: { color: text, fontSize: 12 }
    }
  }
  if (isTrend.value) return { ...common, ...trendOption(muted, border) }
  if (props.type === 'severity') {
    return {
      ...common,
      series: [{
        type: 'pie',
        radius: ['69%', '94%'],
        label: { show: false },
        stillShowZeroSum: false,
        showEmptyCircle: true,
        emptyCircleStyle: { color: border },
        emphasis: { scaleSize: 3 },
        itemStyle: { borderColor: surface, borderWidth: 1 },
        data: props.rows.filter(row => row.count > 0).map(row => ({
          name: row.name, value: row.count, itemStyle: { color: row.color }
        }))
      }]
    }
  }
  if (props.type === 'ports') {
    const ports = [...props.rows].sort((a, b) => a.count - b.count).slice(-10)
    return {
      ...common,
      grid: { left: 0, right: 54, bottom: 0, top: 0, containLabel: true },
      xAxis: { type: 'value', show: false },
      yAxis: { type: 'category', data: ports.map(item => item.name), axisLine: { show: false }, axisTick: { show: false }, axisLabel: { color: muted } },
      series: [{
        type: 'bar', data: ports.map(item => item.count), barWidth: 8, showBackground: true,
        backgroundStyle: { color: border, borderRadius: 5 },
        itemStyle: { borderRadius: 5, color: new graphic.LinearGradient(0, 0, 1, 0, [{ offset: 0, color: '#467cff' }, { offset: 1, color: '#70caff' }]) },
        label: { show: true, position: 'right', color: text, fontSize: 11 }
      }]
    }
  }
  const rose = props.type === 'apps'
  return {
    ...common,
    legend: {
      type: 'scroll', bottom: 0, icon: 'circle', itemHeight: 9, itemWidth: 9,
      textStyle: { color: muted, width: 100, overflow: 'truncate' }, pageTextStyle: { color: muted }
    },
    series: [{
      type: 'pie', center: ['50%', '43%'], radius: [rose ? '12%' : '47%', '78%'],
      roseType: rose ? 'area' : false, label: { show: false },
      itemStyle: { borderRadius: 4, borderColor: surface, borderWidth: 2 },
      data: props.rows.slice(0, 8).map(item => ({ name: item.name, value: item.count }))
    }]
  }
}
function render() {
  if (!chart) return
  const options = option()
  // Data marks expose tooltips only. Leave interactive legends unchanged.
  for (const series of options.series) series.cursor = 'default'
  // 版本切换时移除已失效的合计或分项曲线，保留图例显隐和翻页位置。
  chart.setOption(options, isTrend.value ? { replaceMerge: ['series'] } : undefined)
}
watch([() => props.rows, () => props.bars, () => theme.isDark, () => theme.themeStyle, locale], render, { flush: 'post' })
onMounted(() => {
  chart = init(root.value)
  render()
  observer = new ResizeObserver(() => {
    if (resizeFrame != null) return
    resizeFrame = requestAnimationFrame(() => {
      resizeFrame = undefined
      if (!chart || !root.value?.clientWidth || !root.value.clientHeight) return
      if (chart.getWidth() !== root.value.clientWidth || chart.getHeight() !== root.value.clientHeight) {
        chart.resize()
      }
    })
  })
  observer.observe(root.value)
  reduced.addEventListener('change', render)
})
onBeforeUnmount(() => {
  reduced.removeEventListener('change', render)
  observer?.disconnect()
  if (resizeFrame != null) cancelAnimationFrame(resizeFrame)
  chart?.dispose()
  chart = null
})
</script>

<style scoped>
.plot { height: var(--plot-height); min-width: 0; }
.ring-plot { position: absolute; inset: 0; }
</style>
