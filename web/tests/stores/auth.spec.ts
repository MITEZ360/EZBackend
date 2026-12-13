import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { tokenStore } from '@/api/client'
import type { MenuNode, UserInfo } from '@/api/types'

// 认证状态机是前端唯一「一处错、全站错」的地方：令牌、用户、菜单、权限点、
// 强制改密标记都挂在这里。这几个接口是它唯一的对外副作用，挡掉它们之后
// store 就是纯逻辑，可以逐条断言而不起服务。
const mocks = vi.hoisted(() => ({
  login: vi.fn(),
  profile: vi.fn(),
  logout: vi.fn(),
  updatePreferences: vi.fn(),
}))
vi.mock('@/api/auth', () => ({ authApi: mocks }))

async function freshStore() {
  vi.resetModules()
  setActivePinia(createPinia())
  const { useAuthStore } = await import('@/stores/auth')
  return useAuthStore()
}

function userInfo(extra: Partial<UserInfo> = {}): UserInfo {
  return {
    id: 'u1',
    username: 'admin',
    nickname: '管理员',
    isSuper: false,
    roles: ['r_user'],
    perms: ['system:user:list'],
    ...extra,
  }
}

function tokenPair() {
  return { accessToken: 'access-1', refreshToken: 'refresh-1', tokenType: 'Bearer', expiresIn: 7200 }
}

const dashboard: MenuNode = {
  id: 'm_dash',
  parentId: '0',
  name: '工作台',
  path: '/dashboard',
  type: 'menu',
  sort: 1,
  visible: true,
}

beforeEach(() => {
  localStorage.clear()
  mocks.login.mockReset()
  mocks.profile.mockReset()
  mocks.logout.mockReset()
  mocks.updatePreferences.mockReset().mockResolvedValue(undefined)
})

describe('auth store', () => {
  it('登录成功后保存令牌、写入用户并拉取资料', async () => {
    mocks.login.mockResolvedValue({ token: tokenPair(), user: userInfo() })
    mocks.profile.mockResolvedValue({ user: userInfo(), menus: [dashboard] })

    const auth = await freshStore()
    await auth.login({ username: 'admin', password: 'x' })

    expect(tokenStore.access()).toBe('access-1')
    expect(tokenStore.refresh()).toBe('refresh-1')
    expect(auth.user?.username).toBe('admin')
    expect(auth.menus).toHaveLength(1)
    expect(auth.loaded).toBe(true)
    // can() 走的是资料接口返回的权限点，而不是登录响应里的那组
    expect(auth.can('system:user:list')).toBe(true)
    expect(auth.can('system:user:delete')).toBe(false)
  })

  it('登录响应带 passwordReset 时进入强制改密状态，改完自动解除', async () => {
    mocks.login.mockResolvedValue({ token: tokenPair(), user: userInfo({ passwordReset: true }) })
    mocks.profile.mockResolvedValue({
      user: userInfo({ passwordReset: true }),
      menus: [dashboard],
    })

    const auth = await freshStore()
    await auth.login({ username: 'admin', password: 'x' })
    expect(auth.mustChangePassword).toBe(true)

    // 改密后重新拉资料：后端标记清零，前端状态随即解除，守卫才会放行
    mocks.profile.mockResolvedValue({ user: userInfo({ passwordReset: false }), menus: [dashboard] })
    await auth.loadProfile()
    expect(auth.mustChangePassword).toBe(false)
  })

  it('超管不依赖权限点列表', async () => {
    mocks.login.mockResolvedValue({ token: tokenPair(), user: userInfo({ isSuper: true, perms: [] }) })
    mocks.profile.mockResolvedValue({ user: userInfo({ isSuper: true, perms: [] }), menus: [dashboard] })

    const auth = await freshStore()
    await auth.login({ username: 'admin', password: 'x' })
    expect(auth.isSuper).toBe(true)
    expect(auth.can('anything:at:all')).toBe(true)
  })

  it('登出即使服务端报错也清干净本地状态', async () => {
    mocks.login.mockResolvedValue({ token: tokenPair(), user: userInfo() })
    mocks.profile.mockResolvedValue({ user: userInfo(), menus: [dashboard] })
    mocks.logout.mockRejectedValue(new Error('会话已失效'))

    const auth = await freshStore()
    await auth.login({ username: 'admin', password: 'x' })
    await auth.logout()

    expect(tokenStore.access()).toBe('')
    expect(auth.user).toBeNull()
    expect(auth.menus).toHaveLength(0)
    expect(auth.loaded).toBe(false)
  })

  it('资料拉取失败时保持未加载，交由调用方决定跳转', async () => {
    mocks.profile.mockRejectedValue(new Error('401'))

    const auth = await freshStore()
    await expect(auth.loadProfile()).rejects.toThrow('401')
    expect(auth.loaded).toBe(false)
    expect(auth.user).toBeNull()
  })
})
