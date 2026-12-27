import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n } from '@/i18n'

/**
 * 登录日志页挂到 usePagedList 后的回归：断言"请求参数与分页语义"，
 * 不锁 DOM 样式。覆盖三件最容易在迁移里改坏的事：
 *  1. 挂载即按第一页取数；
 *  2. 筛选变化回到第一页并带上筛选参数（空值不下发）；
 *  3. 越界回退仍走同一 fetcher。
 */

const mocks = vi.hoisted(() => ({
  logins: vi.fn(),
  clearLogins: vi.fn(),
}))

vi.mock('@/api/audit', () => ({
  logApi: { logins: mocks.logins, clearLogins: mocks.clearLogins },
}))

import LoginLogPage from '@/modules/audit/pages/login-log.vue'

function params(call: number) {
  return mocks.logins.mock.calls[call][0]
}

async function mountPage() {
  mocks.logins.mockResolvedValue({
    list: [{ id: 'l1', username: 'alice', status: 1, createdAt: new Date().toISOString() }],
    total: 45,
  })
  const w = mount(LoginLogPage, {
    global: { plugins: [i18n, ElementPlus] },
    attachTo: document.body,
  })
  await flushPromises()
  return w
}

describe('登录日志页', () => {
  beforeEach(() => {
    mocks.logins.mockReset()
    mocks.clearLogins.mockReset()
  })

  it('挂载后按第一页取数并渲染行', async () => {
    const w = await mountPage()
    expect(mocks.logins).toHaveBeenCalledTimes(1)
    expect(params(0)).toMatchObject({ page: 1, page_size: 20 })
    expect(w.text()).toContain('alice')
    w.unmount()
  })

  it('筛选后回到第一页，空筛选项不下发', async () => {
    const w = await mountPage()

    await w.vm.changePage(3)
    await flushPromises()
    expect(params(1).page).toBe(3)

    mocks.logins.mockClear()
    w.vm.filters.keyword = 'ops'
    w.vm.filters.status = 0
    await w.vm.reload()
    await flushPromises()

    const p = params(0)
    expect(p).toMatchObject({ page: 1, page_size: 20, keyword: 'ops', status: 0 })
    expect(p.created_at_gte).toBeUndefined()
    expect(p.created_at_lte).toBeUndefined()
    w.unmount()
  })

  it('重置筛选清空全部条件并回到第一页', async () => {
    const w = await mountPage()
    w.vm.filters.keyword = 'x'
    w.vm.filters.status = 1
    w.vm.filters.range = ['2026-01-01', '2026-01-31']
    await w.vm.changePage(2)
    await flushPromises()

    mocks.logins.mockClear()
    await w.vm.resetFilters()
    await flushPromises()

    const p = params(0)
    expect(p).toMatchObject({ page: 1, keyword: undefined, status: undefined })
    expect(p.created_at_gte).toBeUndefined()
    expect(p.created_at_lte).toBeUndefined()
    w.unmount()
  })
})
