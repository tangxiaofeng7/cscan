<template>
  <aside class="brand-preview" aria-labelledby="preview-heading">
    <header>
      <h2 id="preview-heading">{{ caption('preview') }}</h2>
      <div class="preview-switch" role="group" :aria-label="caption('preview')">
        <button v-for="screen in screens" :key="screen.key" type="button"
          :aria-pressed="current === screen.key" @click="current = screen.key">
          <component :is="screen.icon" :size="15" aria-hidden="true" />
          {{ $t(screen.label) }}
        </button>
      </div>
    </header>
    <div class="canvas">
      <div class="window" role="img" :aria-label="title">
        <div class="tab-bar">
          <div class="browser-tab">
            <img :src="logo" alt="" />
            <span>{{ title }}</span>
            <X :size="11" />
          </div>
          <Plus :size="13" />
        </div>
        <div v-if="current === 'login'" class="login-preview">
          <div class="banner">
            <div class="brand">
              <img :src="logo" alt="" />
              <span><BrandWordmark :title="title" :logo="logo" /></span>
            </div>
            <span>{{ $t('auth.loginTitle') }}</span>
          </div>
          <div class="login-fields">
            <strong>{{ $t('auth.welcomeBack') }}</strong>
            <div>{{ $t('auth.username') }}</div>
            <div>{{ $t('auth.password') }}</div>
            <div class="submit">{{ $t('auth.login') }}</div>
          </div>
        </div>
        <div v-else class="workspace-preview">
          <div class="sidebar">
            <div class="brand">
              <img :src="logo" alt="" />
              <span><BrandWordmark :title="title" :logo="logo" /></span>
            </div>
            <div v-for="item in nav" :key="item.label" class="nav-row">
              <component :is="item.icon" :size="15" />
              <span>{{ $t(item.label) }}</span>
            </div>
          </div>
          <div class="workspace-content">
            <div class="workspace-title"><PanelLeft :size="14" />{{ $t('navigation.dashboard') }}</div>
            <div class="skeleton">
              <i v-for="i in 3" :key="i"></i>
            </div>
          </div>
        </div>
      </div>
    </div>
  </aside>
</template>

<script setup>
import { ref } from 'vue'
import BrandWordmark from '@/components/common/BrandWordmark.vue'
import { useI18n } from 'vue-i18n'
import { Layers, LayoutGrid, ListChecks, LogIn, PanelLeft, Plus, X } from 'lucide-vue-next'

defineProps({
  title: { type: String, required: true },
  logo: { type: String, required: true }
})
const { t: caption } = useI18n({
  useScope: 'local',
  messages: { 'zh-CN': { preview: '实时预览' }, 'en-US': { preview: 'Live preview' } }
})
const current = ref('login')
const screens = [
  { key: 'login', label: 'auth.login', icon: LogIn },
  { key: 'dashboard', label: 'navigation.dashboard', icon: PanelLeft }
]
const nav = [
  { label: 'navigation.dashboard', icon: LayoutGrid },
  { label: 'navigation.assetManagement', icon: Layers },
  { label: 'navigation.taskManagement', icon: ListChecks }
]
</script>

