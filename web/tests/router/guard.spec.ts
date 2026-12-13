import { describe, expect, it } from 'vitest'
import { decideRoute, type GuardContext } from '@/router'
import type { MenuNode } from '@/api/types'

// 守卫的六条分支逐条断言。
//
// 为什么值得单独测：强制改密这条路径需要「管理员建号 + 首次登录」才有真实
// 状态，端到端要起服务、建角色、建设置，跑一次几十秒且不易覆盖失败分支。
// 判定抽成纯函数后，六条分支各一行输入就能断言。

function menu(path: string, extra: Partial<MenuNode> = {}): MenuNode {
  return {
    id: path,
    parentId: '0',
    name: path,
    path,
    type: 'menu',
    sort: 1,
    visible: true,
    ...extra,
  }
}

const menus: MenuNode[] = [menu('/dashboard'), menu('/system/user')]

const signedIn: GuardContext = { mustChangePassword: false, menus }
const mustReset: GuardContext = { mustChangePassword: true, menus }

function target(path: string, extra: Partial<{ name: string | null; public: boolean }> = {}) {
  return {
    path,
    name: extra.name ?? (path.replace('/', '') || null),
    fullPath: path,
    meta: { public: extra.public },
  }
}

describe('decideRoute', () => {
  it('公开页直接放行', () => {
    expect(decideRoute(target('/login', { public: true }), signedIn, false)).toBe(true)
  })

  it('已登录访问登录页时进控制台', () => {
    const to = { ...target('/login', { public: true }), name: 'login' }
    expect(decideRoute(to, signedIn, true)).toEqual({ path: '/dashboard' })
  })

  it('没有令牌时带 redirect 回登录页', () => {
    expect(decideRoute(target('/system/user'), signedIn, false)).toEqual({
      name: 'login',
      query: { redirect: '/system/user' },
    })
    // 根路径不带 redirect，避免登录后跳回 / 再被兜底一次
    expect(decideRoute(target('/'), signedIn, false)).toEqual({ name: 'login', query: undefined })
  })

  it('必须先改密的会话只能待在改密页', () => {
    expect(decideRoute(target('/system/user', { name: 'user' }), mustReset, true)).toEqual({
      path: '/change-password',
    })
    expect(decideRoute(target('/change-password', { name: 'change-password' }), mustReset, true)).toBe(true)
  })

  it('改完密码后不在改密页停留', () => {
    expect(decideRoute(target('/change-password', { name: 'change-password' }), signedIn, true)).toEqual({
      path: '/dashboard',
    })
  })

  it('菜单里没有的页面落到 403，个人中心与改密页豁免', () => {
    expect(decideRoute(target('/system/role', { name: 'role' }), signedIn, true)).toEqual({ name: 'forbidden' })
    expect(decideRoute(target('/profile', { name: 'profile' }), signedIn, true)).toBe(true)
    expect(decideRoute(target('/change-password', { name: 'change-password' }), signedIn, true)).not.toEqual({
      name: 'forbidden',
    })
  })

  it('缺失首页时落到菜单里第一个可访问页面', () => {
    const only = { mustChangePassword: false, menus: [menu('/system/user')] }
    expect(decideRoute(target('/dashboard', { name: 'dashboard' }), only, true)).toEqual({ path: '/system/user' })
  })
})
