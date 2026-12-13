import { createApp } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'

import App from './App.vue'
import router from './router'
import { i18n } from './i18n'
import { setLocaleProvider } from './api/client'
import { setUnauthorizedHandler } from './api/client'
import { useAuthStore } from './stores/auth'
import { useThemeStore } from './stores/theme'
import { permDirective } from './directives/perm'
import { installTelemetry, reportError } from './utils/telemetry'
import { setRuntimeModules } from './utils/modules'
import { publicModulesApi } from './api/system'

import 'element-plus/dist/index.css'
import './styles/index.scss'

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
app.use(i18n)

// 主题要在挂载前落到根节点：晚一帧就会先闪一下出厂配色。
// 这里读的是本机缓存，登录后由用户偏好对齐（见 auth.applyPreferences）。
useThemeStore(pinia).init()

// 请求层按当前界面语言发送协商头；用回调避免 api/client 与 i18n 循环依赖。
setLocaleProvider(() => i18n.global.locale.value)

// 令牌彻底失效（连刷新都失败）时统一回登录页
setUnauthorizedHandler(() => {
  const auth = useAuthStore(pinia)
  auth.reset()
  const current = router.currentRoute.value
  if (current.name !== 'login') {
    router.replace({ name: 'login', query: { redirect: current.fullPath } })
  }
})

// 组件渲染/watch 里的异常不会冒泡到 window.onerror，必须由框架钩子捕获。
// 两者都挂，覆盖「渲染期崩」与「回调里崩」。
app.config.errorHandler = (err, _instance, info) => {
  reportError('vue', err, info)
}
installTelemetry()

app.use(router)
app.use(ElementPlus)
app.directive('perm', permDirective)

/**
 * 挂载前取一次运行期模块清单。
 *
 * 为什么必须等它：全量二进制也能用 modules.enabled 裁模块，构建期清单只说明
 * "页面有没有打进产物"，不说明"这台服务器开没开"。不等这一步，页面会先按
 * 构建期清单渲染，再对后端没有的接口打一轮 404。
 *
 * 失败或超时不阻塞启动：保留构建期清单作为降级，登录页照常可用。
 */
async function loadRuntimeModules(): Promise<void> {
  try {
    const info = await Promise.race([
      publicModulesApi.list(),
      new Promise<null>((resolve) => setTimeout(() => resolve(null), 1500)),
    ])
    if (info) setRuntimeModules(info.modules)
  } catch {
    // 后端不可达时保持构建期清单；后续请求会各自报错，不在这里静默吞掉。
  }
}

async function bootstrap(): Promise<void> {
  await loadRuntimeModules()
  app.mount('#app')
}

void bootstrap()