<style scoped>
.brand-preview {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 16px;
  color: var(--ui-text);
}
header, button, .preview-switch, .brand, .tab-bar, .browser-tab, .nav-row, .workspace-title {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
header {
  justify-content: space-between;
  flex-wrap: wrap;
}
h2 { font-size: 18px; font-weight: 600; }
.preview-switch {
  padding: 3px;
  gap: 2px;
  border-radius: 8px;
  background: hsl(var(--muted));
}
button {
  gap: 6px;
  border: 0;
  padding: 7px 10px;
  border-radius: 6px;
  font: inherit;
  font-size: 13px;
  color: var(--ui-muted);
  background: transparent;
  cursor: pointer;
}
button[aria-pressed=true] {
  color: var(--ui-text);
  background: var(--ui-surface);
  box-shadow: 0 1px 4px #0001;
}
button:hover { color: var(--ui-text); }
.canvas {
  container-type: inline-size;
  flex: 1;
  display: grid;
  place-items: center;
  min-width: 0;
  padding: clamp(16px, 2.2vw, 36px);
  background: hsl(var(--muted));
  border: 1px solid var(--ui-border);
  border-radius: 12px;
}
.window {
  width: min(100%, 528px);
  min-width: 0;
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: 10px;
  box-shadow: 0 8px 24px -6px #0002, 0 1px 4px #00000008;
  overflow: hidden;
  font-size: clamp(10px, 2.4cqw, 12px);
}
.window span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.window :is(img, svg) { flex-shrink: 0; }
.tab-bar {
  background: hsl(var(--muted));
  padding: 6px 12px 0;
  border-bottom: 1px solid var(--ui-border);
  color: var(--ui-muted);
  gap: 5px;
}
.browser-tab {
  margin-right: 8px;
  background: var(--ui-surface);
  padding: 7px 10px;
  width: 45%;
  max-width: 190px;
  border-radius: 7px 7px 0 0;
  color: var(--ui-text);
}
.browser-tab span { flex: 1; }
.browser-tab img { width: 14px; height: 14px; }
.workspace-preview, .login-preview {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-height: clamp(180px, 49cqw, 260px);
}
.workspace-preview { grid-template-columns: 37% minmax(0, 1fr); background: var(--ui-bg); }
.brand { font-weight: 700; font-size: 1.25em; }
.brand img { width: 1.6em; height: 1.6em; object-fit: contain; }
.login-preview { grid-template-columns: 34% minmax(0, 1fr); }
.banner {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  gap: .85em;
  padding: 1em .5em;
  background: #101012;
  color: #fafafa;
}
.banner .brand { max-width: 100%; flex-direction: column; }
.banner .brand span { max-width: 100%; }
.banner img {
  width: 3em;
  height: 3em;
  padding: .45em;
  margin-block: 1.55em;
  background: var(--ui-surface);
  border-radius: 50%;
  box-shadow: 0 0 0 .7em #101012, 0 0 0 calc(.7em + 1px) #ffffff26, 0 0 0 1.35em #101012, 0 0 0 calc(1.35em + 1px) #ffffff1a;
}
.banner > span {
  font-size: .9em;
  white-space: normal;
  text-wrap: balance;
  overflow-wrap: anywhere;
  color: #b4b4bd;
}
.login-fields {
  display: flex;
  flex-direction: column;
  align-self: center;
  gap: .75em;
  color: var(--ui-muted);
  margin: 1.4em auto;
  width: min(82%, 19em);
  min-width: 0;
}
.login-fields > strong { font-size: 1.45em; color: var(--ui-text); }
.login-fields > div { border: 1px solid var(--ui-border); padding: .65em; border-radius: 4px; }
.login-fields .submit {
  background: var(--ui-primary);
  color: var(--el-color-primary-contrast, white);
  text-align: center;
  border-color: transparent;
}
.sidebar {
  min-width: 0;
  margin: .5em;
  padding: 1em .5em;
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: 6px;
}
.sidebar .brand { margin: 0 0 .6em 5%; }
.workspace-content { min-width: 0; }
.nav-row { color: var(--ui-muted); padding: .8em 6%; }
.nav-row:nth-child(2) { color: var(--ui-text); background: hsl(var(--muted)); border-radius: 6px; }
.workspace-title { background: var(--ui-surface); border-bottom: 1px solid var(--ui-border); padding: .75em 8%; }
.skeleton { margin: 12% 8%; display: grid; gap: 1em; }
.skeleton i { display: block; height: .8em; border-radius: 4px; background: var(--ui-border); }
.skeleton i:nth-child(1) { width: 76%; }
.skeleton i:nth-child(3) { width: 50%; }
@container (max-width: 360px) {
  .login-preview { grid-template-columns: minmax(0, 1fr); }
  .banner {
    align-items: stretch;
    padding: .75em;
    gap: 4px;
    background: var(--ui-surface);
    color: var(--ui-text);
    border-bottom: 1px solid var(--ui-border);
    text-align: left;
  }
  .banner .brand { flex-direction: row; }
  .banner img { padding: 0; margin: 0; box-shadow: none; border-radius: 0; width: 1.6em; height: 1.6em; }
  .banner > span { color: var(--ui-muted); }
  .workspace-preview { grid-template-columns: 46% minmax(0, 1fr); }
}
@container (max-width: 300px) {
  .browser-tab { width: 60%; gap: 5px; }
  .brand { font-size: 1em; gap: 4px; }
  .nav-row, .workspace-title { gap: 4px; }
  .login-fields { gap: 8px; padding: 7%; }
  .login-fields > strong { font-size: 1.2em; }
}
</style>
