import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn(), scopes: vi.fn() }))

vi.mock('@/api/apikey', () => ({
  apikeyApi: {
    list: mocks.list,
    scopes: mocks.scopes,
    create: vi.fn(),
    update: vi.fn(),
    rotate: vi.fn(),
    setStatus: vi.fn(),
    remove: vi.fn(),
  },
}))

import ApiKeyPage from '@/modules/apikey/pages/index.vue'

describe('API 密钥页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.scopes.mockReset()
    mocks.list.mockResolvedValue({
      list: [{ id: 'k1', name: '服务密钥', kind: 'service', status: 1, keyPrefix: 'ak_1234', scopes: ['user:read'], createdAt: new Date().toISOString() }],
      total: 100,
    })
    mocks.scopes.mockResolvedValue(['user:read', 'content:write'])
  })

  it('挂载后按第一页取数并加载作用域候选项', async () => {
    const w = await mountPage(ApiKeyPage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 20, kind: undefined })
    expect(mocks.scopes).toHaveBeenCalledTimes(1)
    expect(w.vm.scopeOptions).toEqual(['user:read', 'content:write'])
    w.unmount()
  })

  it('筛选后回到第一页，状态为 0 也要下发；重置清空条件', async () => {
    const w = await mountPage(ApiKeyPage)
    w.vm.filters.keyword = '服务'
    w.vm.filters.kind = 'service'
    w.vm.filters.status = 0
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({ page: 2, keyword: '服务', kind: 'service', status: 0 })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.list)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.keyword).toBeUndefined()
    expect(p.kind).toBeUndefined()
    expect(p.status).toBeUndefined()
    w.unmount()
  })
})
