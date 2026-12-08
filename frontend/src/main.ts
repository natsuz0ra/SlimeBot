import { createApp } from 'vue'
import '@fontsource-variable/geist'
import '@fontsource-variable/jetbrains-mono'
import './styles/index.css'
import App from './App.vue'

import { createPinia } from 'pinia'
import router from './router'
import { i18n } from './i18n'
import { initializeDelegatedTooltips, tooltipDirective } from './directives/tooltip'

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.use(i18n)
app.directive('tooltip', tooltipDirective)
app.onUnmount(initializeDelegatedTooltips())
app.mount('#app')
