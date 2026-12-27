import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn() }))

vi.mock('@/api/file', () => ({
  fileApi: { list: mocks.list, upload: vi.fn(), download: vi.fn(), remove: vi.fn() },
}))

import FilePage from '@/modules/file/pages/index.vue'

describe('文件管理页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.list.mockResolvedValue({
      list: [{ id: 'f1', name: '报告.pdf', ext: 'pdf', size: 2048, mime: 'application/pdf', url: '/uploads/报告.pdf', createdAt: new Date().toISOString() }],
      total: 100,
    })
  })

  it('挂载后按第一页取数并渲染行', async () => {
    const w = await mountPage(FilePage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 20, keyword: undefined, ext: undefined })
    expect(w.text()).toContain('报告.pdf')
    w.unmount()
  })

  it('筛选后回到第一页并带上扩展名；重置清空条件', async () => {
    const w = await mountPage(FilePage)
    w.vm.filters.keyword = '报告'
    w.vm.filters.ext = 'pdf'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({ page: 2, keyword: '报告', ext: 'pdf' })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.list)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.keyword).toBeUndefined()
    expect(p.ext).toBeUndefined()
    w.unmount()
  })
})
