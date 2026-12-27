import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn(), localIPs: vi.fn() }))

vi.mock('@/api/environment', () => ({
  environmentApi: {
    list: mocks.list,
    localIPs: mocks.localIPs,
    create: vi.fn(),
    update: vi.fn(),
    remove: vi.fn(),
  },
}))

import EnvironmentPage from '@/modules/environment/pages/index.vue'

describe('环境列表页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.list.mockResolvedValue({
      list: [
        { id: 'e1', name: '开发环境', env: 'dev', scheme: 'http', host: '127.0.0.1', port: 9000, current: true, status: 1, sort: 1 },
      ],
      total: 1,
    })
  })

  it('挂载后按第一页取数并渲染行', async () => {
    const w = await mountPage(EnvironmentPage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 20, keyword: undefined })
    expect(w.text()).toContain('开发环境')
    w.unmount()
  })

  it('筛选后回到第一页并带关键字；翻页沿用筛选条件', async () => {
    const w = await mountPage(EnvironmentPage)
    w.vm.filters.keyword = 'dev'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({ page: 2, page_size: 20, keyword: 'dev' })

    await w.vm.reload()
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, keyword: 'dev' })
    w.unmount()
  })
})
