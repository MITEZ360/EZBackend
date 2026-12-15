import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn() }))

vi.mock('@/api/system', () => ({
  noticeApi: { list: mocks.list, get: vi.fn(), create: vi.fn(), update: vi.fn(), remove: vi.fn() },
}))

import NoticePage from '@/modules/notice/pages/index.vue'

describe('通知公告页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.list.mockResolvedValue({
      list: [{ id: 'n1', title: '系统维护公告', type: 'notice', status: 1, createdAt: new Date().toISOString() }],
      total: 1,
    })
  })

  it('挂载后按第一页取数并渲染行', async () => {
    const w = await mountPage(NoticePage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 10 })
    expect(w.text()).toContain('系统维护公告')
    w.unmount()
  })

  it('筛选后回到第一页，状态为 0 也要下发', async () => {
    const w = await mountPage(NoticePage)
    w.vm.filters.keyword = '维护'
    w.vm.filters.type = 'announcement'
    w.vm.filters.status = 0
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({
      page: 2,
      keyword: '维护',
      type: 'announcement',
      status: 0,
    })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.list)
    expect(p).toMatchObject({ page: 1, page_size: 10 })
    expect(p.keyword).toBeUndefined()
    expect(p.type).toBeUndefined()
    expect(p.status).toBeUndefined()
    w.unmount()
  })
})
