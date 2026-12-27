import { createApp } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import 'element-plus/dist/index.css'
import 'element-plus/theme-chalk/dark/css-vars.css'
import '@common-ui/styles/theme.css'
import App from './App.vue'
import router from './router'
import { createAddpI18n, useTheme } from '@common-ui'
import zhCnMessages from './i18n/zh-cn.json'
import enMessages from './i18n/en.json'

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.use(ElementPlus)
const { i18n, init: initI18n } = createAddpI18n({ moduleMessages: { 'zh-cn': zhCnMessages, en: enMessages }, listenToConsole: true })
app.use(i18n)
const { init: initTheme } = useTheme({ listenToConsole: true, storageKey: 'theme-mode' })
initTheme()
initI18n()
app.mount('#app')
