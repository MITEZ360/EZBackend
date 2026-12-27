import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ online: vi.fn(), kick: vi.fn() }))

vi.mock('@/api/audit', () => ({
  logApi: { online: mocks.online, kick: mocks.kick },
}))

import OnlinePage from '@/modules/audit/pages/online.vue'

describe('在线用户页', () => {
  beforeEach(() => {
    mocks.online.mockReset()
    mocks.kick.mockReset()
    const now = new Date().toISOString()
    mocks.online.mockResolvedValue({
      list: [{ id: 's1', userId: 'u1', username: 'alice', nickname: '爱丽丝', ip: '127.0.0.1', loginAt: now, lastSeenAt: now }],
      total: 100,
    })
  })

  it('挂载后按第一页取数', async () => {
    const w = await mountPage(OnlinePage)
    expect(mocks.online).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.online)).toMatchObject({ page: 1, page_size: 20, keyword: undefined })
    w.unmount()
  })

  it('筛选变化回到第一页，空关键字不下发', async () => {
    const w = await mountPage(OnlinePage)
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.online)).toMatchObject({ page: 2 })

    w.vm.filters.keyword = 'alice'
    await w.vm.reload()
    await flushPromises()
    expect(lastParam(mocks.online)).toMatchObject({ page: 1, page_size: 20, keyword: 'alice' })

    w.vm.filters.keyword = ''
    await w.vm.reload()
    await flushPromises()
    expect(lastParam(mocks.online).keyword).toBeUndefined()
    w.unmount()
  })
})
