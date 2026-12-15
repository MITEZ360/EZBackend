import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n } from '@/i18n'

/**
 * 任务页是两个并列列表（任务列表 + 执行日志弹窗），迁移到 usePagedList 时
 * 用了别名解构（rows: logs、pager: logPager），最容易接错线：
 *  1. 挂载按第一页取任务；
 *  2. 打开日志按 jobId 取第一页，日志翻页带 jobId；
 *  3. 换一个任务看日志时回到第一页，不能沿用上一个任务的页码。
 */

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  handlers: vi.fn(),
  logs: vi.fn(),
}))

vi.mock('@/api/ops', () => ({
  jobApi: {
    list: mocks.list,
    handlers: mocks.handlers,
    logs: mocks.logs,
    create: vi.fn(),
    update: vi.fn(),
    setStatus: vi.fn(),
    run: vi.fn(),
    remove: vi.fn(),
  },
}))

vi.mock('@/directives/perm', () => ({
  permDirective: { mounted: () => {}, updated: () => {} },
}))

import JobPage from '@/modules/job/pages/index.vue'

function job(id: string, name: string) {
  return { id, name, cron: '0 2 * * *', handler: 'cleanup', status: 1, runCount: 10, failCount: 1 }
}

async function mountPage() {
  mocks.list.mockResolvedValue({ list: [job('j1', '清理过期日志')], total: 25 })
  mocks.handlers.mockResolvedValue(['cleanup'])
  mocks.logs.mockResolvedValue({
    list: [{ id: 'l1', jobId: 'j1', startedAt: new Date().toISOString(), status: 1, costMs: 12, output: 'ok' }],
    total: 25,
  })
  const w = mount(JobPage, {
    global: { plugins: [i18n, ElementPlus] },
    attachTo: document.body,
  })
  await flushPromises()
  return w
}

describe('定时任务页', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mocks.list.mockReset()
    mocks.handlers.mockReset()
    mocks.logs.mockReset()
  })

  it('挂载后按第一页取任务并渲染行', async () => {
    const w = await mountPage()
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(mocks.list.mock.calls[0][0]).toMatchObject({ page: 1, page_size: 10 })
    expect(w.text()).toContain('清理过期日志')
    w.unmount()
  })

  it('筛选后回到第一页，空筛选项不下发', async () => {
    const w = await mountPage()
    await w.vm.changePage(3)
    await flushPromises()
    expect(mocks.list.mock.calls[1][0].page).toBe(3)

    mocks.list.mockClear()
    w.vm.filters.keyword = '清理'
    w.vm.filters.status = 0
    await w.vm.reload()
    await flushPromises()

    const p = mocks.list.mock.calls[0][0]
    expect(p).toMatchObject({ page: 1, page_size: 10, keyword: '清理', status: 0 })
    w.unmount()
  })

  it('打开日志按 jobId 取第一页，翻页带同一 jobId', async () => {
    const w = await mountPage()
    await w.vm.openLogs(job('j1', '清理过期日志'))
    await flushPromises()

    expect(mocks.logs).toHaveBeenCalledTimes(1)
    expect(mocks.logs.mock.calls[0][0]).toMatchObject({ jobId: 'j1', page: 1, page_size: 10 })

    await w.vm.changeLogPage(2)
    await flushPromises()
    expect(mocks.logs.mock.calls[1][0]).toMatchObject({ jobId: 'j1', page: 2 })
    w.unmount()
  })

  it('换任务看日志时回到第一页', async () => {
    const w = await mountPage()
    await w.vm.openLogs(job('j1', '清理过期日志'))
    await flushPromises()
    await w.vm.changeLogPage(3)
    await flushPromises()

    mocks.logs.mockClear()
    await w.vm.openLogs(job('j2', '同步用户'))
    await flushPromises()

    expect(mocks.logs.mock.calls[0][0]).toMatchObject({ jobId: 'j2', page: 1, page_size: 10 })
    w.unmount()
  })
})
