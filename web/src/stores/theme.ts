import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { authApi } from '@/api/auth'
import { publicConfigApi } from '@/api/system'
import { tokenStore } from '@/api/client'
import {
  DEFAULT_THEME,
  FACTORY_BRAND,
  applyTheme,
  clearTheme,
  normalizeTheme,
  parseThemeJSON,
  readSystemTheme,
  readTheme,
  themeEquals,
  writeSystemTheme,
  writeTheme,
  type ThemePrefs,
} from '@/utils/theme'

/** 系统默认外观在公开配置里的键，与后端 `uipref.Key` 保持一致 */
const SYSTEM_CONFIG_KEY = 'ui.theme.default'

/**
 * 外观偏好。
 *
 * 三层来源，优先级从高到低：
 *
 *   1. 个人偏好（`sys_user.theme` + 本机 localStorage）—— 用户自己调过的；
 *   2. 系统默认（`sys_config.ui.theme.default`）—— 管理员统一配的，
 *      登录页也要用这一层，所以走公开接口；
 *   3. 出厂值（`tokens.scss` 里的默认令牌）。
 *
 * 「个人偏好」用 null 表示没自定义过，而不是存一份等于默认值的对象：
 * 管理员之后改了系统默认，没动过的用户应当跟着变；存下来就等于把人钉死在旧配色上。
 *
 * 环境色不在这条链里：它只负责 `--env-color` 徽标与色带，以及未选基色时的兜底。
 */
export const useThemeStore = defineStore('theme', () => {
  /** 个人显式偏好；null = 没自定义过，跟随系统默认 */
  const mine = ref<ThemePrefs | null>(readTheme())
  /** 管理员配置的系统默认；null = 未配置，出厂配色生效 */
  const systemDefault = ref<ThemePrefs | null>(readSystemTheme())
  /** 本环境配色，由 environment store 在拿到公开配置后写入 */
  const envColor = ref('')

  /** 当前生效的外观：个人 > 系统默认 > 出厂 */
  const prefs = computed<ThemePrefs>(() => mine.value ?? systemDefault.value ?? DEFAULT_THEME)
  /** 用户是否自定义过，「恢复默认」据此判断可点 */
  const customized = computed(() => mine.value !== null)
  /** 管理员是否配过系统默认 */
  const hasSystemDefault = computed(() => systemDefault.value !== null)
  /** 生效的品牌基色：用户选择 > 环境色 > 出厂色 */
  const brandColor = computed(() => prefs.value.color || envColor.value || FACTORY_BRAND)

  let syncTimer: ReturnType<typeof setTimeout> | undefined
  let systemLoaded = false

  function paint() {
    applyTheme(prefs.value, envColor.value)
  }

  /** 启动时画一次；main.ts 在挂载前调用，避免首页先闪一下出厂配色 */
  function init() {
    paint()
  }

  /**
   * 拉系统默认外观（公开接口，登录前也能拉）。
   *
   * 拿不到就当作未配置：登录页照常按环境色/出厂色渲染，不阻塞首屏。
   */
  async function loadSystemDefault(force = false) {
    if (systemLoaded && !force) return
    try {
      const cfg = await publicConfigApi.all()
      adoptSystemDefault(cfg[SYSTEM_CONFIG_KEY])
      systemLoaded = true
    } catch {
      // 公开配置失败不影响使用，保持本机缓存的那一份
    }
  }

  /** 采用系统默认；本机缓存这份只为下次首屏不闪 */
  function adoptSystemDefault(raw?: string | null) {
    const remote = parseThemeJSON(raw)
    writeSystemTheme(remote)
    if (remote === null && systemDefault.value === null) return
    if (remote && systemDefault.value && themeEquals(remote, systemDefault.value)) return
    systemDefault.value = remote
    // 已自定义过的用户不受影响，只有跟随默认的人才需要重画
    if (!mine.value) paint()
  }

  function update(patch: Partial<ThemePrefs>) {
    const next = normalizeTheme({ ...prefs.value, ...patch })
    if (mine.value && themeEquals(next, mine.value)) return
    mine.value = next
    writeTheme(next)
    paint()
    scheduleSync()
  }

  /** 恢复默认 = 清除个人偏好，回落到系统默认（没有系统默认时即出厂配色） */
  function reset() {
    if (mine.value === null) return
    mine.value = null
    clearTheme()
    paint()
    scheduleSync()
  }

  function setEnvColor(color?: string) {
    envColor.value = color ?? ''
    paint()
  }

  /**
   * 采用服务端下发的个人偏好。
   *
   * 空串是明确信号：这个人没自定义过（新账号，或在别的设备上恢复过默认），
   * 本机旧值必须清掉，否则「恢复默认」在跨设备时不生效。
   * 字段缺席（老版本后端）才什么都不做。
   */
  function adoptFromServer(raw?: string | null) {
    if (raw === undefined || raw === null) return
    const remote = parseThemeJSON(raw)
    if (!remote) {
      if (mine.value === null) return
      mine.value = null
      clearTheme()
      paint()
      return
    }
    if (mine.value && themeEquals(remote, mine.value)) return
    mine.value = remote
    writeTheme(remote)
    paint()
  }

  /** 管理员把当前外观设为系统默认后，本机立即按新默认对齐 */
  function applySystemDefault(raw: string) {
    adoptSystemDefault(raw)
  }

  /** 主题变更不阻塞交互：合并 600ms 内的连续调整再写一次 */
  function scheduleSync() {
    if (!tokenStore.access()) return
    if (syncTimer) clearTimeout(syncTimer)
    syncTimer = setTimeout(() => {
      syncTimer = undefined
      // 空串 = 清除个人偏好：必须真的发出去，否则「恢复默认」在服务端不生效
      const theme = mine.value ? JSON.stringify(mine.value) : ''
      authApi.updatePreferences({ theme }).catch(() => {
        // 同步失败不影响本机外观，下次改主题会再试
      })
    }, 600)
  }

  return {
    prefs,
    mine,
    systemDefault,
    envColor,
    brandColor,
    customized,
    hasSystemDefault,
    init,
    update,
    reset,
    setEnvColor,
    adoptFromServer,
    adoptSystemDefault,
    applySystemDefault,
    loadSystemDefault,
  }
})
