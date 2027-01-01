<template>
  <el-config-provider :locale="currentElLocale">
    <FeedbackHost />
    <el-result v-if="sessionChanged" class="session-changed" icon="warning"
      :title="$t('auth.tabChanged')" :sub-title="$t('auth.pageCleared')" role="alert">
      <template #extra>
        <a href="/dashboard">{{ $t('auth.reopenConsole') }}</a>
      </template>
    </el-result>
    <el-result v-else-if="accessLost" class="access-lost" icon="warning" role="alert"
      :title="$t(!user.token ? 'auth.sessionExpired' : user.menuUnavailable ? 'auth.checkUnavailable' : 'auth.accessChanged')">
      <template #extra>
        <el-button v-if="user.token && user.menuUnavailable" @click="refreshPermissions">{{ $t('readState.retry') }}</el-button>
        <a v-if="user.token" href="/profile">{{ $t('auth.personalCenter') }}</a>
        <a v-else href="/login">{{ $t('auth.login') }}</a>
      </template>
    </el-result>
    <router-view v-else />
  </el-config-provider>
</template>

<script setup>
import FeedbackHost from './components/common/FeedbackHost.vue'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessageBox, ElNotification } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { useRoute, useRouter } from 'vue-router'
import { canEnterRoute } from './router'
import { useThemeStore } from './stores/theme'
import { useUserStore } from './stores/user'
import { useTableAccessibility } from './composables/useTableAccessibility'
import { i18n } from './i18n'
import zhCn from 'element-plus/dist/locale/zh-cn.mjs'
import enUs from 'element-plus/dist/locale/en.mjs'

const router = useRouter()
const route = useRoute()
const theme = useThemeStore()
const user = useUserStore()
useTableAccessibility()
const sessionChanged = ref(false)
const accessLost = computed(() => !!route.name && route.meta.requiresAuth !== false &&
  (!user.token || !canEnterRoute(user, route)))

function closeOverlays() {
  ElMessageBox.close()
  feedback.closeAll()
  ElNotification.closeAll()
}
// 即使旧表单的离开守卫拒绝跳转，也不能继续展示已无权查看的内容。
watch(() => user.loginRevision, feedback.closeAll, { flush: 'sync' })
watch(accessLost, lost => { if (lost) closeOverlays() }, { flush: 'sync' })

// 其他标签页已退出或重新登录。只清理本页，不清除新账号的登录信息，也不重发旧查询。
function checkLogin() {
  if (sessionChanged.value) return
  if (user.token ? user.isCurrentLogin() : !localStorage.getItem('token')) return
  sessionChanged.value = true
  user.forgetSession()
  closeOverlays()
}
let permissionRefresh
function refreshPermissions() {
  checkLogin()
  if (sessionChanged.value || !user.token || !user.userId || (!user.managedPaths?.length && !user.menuUnavailable) || permissionRefresh) return
  permissionRefresh = user.syncMenus().finally(() => { permissionRefresh = null })
}
function retryAccess(event) {
  if (accessLost.value && user.menuUnavailable && event.altKey && !event.ctrlKey && !event.metaKey &&
    event.key.toLowerCase() === 'r') {
    event.preventDefault()
    refreshPermissions()
  }
}
// The layout checks permissions on entry. Re-check subsequent page changes
// and returning tabs without reloading the current user's editor.
watch(() => route.path, (_, previous) => {
  if (previous !== '/login' && previous !== '/' && route.meta.requiresAuth !== false) refreshPermissions()
})
onMounted(() => {
  checkLogin()
  window.addEventListener('storage', checkLogin)
  window.addEventListener('focus', refreshPermissions)
  window.addEventListener('pageshow', checkLogin)
  window.addEventListener('keydown', retryAccess)
})
onBeforeUnmount(() => {
  window.removeEventListener('storage', checkLogin)
  window.removeEventListener('focus', refreshPermissions)
  window.removeEventListener('pageshow', checkLogin)
  window.removeEventListener('keydown', retryAccess)
})
watch(() => theme.preview, enabled => {
  if (!enabled && route.query.preview === 'fantastic') {
    const query = { ...route.query }
    delete query.preview
    router.replace({ query, hash: route.hash })
  }
})

// 根据当前 i18n 语言动态切换 Element Plus 语言包，避免刷新页面
const currentElLocale = computed(() =>
  i18n.global.locale.value === 'zh-CN' ? zhCn : enUs
)
</script>

<style>
.session-changed, .access-lost {
  min-height: 100dvh;
  background: var(--ui-surface);
}
.session-changed a, .access-lost a { color: var(--ui-text); text-decoration: underline; }

html, body, #app {
  height: 100%;
  margin: 0;
  padding: 0;
}

/* 路由懒加载顶部进度条 */
.app-route-loading::before {
  content: '';
  position: fixed;
  top: 0;
  left: 0;
  width: 100%;
  height: 3px;
  background: linear-gradient(90deg, var(--el-color-primary, #409eff), var(--el-color-primary-light-3, #79bbff), var(--el-color-primary, #409eff));
  background-size: 200% 100%;
  animation: route-loading-slide 1.2s ease-in-out infinite;
  z-index: 99999;
}

@keyframes route-loading-slide {
  0% { background-position: 200% 0; }
  100% { background-position: -200% 0; }
}
</style>

