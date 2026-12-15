import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ flows: vi.fn() }))

vi.mock('@/modules/flow/api', () => ({
  flowApi: {
    flows: mocks.flows,
    flow: vi.fn(),
    createFlow: vi.fn(),
    updateFlow: vi.fn(),
    setFlowStatus: vi.fn(),
    removeFlow: vi.fn(),
  },
}))

// 画布依赖浏览器布局，单测只验列表分页，把 vue-flow 换成最小占位
vi.mock('@vue-flow/core', () => ({
  VueFlow: { name: 'VueFlow', template: '<div class="vue-flow"><slot /></div>' },
  useVueFlow: () => ({ fitView: vi.fn() }),
  Handle: { name: 'Handle', template: '<span />' },
  Position: { Top: 'top', Bottom: 'bottom' },
}))
vi.mock('@vue-flow/background', () => ({ Background: { template: '<div />' } }))
vi.mock('@vue-flow/controls', () => ({ Controls: { template: '<div />' } }))
vi.mock('@vue-flow/minimap', () => ({ MiniMap: { template: '<div />' } }))

import DesignPage from '@/modules/flow/pages/design/index.vue'

describe('流程设计列表页', () => {
  beforeEach(() => {
    mocks.flows.mockReset()
    const now = new Date().toISOString()
    mocks.flows.mockResolvedValue({
      list: [{ id: 'f1', key: 'leave', name: '请假审批', description: '', status: 1, nodes: [], version: 1, createdAt: now, updatedAt: now }],
      total: 100,
    })
  })

  it('挂载后按第一页取数并渲染流程行', async () => {
    const w = await mountPage(DesignPage)
    expect(mocks.flows).toHaveBeenCalledTimes(1)
    const p = lastParam(mocks.flows)
    expect(p).toMatchObject({ page: 1, page_size: 10 })
    expect(p.keyword).toBeUndefined()
    expect(p.status).toBeUndefined()
    expect(w.text()).toContain('请假审批')
    w.unmount()
  })

  it('筛选后回到第一页，状态 0 也要下发；重置清空条件', async () => {
    const w = await mountPage(DesignPage)
    w.vm.filters.keyword = '请假'
    w.vm.filters.status = 0
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.flows)).toMatchObject({ page: 2, page_size: 10, keyword: '请假', status: 0 })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.flows)
    expect(p).toMatchObject({ page: 1, page_size: 10 })
    expect(p.keyword).toBeUndefined()
    expect(p.status).toBeUndefined()
    w.unmount()
  })
})
