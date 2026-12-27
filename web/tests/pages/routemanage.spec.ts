import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn() }))

vi.mock('@/api/routemanage', () => ({
  routeApi: { list: mocks.list, setPolicy: vi.fn(), resetPolicy: vi.fn() },
}))

import RouteManagePage from '@/modules/routemanage/pages/index.vue'

describe('路由管理页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.list.mockResolvedValue({
      list: [{ method: 'GET', path: '/api/v1/users', group: '用户管理', title: '用户列表', kind: 'perm', perm: 'system:user:list' }],
      total: 100,
      groups: [{ name: '用户管理', count: 1 }],
      registered: 10,
      unregistered: 2,
      anon: 3,
      self: 4,
      perm: 5,
      ungrantable: 1,
    })
  })

  it('挂载后按第一页取数，fetcher 副作用同步分组与顶部统计', async () => {
    const w = await mountPage(RouteManagePage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 20, keyword: undefined })
    expect(w.vm.groups).toEqual([{ name: '用户管理', count: 1 }])
    expect(w.vm.stats).toMatchObject({ registered: 10, unregistered: 2, anon: 3, self: 4, perm: 5, ungrantable: 1 })
    w.unmount()
  })

  it('筛选后回到第一页并带上方法/分组/鉴权方式；重置清空条件', async () => {
    const w = await mountPage(RouteManagePage)
    w.vm.filters.keyword = ' 用户 '
    w.vm.filters.method = 'GET'
    w.vm.filters.group = '用户管理'
    w.vm.filters.kind = 'perm'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({
      page: 2,
      keyword: '用户',
      method: 'GET',
      group: '用户管理',
      kind: 'perm',
    })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.list)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.keyword).toBeUndefined()
    expect(p.method).toBeUndefined()
    expect(p.group).toBeUndefined()
    expect(p.kind).toBeUndefined()
    w.unmount()
  })
})
