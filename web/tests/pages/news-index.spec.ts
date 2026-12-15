import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  stats: vi.fn(),
  categories: vi.fn(),
  sources: vi.fn(),
}))

vi.mock('@/api/news', () => ({
  newsApi: {
    list: mocks.list,
    stats: mocks.stats,
    detail: vi.fn(),
    create: vi.fn(),
    update: vi.fn(),
    setStatus: vi.fn(),
    remove: vi.fn(),
    cleanup: vi.fn(),
  },
  newsCategoryApi: { list: mocks.categories },
  newsSourceApi: { list: mocks.sources },
}))

import NewsPage from '@/modules/news/pages/index.vue'

describe('资讯管理页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.stats.mockReset()
    mocks.categories.mockReset()
    mocks.sources.mockReset()
    const now = new Date().toISOString()
    mocks.list.mockResolvedValue({
      list: [{ id: 'a1', title: '产品发布', category: 'tech', sourceId: 's1', sourceCode: 's1', sourceName: '科技资讯', contentFormat: 'markdown', status: 1, createdAt: now, publishedAt: now, viewCount: 3, wordCount: 120, tags: [] }],
      total: 100,
    })
    mocks.stats.mockResolvedValue({ total: 100, published: 90, draft: 10 })
    mocks.categories.mockResolvedValue([])
    mocks.sources.mockResolvedValue({ list: [], total: 0 })
  })

  it('挂载后按第一页取数，并并行加载统计与筛选项', async () => {
    const w = await mountPage(NewsPage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 20 })
    expect(mocks.stats).toHaveBeenCalledTimes(1)
    expect(mocks.categories).toHaveBeenCalledTimes(1)
    expect(mocks.sources).toHaveBeenCalledWith({ page: 1, page_size: 100 })
    expect(w.text()).toContain('产品发布')
    w.unmount()
  })

  it('筛选后回到第一页并映射 from/to，重置清空全部条件', async () => {
    const w = await mountPage(NewsPage)
    w.vm.filters.keyword = '发布'
    w.vm.filters.category = 'tech'
    w.vm.filters.sourceId = 's1'
    w.vm.filters.range = ['2026-01-01', '2026-01-31']
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({
      page: 2,
      keyword: '发布',
      category: 'tech',
      sourceId: 's1',
      from: '2026-01-01',
      to: '2026-01-31',
    })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.list)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.keyword).toBeUndefined()
    expect(p.category).toBeUndefined()
    expect(p.sourceId).toBeUndefined()
    expect(p.from).toBeUndefined()
    expect(p.to).toBeUndefined()
    w.unmount()
  })
})
