import { describe, expect, it, vi } from 'vitest'
import { usePagedList } from '@/composables/usePagedList'

/**
 * 分页组件是全站 20 多个列表页共用的状态机，三个语义必须钉死：
 *
 *  1. 竞态：先发的请求后返回时，结果要被丢弃，不能覆盖新一页；
 *  2. 越界：删掉最后一页最后一条后，自动回退到真实存在的最后一页；
 *  3. 重置：resetFilters 清空筛选并回到第一页，不是只清筛选。
 */

interface Row {
  id: number
}

function row(id: number): Row {
  return { id }
}

describe('usePagedList', () => {
  it('load 取第一页，写入 rows 与 total', async () => {
    const fetcher = vi.fn(async () => ({ list: [row(1)], total: 1 }))
    const l = usePagedList<Row, { keyword: string }>({ fetcher, filters: { keyword: '' } })

    await l.load()

    expect(fetcher).toHaveBeenCalledWith({ page: 1, page_size: 10, keyword: '' })
    expect(l.rows.value).toEqual([row(1)])
    expect(l.total.value).toBe(1)
    expect(l.loading.value).toBe(false)
  })

  it('快速翻页时，先发后到的响应被丢弃', async () => {
    const resolvers: ((v: { list: Row[]; total: number }) => void)[] = []
    const fetcher = vi.fn(
      () =>
        new Promise<{ list: Row[]; total: number }>((resolve) => {
          resolvers.push(resolve)
        }),
    )
    const l = usePagedList<Row, Record<string, never>>({ fetcher })

    const first = l.load() // page 1
    const second = l.changePage(2) // page 2，后发

    // 第二页先返回，第一页后返回
    resolvers[1]({ list: [row(2)], total: 20 })
    await second
    resolvers[0]({ list: [row(1)], total: 20 })
    await first

    expect(l.rows.value).toEqual([row(2)])
    expect(l.pager.page).toBe(2)
  })

  it('删除后当前页越界时，回退到最后一页重取', async () => {
    const fetcher = vi.fn(async (p: { page: number }) => {
      // 总数 25、每页 10 → 只有 3 页；第 5 页取到空列表，最后一页有数据
      if (p.page > 3) return { list: [], total: 25 }
      return { list: [row(p.page)], total: 25 }
    })
    const l = usePagedList<Row, Record<string, never>>({ fetcher })

    await l.changePage(5)

    expect(l.pager.page).toBe(3)
    expect(l.rows.value).toEqual([row(3)])
    expect(fetcher).toHaveBeenLastCalledWith({ page: 3, page_size: 10 })
  })

  it('resetFilters 清空筛选并回到第一页', async () => {
    const fetcher = vi.fn(async () => ({ list: [row(1)], total: 30 }))
    const l = usePagedList<Row, { keyword: string; status?: number }>({
      fetcher,
      filters: { keyword: 'abc', status: 1 },
    })
    l.filters.keyword = 'abc'
    l.filters.status = 1
    await l.changePage(3)

    await l.resetFilters()

    expect(l.pager.page).toBe(1)
    expect(l.filters.keyword).toBe('')
    expect(l.filters.status).toBeUndefined()
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 10, keyword: '', status: undefined })
  })
})
