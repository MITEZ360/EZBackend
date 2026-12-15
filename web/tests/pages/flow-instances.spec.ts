import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ instances: vi.fn() }))

vi.mock('@/modules/flow/api', () => ({
  flowApi: {
    instances: mocks.instances,
    flows: vi.fn(),
    start: vi.fn(),
    cancelInstance: vi.fn(),
    instance: vi.fn(),
    rollback: vi.fn(),
  },
}))

import InstancesPage from '@/modules/flow/pages/instances.vue'

describe('我发起的流程页', () => {
  beforeEach(() => {
    mocks.instances.mockReset()
    mocks.instances.mockResolvedValue({
      list: [{ id: 'i1', flowKey: 'leave', flowName: '请假审批', title: '年假 3 天', initiatorId: 'u1', status: 'running', nodesSnapshot: [], round: 1, createdAt: new Date().toISOString() }],
      total: 100,
    })
  })

  it('挂载后按第一页取数，固定带 mine=1', async () => {
    const w = await mountPage(InstancesPage)
    expect(mocks.instances).toHaveBeenCalledTimes(1)
    const p = lastParam(mocks.instances)
    expect(p).toMatchObject({ page: 1, page_size: 10, mine: 1 })
    expect(p.keyword).toBeUndefined()
    expect(p.status).toBeUndefined()
    expect(w.text()).toContain('年假 3 天')
    w.unmount()
  })

  it('筛选后回到第一页并带上关键字与状态；重置清空但保留 mine=1', async () => {
    const w = await mountPage(InstancesPage)
    w.vm.filters.keyword = '年假'
    w.vm.filters.status = 'running'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.instances)).toMatchObject({
      page: 2,
      page_size: 10,
      keyword: '年假',
      status: 'running',
      mine: 1,
    })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.instances)
    expect(p).toMatchObject({ page: 1, page_size: 10, mine: 1 })
    expect(p.keyword).toBeUndefined()
    expect(p.status).toBeUndefined()
    w.unmount()
  })
})
