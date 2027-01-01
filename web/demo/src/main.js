import { createApp } from 'vue'
import { createI18n } from 'vue-i18n'
import './style.css'
import App from './App.vue'

const app = createApp(App)
app.use(
  createI18n({
    legacy: false,
    locale: 'zh-CN',
    fallbackLocale: 'zh-CN',
    messages: __DEMO_MESSAGES__
  })
)
// MetricCard uses $router.push. The demo resolves local hash changes in App.vue.
app.config.globalProperties.$router = {
  push(page) {
    location.hash = '/' + page
  }
}
app.mount('#app')
