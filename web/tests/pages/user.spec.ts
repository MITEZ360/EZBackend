import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  deptOptions: vi.fn(),
  roleOptions: vi.fn(),
  catalog: vi.fn(),
}))

vi.mock('@/api/user', () => ({
  userApi: {
    list: mocks.list,
    get: vi.fn(),
    create: vi.fn(),
    update: vi.fn(),
    setStatus: vi.fn(),
    remove: vi.fn(),
    resetTOTP: vi.fn(),
    batchDelete: vi.fn(),
    exportExcel: vi.fn(),
    importTemplate: vi.fn(),
    importExcel: vi.fn(),
  },
}))
vi.mock('@/api/dept', () => ({
  deptApi: { options: mocks.deptOptions },
}))
vi.mock('@/api/role', () => ({
  roleApi: { options: mocks.roleOptions },
}))
vi.mock('@/api/membership', () => ({
  membershipApi: { catalog: mocks.catalog, grant: vi.fn(), revoke: vi.fn() },
}))

import UserPage from '@/modules/user/pages/index.vue'

describe('用户管理页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.deptOptions.mockReset()
    mocks.roleOptions.mockReset()
    mocks.catalog.mockReset()
    const now = new Date().toISOString()
    mocks.list.mockResolvedValue({
      list: [{ id: 'u1', username: 'alice', nickname: '爱丽丝', status: 1, deptId: 'd1', deptName: '研发部', roles: [], createdAt: now }],
      total: 100,
    })
    mocks.deptOptions.mockResolvedValue([{ id: 'd1', name: '研发部', children: [] }])
    mocks.roleOptions.mockResolvedValue([{ id: 'r1', name: '管理员' }])
    mocks.catalog.mockResolvedValue([{ id: 'l1', name: '基础会员' }])
  })

  it('挂载后按第一页取数，并并行加载部门/角色/会员等级候选项', async () => {
    const w = await mountPage(UserPage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 10 })
    expect(lastParam(mocks.list).keyword).toBeUndefined()
    expect(mocks.deptOptions).toHaveBeenCalledTimes(1)
    expect(mocks.roleOptions).toHaveBeenCalledTimes(1)
    expect(mocks.catalog).toHaveBeenCalledTimes(1)
    expect(w.vm.deptTree).toEqual([{ id: 'd1', name: '研发部', children: [] }])
    expect(w.vm.roles).toEqual([{ id: 'r1', name: '管理员' }])
    expect(w.text()).toContain('alice')
    w.unmount()
  })

  it('筛选后回到第一页并带上全部条件；重置清空后回第一页', async () => {
    const w = await mountPage(UserPage)
    w.vm.filters.keyword = 'ali'
    w.vm.filters.status = 0
    w.vm.filters.deptId = 'd1'
    w.vm.filters.membershipState = 'member'
    w.vm.filters.membershipLevelId = 'l1'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({
      page: 2,
      page_size: 10,
      keyword: 'ali',
      status: 0,
      deptId: 'd1',
      membershipState: 'member',
      membershipLevelId: 'l1',
    })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.list)
    expect(p).toMatchObject({ page: 1, page_size: 10 })
    expect(p.keyword).toBeUndefined()
    expect(p.status).toBeUndefined()
    expect(p.deptId).toBeUndefined()
    expect(p.membershipState).toBeUndefined()
    expect(p.membershipLevelId).toBeUndefined()
    w.unmount()
  })
})
