import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { authApi, type LoginPayload } from '@/api/auth'
import { tokenStore } from '@/api/client'
import { normalizeLocale, setLocale, translate } from '@/i18n'
import { setDisplayTimezone } from '@/utils/format'
import { useThemeStore } from '@/stores/theme'
import type { MenuNode, ProfileEditable, UserInfo } from '@/api/types'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<UserInfo | null>(null)
  const menus = ref<MenuNode[]>([])
  const perms = ref<Set<string>>(new Set())
  const loaded = ref(false)
  const editable = ref<ProfileEditable>({
    avatar: false, nickname: false, realName: false, email: false, phone: false, gender: false,
  })

  const isSuper = computed(() => Boolean(user.value?.isSuper) || perms.value.has('*'))
  /** 必须先改初始口令；后端闸门是权威，这里只负责把用户领到改密页 */
  const mustChangePassword = computed(() => Boolean(user.value?.passwordReset))
  const displayName = computed(() => user.value?.nickname || user.value?.username || translate('未登录'))
  const initial = computed(() => (displayName.value || '?').slice(0, 1).toUpperCase())

  /** 是否具备某个权限点；传数组表示「任一满足」 */
  function can(perm?: string | string[]): boolean {
    if (!perm || (Array.isArray(perm) && perm.length === 0)) return true
    if (isSuper.value) return true
    const list = Array.isArray(perm) ? perm : [perm]
    return list.some((p) => perms.value.has(p))
  }

  function hasRole(role: string): boolean {
    return Boolean(user.value?.roles?.includes(role))
  }

  /** 服务端偏好优先，未设置时沿用本地已选语言 / 本机已存主题 */
  function applyPreferences(u: UserInfo | null) {
    if (u?.locale) setLocale(normalizeLocale(u.locale))
    setDisplayTimezone(u?.timezone)
    useThemeStore().adoptFromServer(u?.theme)
  }

  async function login(payload: LoginPayload) {
    const res = await authApi.login(payload)
    tokenStore.save(res.token.accessToken, res.token.refreshToken)
    user.value = res.user
    await loadProfile()
  }

  /** 拉取用户信息与菜单权限；刷新页面后由路由守卫调用 */
  async function loadProfile() {
    const res = await authApi.profile()
    user.value = res.user
    menus.value = res.menus ?? []
    editable.value = res.editable ?? {
      avatar: false, nickname: false, realName: false, email: false, phone: false, gender: false,
    }
    perms.value = new Set(res.user.perms ?? [])
    applyPreferences(res.user)
    loaded.value = true
  }

  async function logout() {
    try {
      await authApi.logout()
    } catch {
      // 会话可能已失效，忽略服务端错误，本地照样清理
    }
    reset()
  }

  function reset() {
    tokenStore.clear()
    user.value = null
    menus.value = []
    perms.value = new Set()
    editable.value = {
      avatar: false, nickname: false, realName: false, email: false, phone: false, gender: false,
    }
    loaded.value = false
  }

  /** 保存语言/时区偏好并即时生效 */
  async function savePreferences(pref: { locale?: string; timezone?: string }) {
    await authApi.updatePreferences(pref)
    if (user.value) Object.assign(user.value, pref)
    applyPreferences(user.value)
  }

  return {
    user, menus, perms, editable, loaded, isSuper, mustChangePassword, displayName, initial,
    can, hasRole, login, loadProfile, logout, reset, savePreferences,
  }
})
