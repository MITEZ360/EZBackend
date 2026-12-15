import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn() }))

vi.mock('@/api/news', () => ({
  newsSourceApi: {
    list: mocks.list,
    create: vi.fn(),
    update: vi.fn(),
    remove: vi.fn(),
  },
}))

import NewsSourcePage from '@/modules/news/pages/source.vue'

describe('资讯来源页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.list.mockResolvedValue({
      list: [{ id: 's1', name: '科技资讯', code: 'tech', url: 'https://example.com/rss', status: 1, createdAt: new Date().toISOString() }],
      total: 100,
    })
  })

  it('挂载后按第一页取数并渲染行', async () => {
    const w = await mountPage(NewsSourcePage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 20, keyword: undefined })
    expect(w.text()).toContain('科技资讯')
    w.unmount()
  })

  it('筛选后回到第一页并带关键字', async () => {
    const w = await mountPage(NewsSourcePage)
    w.vm.filters.keyword = '科技'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({ page: 2, page_size: 20, keyword: '科技' })

    await w.vm.reload()
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, keyword: '科技' })
    w.unmount()
  })
})
