import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  operations: vi.fn(),
  operation: vi.fn(),
  trace: vi.fn(),
  clearOperations: vi.fn(),
}))

vi.mock('@/api/audit', () => ({
  logApi: {
    operations: mocks.operations,
    operation: mocks.operation,
    trace: mocks.trace,
    clearOperations: mocks.clearOperations,
  },
}))

import OperationLogPage from '@/modules/audit/pages/operation-log.vue'

describe('操作日志页', () => {
  beforeEach(() => {
    mocks.operations.mockReset()
    const now = new Date().toISOString()
    mocks.operations.mockResolvedValue({
      list: [{ id: 'o1', username: 'admin', module: '用户管理', action: '新增', method: 'POST', path: '/users', status: 200, durationMs: 12, ip: '127.0.0.1', traceId: 't1', createdAt: now }],
      total: 100,
    })
  })

  it('挂载后按第一页取数，空筛选项不下发', async () => {
    const w = await mountPage(OperationLogPage)
    expect(mocks.operations).toHaveBeenCalledTimes(1)
    const p = lastParam(mocks.operations)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.module).toBeUndefined()
    expect(p.status_in).toBeUndefined()
    expect(p.created_at_gte).toBeUndefined()
    w.unmount()
  })

  it('成功/失败状态映射为状态码集合，并带上时间范围', async () => {
    const w = await mountPage(OperationLogPage)
    w.vm.filters.module = '用户管理'
    w.vm.filters.status = 'success'
    w.vm.filters.range = ['2026-01-01', '2026-01-31']
    await w.vm.changePage(3)
    await flushPromises()
    expect(lastParam(mocks.operations)).toMatchObject({
      page: 3,
      module: '用户管理',
      status_in: '200,201,204',
      created_at_gte: '2026-01-01',
      created_at_lte: '2026-01-31',
    })

    w.vm.filters.status = 'fail'
    await w.vm.reload()
    await flushPromises()
    const p = lastParam(mocks.operations)
    expect(p.page).toBe(1)
    expect(p.status_in).toBe('400,401,403,404,409,429,500,501,503')
    w.unmount()
  })

  it('重置筛选清空全部条件并回到第一页', async () => {
    const w = await mountPage(OperationLogPage)
    w.vm.filters.keyword = '删除'
    w.vm.filters.module = '角色管理'
    w.vm.filters.status = 'fail'
    w.vm.filters.range = ['2026-01-01', '2026-01-31']
    await w.vm.changePage(2)
    await flushPromises()
    await w.vm.resetFilters()
    await flushPromises()

    const p = lastParam(mocks.operations)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.keyword).toBeUndefined()
    expect(p.module).toBeUndefined()
    expect(p.status_in).toBeUndefined()
    expect(p.created_at_gte).toBeUndefined()
    expect(p.created_at_lte).toBeUndefined()
    w.unmount()
  })
})
