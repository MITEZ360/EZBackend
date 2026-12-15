import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ delegates: vi.fn() }))

vi.mock('@/modules/flow/api', () => ({
  flowApi: {
    delegates: mocks.delegates,
    createDelegate: vi.fn(),
    updateDelegate: vi.fn(),
    removeDelegate: vi.fn(),
  },
}))

import DelegatesPage from '@/modules/flow/pages/delegates.vue'

describe('审批委托页', () => {
  beforeEach(() => {
    mocks.delegates.mockReset()
    const now = Date.now()
    mocks.delegates.mockResolvedValue({
      list: [{ id: 'd1', fromUserId: 'u1', toUserId: 'u2', startAt: new Date(now).toISOString(), endAt: new Date(now + 86400000).toISOString(), enabled: true, remark: '', createdAt: new Date(now).toISOString() }],
      total: 100,
    })
  })

  it('挂载后按第一页取数，默认只查自己的委托（不带 all）', async () => {
    const w = await mountPage(DelegatesPage)
    expect(mocks.delegates).toHaveBeenCalledTimes(1)
    const p = lastParam(mocks.delegates)
    expect(p).toMatchObject({ page: 1, page_size: 10 })
    expect(p.all).toBeUndefined()
    w.unmount()
  })

  it('勾选查看全部后 all=1 随请求下发，翻页保持；取消后回第一页', async () => {
    const w = await mountPage(DelegatesPage)
    w.vm.filters.all = true
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.delegates)).toMatchObject({ page: 2, page_size: 10, all: 1 })

    w.vm.filters.all = false
    await w.vm.reload()
    await flushPromises()
    const p = lastParam(mocks.delegates)
    expect(p.page).toBe(1)
    expect(p.all).toBeUndefined()
    w.unmount()
  })
})
