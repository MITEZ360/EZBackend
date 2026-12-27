import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n } from '@/i18n'

/**
 * 页面级测试：只挡接口层，不挡组件。
 *
 * 20 个列表页此前一行测试都没有，而它们承载的是"翻页、筛选、删除后回退页码"
 * 这类最容易被改坏的交互。这里补的是第一个范式：断言请求参数与渲染结果，
 * 而不是断言 DOM 长什么样（样式变了不该让测试红）。
 */

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  remove: vi.fn(),
  tree: vi.fn(),
}))

vi.mock('@/api/role', () => ({
  roleApi: { list: mocks.list, remove: mocks.remove },
}))
vi.mock('@/api/menu', () => ({
  menuApi: { tree: mocks.tree },
}))

// 页面用了 v-perm 指令，测试里给个空实现即可
vi.mock('@/directives/perm', () => ({
  permDirective: { mounted: () => {}, updated: () => {} },
}))

import RolePage from '@/modules/role/pages/index.vue'

function pageOf(call: number) {
  return mocks.list.mock.calls[call][0]
}

async function mountPage() {
  mocks.list.mockResolvedValue({
    list: [{ id: 'r1', code: 'admin', name: '管理员', status: 1, dataScope: 1, sort: 1 }],
    total: 35,
  })
  mocks.tree.mockResolvedValue([])

  const wrapper = mount(RolePage, {
    global: { plugins: [i18n, ElementPlus] },
    attachTo: document.body,
  })
  await flushPromises()
  return wrapper
}

describe('角色列表页', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mocks.list.mockReset()
    mocks.remove.mockReset()
    mocks.tree.mockReset()
  })

  it('挂载后按第一页取数并渲染行', async () => {
    const w = await mountPage()

    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(pageOf(0)).toMatchObject({ page: 1, page_size: 10 })
    expect(w.text()).toContain('管理员')
    w.unmount()
  })

  it('筛选后回到第一页，并把筛选项带进请求', async () => {
    const w = await mountPage()
    expect(pageOf(0).page).toBe(1)

    // 先翻到第三页
    mocks.list.mockClear()
    await w.vm.changePage(3)
    await flushPromises()
    expect(pageOf(0).page).toBe(3)

    // 再改筛选并查询：必须回到第一页，否则会停在"第 3 页 + 只有 1 页结果"的空页
    mocks.list.mockClear()
    w.vm.filters.keyword = 'ops'
    await w.vm.reload()
    await flushPromises()

    expect(pageOf(0)).toMatchObject({ page: 1, keyword: 'ops' })
    w.unmount()
  })

  it('页码越界时自动回退到最后一页', async () => {
    const w = await mountPage()

    // 当前在第 4 页（总 35 条 / 每页 10 条 → 最后一页是 4），数据被删空
    mocks.list.mockResolvedValueOnce({ list: [], total: 20 })
    mocks.list.mockClear()
    await w.vm.changePage(4)
    await flushPromises()

    // 第一次请求 page=4 返回空，回退到 page=2 再取一次
    expect(mocks.list.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(pageOf(1).page).toBe(2)
    w.unmount()
  })

  it('竞态：旧请求后到不覆盖新结果', async () => {
    const w = await mountPage()

    // 第 2 页的请求慢、第 3 页的请求快：慢的最后返回，不能把列表改回第 2 页的数据
    let resolveSlow: (v: unknown) => void = () => {}
    mocks.list
      .mockImplementationOnce(() => new Promise((r) => (resolveSlow = r)))
      .mockImplementationOnce(async () => ({ list: [{ id: 'r3', name: '第三页' }], total: 35 }))

    mocks.list.mockClear()
    void w.vm.changePage(2)
    await w.vm.changePage(3)
    await flushPromises()

    resolveSlow({ list: [{ id: 'r2', name: '第二页' }], total: 35 })
    await flushPromises()

    expect(w.text()).toContain('第三页')
    expect(w.text()).not.toContain('第二页')
    w.unmount()
  })
})
