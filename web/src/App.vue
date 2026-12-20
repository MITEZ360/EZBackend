<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElConfigProvider } from 'element-plus'
import { currentLocale, elementLocale } from '@/i18n'
import { applyDocumentTitle } from '@/router'
import { applyFavicon } from '@/utils/branding'
import { useEnvironmentStore } from '@/stores/environment'
import { useThemeStore } from '@/stores/theme'

// 包一层 ConfigProvider，语言切换时 Element Plus 内置文案（分页/日期/空态等）同步更新。
const locale = computed(() => elementLocale())
const route = useRoute()

// 环境标识是公开接口：登录页也要按环境配色与显示环境名，所以在这里拉一次。
// 系统默认外观同样是公开配置，登录前就要生效（登录页也吃这层配色）。
const env = useEnvironmentStore()
const theme = useThemeStore()
onMounted(() => {
  env.loadCurrent()
  theme.loadSystemDefault()
})

// 语言变化时重建页面组件：保证非响应式的静态表格配置、表单规则等也跟随新语言。
// 用当前语言作为 key，配合下方的 document.title 同步完成整页文案刷新。
watch(currentLocale, (value) => {
  applyDocumentTitle(route.meta.title as string | undefined)
  document.documentElement.lang = value
}, { immediate: true })

// 站点名来自公开环境接口，晚于首屏到达；到达后补刷一次标题。
watch(() => env.siteName, () => {
  applyDocumentTitle(route.meta.title as string | undefined)
})

// 站点图标同样晚于首屏到达：配置后在标签页立即切换，清空后回落内置图标。
watch(
  () => env.siteIcon,
  (icon) => applyFavicon(icon),
  { immediate: true },
)
</script>

<template>
  <el-config-provider :locale="locale">
    <router-view v-slot="{ Component }">
      <transition name="fade" mode="out-in">
        <component :is="Component" :key="currentLocale()" />
      </transition>
    </router-view>
  </el-config-provider>
</template>
