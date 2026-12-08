import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { setLocale } from '@/i18n'
import { tokenStore } from '@/api/client'
import { DEFAULT_THEME, SYSTEM_KEY, THEME_KEY, writeTheme } from '@/utils/theme'

// 这两个接口是唯一的对外副作用，挡住它们，store 就是纯逻辑
const mocks = vi.hoisted(() => ({
  all: vi.fn(),
  updatePreferences: vi.fn(),
}))
vi.mock('@/api/system', () => ({ publicConfigApi: { all: mocks.all } }))
vi.mock('@/api/auth', () => ({ authApi: { updatePreferences: mocks.updatePreferences } }))

/**
 * 重建 store。
 *
 * 不清 localStorage —— 用例往往先把「本机已有偏好」写进去，再建 store；
 * 在这里清会把刚种下的前置条件抹掉。清场统一放 beforeEach。
 */
async function freshStore() {
  vi.resetModules()
  setActivePinia(createPinia())
  const { useThemeStore } = await import('@/stores/theme')
  return useThemeStore()
}

const SYSTEM_DARK = JSON.stringify({ ...DEFAULT_THEME, dark: true, color: '#ca8a04' })

beforeEach(() => {
  setLocale('zh-CN')
  localStorage.clear()
  mocks.all.mockReset().mockResolvedValue({})
  mocks.updatePreferences.mockReset().mockResolvedValue(undefined)
})

describe('三层优先级：个人 > 系统默认 > 出厂', () => {
  it('什么都没配 -> 出厂值', async () => {
    const store = await freshStore()
    expect(store.prefs).toEqual(DEFAULT_THEME)
    expect(store.customized).toBe(false)
    expect(store.hasSystemDefault).toBe(false)
  })

  it('只有系统默认 -> 用系统默认，但不算「自定义过」', async () => {
    mocks.all.mockResolvedValue({ 'ui.theme.default': SYSTEM_DARK })
    const store = await freshStore()
    await store.loadSystemDefault()

    expect(store.prefs).toMatchObject({ dark: true, color: '#ca8a04' })
    expect(store.hasSystemDefault).toBe(true)
    // 没点过「自定义」的用户，管理员改默认后应当跟着变
    expect(store.customized).toBe(false)
  })

  it('个人偏好压在系统默认之上', async () => {
    localStorage.setItem(THEME_KEY, JSON.stringify({ ...DEFAULT_THEME, dark: false, color: '#16a34a' }))
    mocks.all.mockResolvedValue({ 'ui.theme.default': SYSTEM_DARK })
    const store = await freshStore()
    await store.loadSystemDefault()

    expect(store.prefs).toMatchObject({ dark: false, color: '#16a34a' })
    expect(store.prefs).not.toMatchObject({ dark: true })
    expect(store.customized).toBe(true)
  })

  it('品牌基色回退：个人色 > 环境色 > 出厂色', async () => {
    const store = await freshStore()
    expect(store.brandColor).toBe('#4f46e5')

    store.setEnvColor('#0a4392')
    expect(store.brandColor).toBe('#0a4392')

    store.update({ color: '#dc2626' })
    expect(store.brandColor).toBe('#dc2626')
  })
})

