import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { environmentApi } from '@/api/environment'
import { useThemeStore } from '@/stores/theme'
import type { EnvPublic, EnvRow } from '@/api/types'

/**
 * 环境标识与切换清单。
 *
 * 两段数据来源不同，加载时机也不同：
 *
 *   - `current` 是公开接口，登录页就要用（页头徽标、登录卡片配色），
 *     App 挂载即拉一次；
 *   - `list` 要登录后才可见（里面是内网地址），进入布局后再拉，
 *     没有 `system:env:list` 权限的用户也能拿到——切换环境是通用能力。
 */
export const useEnvironmentStore = defineStore('environment', () => {
  const current = ref<EnvPublic | null>(null)
  const list = ref<EnvRow[]>([])
  const currentLoaded = ref(false)
  const listLoaded = ref(false)
  const loading = ref(false)

  /** 页头徽标文案：拿不到时退回环境标识本身 */
  const label = computed(() => current.value?.name || current.value?.env || '')
  const color = computed(() => current.value?.color || '')
  /** 站点显示名（参数配置的 site.name，缺省回落 app.name）：页面标题与登录页/侧栏品牌名共用 */
  const siteName = computed(() => (current.value?.siteName ?? '').trim())
  /** 站点图标（配置中心基础信息的 app.icon）：侧栏、登录页品牌与浏览器标签页共用 */
  const siteIcon = computed(() => (current.value?.icon ?? '').trim())

  /** 除本环境外还有几个可跳转目标，决定页头是否显示下拉箭头 */
  const switchable = computed(() => list.value.filter((e) => !e.current && e.url))

  async function loadCurrent(force = false) {
    if (currentLoaded.value && !force) return
    const theme = useThemeStore()
    try {
      current.value = await environmentApi.current()
      currentLoaded.value = true
      // 环境色只作用于徽标与色带，并在用户没选主题色时充当品牌色兜底。
      theme.setEnvColor(current.value.color)
    } catch {
      // 公开接口失败不影响使用：徽标留空，配色用默认品牌色。
      theme.setEnvColor('')
    }
  }

  async function loadList(force = false) {
    if (listLoaded.value && !force) return
    loading.value = true
    try {
      list.value = await environmentApi.switchable()
      listLoaded.value = true
    } finally {
      loading.value = false
    }
  }

  /** 设置页增删改后同步页头下拉，不必刷新页面 */
  function invalidate() {
    listLoaded.value = false
    currentLoaded.value = false
  }

  /** 跨环境跳转：不同源，登录态不共享，只能整站打开 */
  function jumpTo(row: EnvRow) {
    if (!row.url) return
    window.open(row.url, '_blank', 'noopener')
  }

  return {
    current, list, currentLoaded, listLoaded, loading,
    label, color, siteName, siteIcon, switchable,
    loadCurrent, loadList, invalidate, jumpTo,
  }
})
