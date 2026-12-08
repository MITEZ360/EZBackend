import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { authApi } from '@/api/auth'
import { tokenStore } from '@/api/client'
import {
  DEFAULT_THEME,
  FACTORY_BRAND,
  normalizeTheme,
  applyTheme,
  parseThemeJSON,
  readTheme,
  themeEquals,
  writeTheme,
  type ThemePrefs,
} from '@/utils/theme'

/**
 * 主题偏好。
 *
 * 三层来源，优先级从高到低：本机 `localStorage`（首屏立刻生效，避免闪白）、
 * 服务端用户偏好（跨设备一致，登录后对齐）、出厂默认值。
 *
 * 环境色不参与这个优先级：它只决定 `--env-color` 与品牌色的兜底，
 * 用户一旦选了基色就以用户为准 —— 显式选择不该被环境覆盖。
 */
export const useThemeStore = defineStore('theme', () => {
  const prefs = ref<ThemePrefs>(readTheme())
  /** 本环境配色，由 environment store 在拿到公开配置后写入 */
  const envColor = ref('')

  /** 生效的品牌基色：用户选择 > 环境色 > 出厂色 */
  const brandColor = computed(() => prefs.value.color || envColor.value || FACTORY_BRAND)

  let syncTimer: ReturnType<typeof setTimeout> | undefined

  function paint() {
    applyTheme(prefs.value, envColor.value)
  }

  /** 启动时画一次；main.ts 在挂载前调用，避免首页先闪一下出厂配色 */
  function init() {
    paint()
  }

  function update(patch: Partial<ThemePrefs>) {
    const next = normalizeTheme({ ...prefs.value, ...patch })
    if (themeEquals(next, prefs.value)) return
    prefs.value = next
    writeTheme(next)
    paint()
    scheduleSync()
  }

  function reset() {
    update({ ...DEFAULT_THEME })
  }

  function setEnvColor(color?: string) {
    envColor.value = color ?? ''
    paint()
  }

  /**
   * 采用服务端的偏好。
   * 服务端为空（新账号或升级前的老账号）时保留本机设置，不主动回退。
   */
  function adoptFromServer(raw?: string | null) {
    const remote = parseThemeJSON(raw)
    if (!remote || themeEquals(remote, prefs.value)) return
    prefs.value = remote
    writeTheme(remote)
    paint()
  }

  /** 主题变更不阻塞交互：合并 600ms 内的连续调整再写一次 */
  function scheduleSync() {
    if (!tokenStore.access()) return
    if (syncTimer) clearTimeout(syncTimer)
    syncTimer = setTimeout(() => {
      syncTimer = undefined
      authApi.updatePreferences({ theme: JSON.stringify(prefs.value) }).catch(() => {
        // 同步失败不影响本机外观，下次改主题会再试
      })
    }, 600)
  }

  return { prefs, envColor, brandColor, init, update, reset, setEnvColor, adoptFromServer }
})
