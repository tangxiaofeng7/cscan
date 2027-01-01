<template>
  <footer class="version-bar">
    <span>{{ $t('dashboard.currentVersion') }} <strong>{{ currentVersion }}</strong></span>
    <button type="button" class="check-version" :disabled="versionLoading" @click="loadLatestVersion">
      {{ $t(versionLoading ? 'dashboard.versionLoading' : 'dashboard.checkOnline') }}
    </button>
    <span role="status" aria-live="polite">
      <template v-if="checked && !versionLoading">
        {{ $t('dashboard.latestVersion') }}
        <a :href="VERSION_SOURCE_URL" target="_blank" rel="noopener noreferrer">
          {{ latestVersion || $t('dashboard.versionUnavailable') }}
        </a>
        <el-tag v-if="latestVersion" :type="versionStatus.type" size="small">
          {{ $t(versionStatus.label) }}
        </el-tag>
      </template>
    </span>
  </footer>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
let isComponentAlive = true
// Only consider successful runs of the three-image workflow. A branch tip
// can be newer than the last published release.
const VERSION_SOURCE_URL = 'https://github.com/tangxiaofeng7/cscan/actions/workflows/build-images.yml'
const completedBuilds = 'https://api.github.com/repos/tangxiaofeng7/cscan/actions/workflows/build-images.yml/runs?event=push&status=success&per_page=1'
const currentVersion = __APP_VERSION__
const latestVersion = ref('')
const versionLoading = ref(false)
const checked = ref(false)
let versionAbortController = null
let versionLoadGeneration = 0

const versionPattern = /^v?\d{1,9}(?:\.\d{1,9}){1,3}$/i

function compareVersions(left, right) {
  if (!versionPattern.test(left) || !versionPattern.test(right)) return null
  const parts = value => value.replace(/^v/i, '').split('.').map(Number)
  const a = parts(left)
  const b = parts(right)
  for (let i = 0; i < Math.max(a.length, b.length); i += 1) {
    const diff = (a[i] ?? 0) - (b[i] ?? 0)
    if (diff !== 0) return diff
  }
  return 0
}

const versionStatus = computed(() => {
  const diff = compareVersions(latestVersion.value, currentVersion)
  if (diff === null) return { type: 'info', label: 'dashboard.versionNotComparable' }
  if (diff < 0) return { type: 'info', label: 'dashboard.versionAhead' }
  if (diff > 0) return { type: 'warning', label: 'dashboard.versionUpdateAvailable' }
  return { type: 'success', label: 'dashboard.versionUpToDate' }
})

async function loadLatestVersion() {
  if (versionLoading.value || !isComponentAlive) return
  const generation = ++versionLoadGeneration
  const previousController = versionAbortController
  versionAbortController = null
  previousController?.abort()

  const ownsLoad = () => isComponentAlive && generation === versionLoadGeneration
  if (!ownsLoad()) return

  versionLoading.value = true
  try {
    const controller = new AbortController()
    versionAbortController = controller
    const timeout = setTimeout(() => controller.abort(), 10000)
    const options = { cache: 'no-store', credentials: 'omit', referrerPolicy: 'no-referrer', signal: controller.signal }
    try {
      latestVersion.value = ''
      const builds = await fetch(completedBuilds, options)
      if (!ownsLoad() || !builds.ok) return
      const run = (await builds.json())?.workflow_runs?.[0]
      if (!ownsLoad() || run?.conclusion !== 'success' || run.event !== 'push' ||
          !['main', 'master'].includes(run.head_branch) || !/^[0-9a-f]{40}$/.test(run.head_sha)) return
      for (const url of [
        `https://raw.githubusercontent.com/tangxiaofeng7/cscan/${run.head_sha}/VERSION`,
        `https://cnb.cool/txf7/cscan/-/git/raw/${run.head_sha}/VERSION`
      ]) {
        if (!ownsLoad() || controller.signal.aborted) return
        try {
          const response = await fetch(url, options)
          if (!response.ok) continue
          const version = (await response.text()).trim()
          if (!ownsLoad() || controller.signal.aborted) return
          if (versionPattern.test(version)) {
            latestVersion.value = version
            return
          }
        } catch {
          // A mirror may serve the same immutable commit. Never fall back to main.
        }
      }
    } finally {
      clearTimeout(timeout)
      if (ownsLoad()) versionAbortController = null
    }
  } catch (err) {
    if (!ownsLoad()) return
    if (err?.name !== 'AbortError') console.warn('[Dashboard] latest version unavailable:', err)
    latestVersion.value = ''
  } finally {
    if (ownsLoad()) {
      versionLoading.value = false
      checked.value = true
    }
  }
}

onBeforeUnmount(() => {
  isComponentAlive = false
  versionAbortController?.abort()
})
</script>

<style scoped>
.version-bar { display: flex; flex-wrap: wrap; gap: 12px; font-size: 12px; color: var(--ui-muted); align-items: center; justify-content: center; }
.version-bar a, .check-version { color: var(--ui-primary); }
.check-version { font: inherit; border: 0; background: transparent; padding: 6px 2px; cursor: pointer; text-decoration: underline; text-underline-offset: 3px; }
.check-version:disabled { cursor: wait; }
.version-bar [role=status]:empty { display:none; }
</style>