describe('update / reset：本机与服务端都要跟上', () => {
  it('update 归一化后落盘，并把非法值收敛掉', async () => {
    const store = await freshStore()
    store.update({ color: 'red', radius: 'huge' })

    expect(JSON.parse(localStorage.getItem(THEME_KEY)!)).toMatchObject({
      color: '',
      radius: DEFAULT_THEME.radius,
    })
  })

  it('reset 后回落到系统默认，本机缓存清空', async () => {
    writeTheme({ ...DEFAULT_THEME, dark: true })
    mocks.all.mockResolvedValue({ 'ui.theme.default': SYSTEM_DARK })
    const store = await freshStore()
    await store.loadSystemDefault()
    expect(store.customized).toBe(true)

    store.reset()
    expect(store.customized).toBe(false)
    expect(localStorage.getItem(THEME_KEY)).toBeNull()
    // 系统默认还在，只是个人层没了
    expect(store.prefs).toMatchObject({ dark: true, color: '#ca8a04' })
  })

  it('未登录时只改本机，不发同步请求', async () => {
    vi.useFakeTimers()
    const store = await freshStore()
    store.update({ dark: true })
    vi.advanceTimersByTime(1000)
    expect(mocks.updatePreferences).not.toHaveBeenCalled()
    vi.useRealTimers()
  })

  it('登录后 600ms 内连续调整只提交最后一次', async () => {
    vi.useFakeTimers()
    tokenStore.save('t-access', 't-refresh')
    const store = await freshStore()

    store.update({ dark: true })
    store.update({ dark: true, radius: 'large' })
    store.update({ dark: true, radius: 'compact' })
    expect(mocks.updatePreferences).not.toHaveBeenCalled()

    vi.advanceTimersByTime(600)
    expect(mocks.updatePreferences).toHaveBeenCalledTimes(1)
    expect(mocks.updatePreferences.mock.calls[0][0].theme).toContain('"compact"')
    vi.useRealTimers()
  })

  it('恢复默认要把「空串」真的发出去，否则服务端还留着旧偏好', async () => {
    vi.useFakeTimers()
    tokenStore.save('t-access', 't-refresh')
    writeTheme({ ...DEFAULT_THEME, dark: true })
    const store = await freshStore()

    store.reset()
    vi.advanceTimersByTime(600)
    expect(mocks.updatePreferences).toHaveBeenCalledWith({ theme: '' })
    vi.useRealTimers()
  })
})

describe('服务端下发：空串是明确信号，字段缺席不是', () => {
  it('空串 -> 清掉本机偏好（跨设备恢复默认要生效）', async () => {
    writeTheme({ ...DEFAULT_THEME, dark: true })
    const store = await freshStore()
    store.adoptFromServer('')
    expect(store.customized).toBe(false)
    expect(localStorage.getItem(THEME_KEY)).toBeNull()
  })

  it('字段缺席（老版本后端）-> 什么都不做', async () => {
    writeTheme({ ...DEFAULT_THEME, dark: true })
    const store = await freshStore()
    store.adoptFromServer(undefined)
    expect(store.customized).toBe(true)
    expect(store.prefs.dark).toBe(true)
  })

  it('非法 JSON -> 当作没自定义，回默认', async () => {
    writeTheme({ ...DEFAULT_THEME, dark: true })
    const store = await freshStore()
    store.adoptFromServer('{broken')
    expect(store.customized).toBe(false)
  })

  it('系统默认被清除时，跟随的用户回出厂值', async () => {
    mocks.all.mockResolvedValue({ 'ui.theme.default': SYSTEM_DARK })
    const store = await freshStore()
    await store.loadSystemDefault()
    expect(store.prefs.dark).toBe(true)

    store.adoptSystemDefault('')
    expect(store.hasSystemDefault).toBe(false)
    expect(store.prefs).toEqual(DEFAULT_THEME)
    // 本机那份「首屏不闪」的缓存也要一起清
    expect(localStorage.getItem(SYSTEM_KEY)).toBeNull()
  })

  it('拉取失败不阻塞：保持本机缓存那份，登录页照常渲染', async () => {
    mocks.all.mockRejectedValue(new Error('offline'))
    const store = await freshStore()
    await expect(store.loadSystemDefault()).resolves.toBeUndefined()
    expect(store.prefs).toEqual(DEFAULT_THEME)
  })

  it('已自定义的用户不受系统默认变化影响', async () => {
    writeTheme({ ...DEFAULT_THEME, color: '#16a34a' })
    const store = await freshStore()
    store.adoptSystemDefault(SYSTEM_DARK)
    expect(store.prefs.color).toBe('#16a34a')
    expect(store.hasSystemDefault).toBe(true)
  })

  it('系统默认写成本机副本，供下次首屏直接用', async () => {
    mocks.all.mockResolvedValue({ 'ui.theme.default': SYSTEM_DARK })
    const store = await freshStore()
    await store.loadSystemDefault()
    expect(JSON.parse(localStorage.getItem(SYSTEM_KEY)!)).toMatchObject({ dark: true })
  })

  it('同一份默认值不重复刷新（避免每次进页面都重画）', async () => {
    mocks.all.mockResolvedValue({ 'ui.theme.default': SYSTEM_DARK })
    const store = await freshStore()
    await store.loadSystemDefault()
    await store.loadSystemDefault()
    // 第二次走 systemLoaded 短路，不再打接口
    expect(mocks.all).toHaveBeenCalledTimes(1)
  })
})
