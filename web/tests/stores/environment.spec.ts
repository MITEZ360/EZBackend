import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { EnvPublic, EnvRow } from '@/api/types'

// 环境标识有两段数据、两个加载时机：公开的 current（登录页就要用）与
// 登录后才有的清单。容易出错的是三件事：缓存不生效导致每次挂载都请求、
// 公开接口失败把页面拖垮、切换清单里混进「当前环境」自己。
const mocks = vi.hoisted(() => ({
  current: vi.fn(),
  switchable: vi.fn(),
}))
vi.mock('@/api/environment', () => ({ environmentApi: mocks }))

async function freshStore() {
  vi.resetModules()
  setActivePinia(createPinia())
  const { useEnvironmentStore } = await import('@/stores/environment')
  return useEnvironmentStore()
}

const current: EnvPublic = {
  name: '预发布',
  env: 'staging',
  color: '#f59e0b',
  siteName: 'Tenon 预发布',
  icon: '/uploads/brand/icon.png',
  version: '1.0.0',
} as EnvPublic

function row(extra: Partial<EnvRow>): EnvRow {
  return { name: 'x', env: 'x', url: 'https://x.example', current: false, ...extra } as EnvRow
}

beforeEach(() => {
  localStorage.clear()
  mocks.current.mockReset().mockResolvedValue(current)
  mocks.switchable.mockReset().mockResolvedValue([])
})

describe('environment store', () => {
  it('拉取当前环境并把它交给主题做兜底色', async () => {
    const store = await freshStore()
    await store.loadCurrent()
    expect(store.current?.name).toBe('预发布')
    expect(store.label).toBe('预发布')
    expect(store.currentLoaded).toBe(true)

    const { useThemeStore } = await import('@/stores/theme')
    expect(useThemeStore().envColor).toBe('#f59e0b')
  })

  it('已加载过就不再请求，force 才重取', async () => {
    const store = await freshStore()
    await store.loadCurrent()
    await store.loadCurrent()
    expect(mocks.current).toHaveBeenCalledTimes(1)

    await store.loadCurrent(true)
    expect(mocks.current).toHaveBeenCalledTimes(2)
  })

  it('公开接口失败时徽标留空、配色回落，不让页面挂掉', async () => {
    mocks.current.mockRejectedValueOnce(new Error('502'))
    const store = await freshStore()
    await store.loadCurrent()
    expect(store.current).toBeNull()
    expect(store.label).toBe('')

    const { useThemeStore } = await import('@/stores/theme')
    expect(useThemeStore().envColor).toBe('')
  })

  it('切换清单只留「不是当前环境且配了地址」的项', async () => {
    mocks.switchable.mockResolvedValue([
      row({ name: '生产', env: 'prod' }),
      row({ name: '本机', env: 'dev', current: true }),
      row({ name: '无地址', env: 'broken', url: '' }),
    ])
    const store = await freshStore()
    await store.loadList()
    expect(store.switchable.map((e) => e.name)).toEqual(['生产'])
  })

  it('invalidate 让下一次调用重新拉取', async () => {
    const store = await freshStore()
    await store.loadCurrent()
    await store.loadList()
    store.invalidate()
    await store.loadCurrent()
    await store.loadList()
    expect(mocks.current).toHaveBeenCalledTimes(2)
    expect(mocks.switchable).toHaveBeenCalledTimes(2)
  })
})

describe('environment siteName', () => {
  it('站点名取当前环境的 siteName 并去掉首尾空白，缺失时为空串', async () => {
    const store = await freshStore()
    expect(store.siteName).toBe('')
    await store.loadCurrent()
    expect(store.siteName).toBe('Tenon 预发布')

    const trimmed = await freshStore()
    mocks.current.mockResolvedValueOnce({ ...current, siteName: '  我的平台  ' })
    await trimmed.loadCurrent()
    expect(trimmed.siteName).toBe('我的平台')
  })
})

describe('environment siteIcon', () => {
  it('站点图标取当前环境的 icon 并去掉首尾空白，缺失时为空串', async () => {
    const store = await freshStore()
    expect(store.siteIcon).toBe('')
    await store.loadCurrent()
    expect(store.siteIcon).toBe('/uploads/brand/icon.png')

    const trimmed = await freshStore()
    mocks.current.mockResolvedValueOnce({ ...current, icon: '  https://cdn.example.com/logo.png  ' })
    await trimmed.loadCurrent()
    expect(trimmed.siteIcon).toBe('https://cdn.example.com/logo.png')

    const empty = await freshStore()
    mocks.current.mockResolvedValueOnce({ ...current, icon: '   ' })
    await empty.loadCurrent()
    expect(empty.siteIcon).toBe('')
  })
})

