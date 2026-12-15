import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ tasks: vi.fn() }))

vi.mock('@/modules/flow/api', () => ({
  flowApi: {
    tasks: mocks.tasks,
    task: vi.fn(),
    approve: vi.fn(),
    reject: vi.fn(),
    transfer: vi.fn(),
    addSign: vi.fn(),
    removeSign: vi.fn(),
  },
}))

import TasksPage from '@/modules/flow/pages/tasks.vue'

describe('待办任务页', () => {
  beforeEach(() => {
    mocks.tasks.mockReset()
    mocks.tasks.mockResolvedValue({
      list: [{ id: 't1', instanceId: 'instance-123456', nodeId: 'n1', nodeName: '部门审批', assigneeId: 'u1', status: 'pending', round: 1, createdAt: new Date().toISOString() }],
      total: 100,
    })
  })

  it('挂载后按第一页取数，默认查待办标签', async () => {
    const w = await mountPage(TasksPage)
    expect(mocks.tasks).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.tasks)).toMatchObject({ page: 1, page_size: 10, status: 'todo' })
    expect(lastParam(mocks.tasks).keyword).toBeUndefined()
    w.unmount()
  })

  it('切换标签后按新状态回到第一页；重置筛选不改标签状态', async () => {
    const w = await mountPage(TasksPage)
    w.vm.filters.keyword = '请假'
    w.vm.tab = 'history'
    await w.vm.reload()
    await flushPromises()
    expect(lastParam(mocks.tasks)).toMatchObject({ page: 1, page_size: 10, status: 'history', keyword: '请假' })

    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.tasks)).toMatchObject({ page: 2, status: 'history', keyword: '请假' })

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.tasks)
    expect(p).toMatchObject({ page: 1, status: 'history' })
    expect(p.keyword).toBeUndefined()
    w.unmount()
  })
})
