import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn() }))

vi.mock('@/api/system', () => ({
  configApi: { list: mocks.list, create: vi.fn(), update: vi.fn(), remove: vi.fn() },
}))

import ConfigPage from '@/modules/config/pages/index.vue'

describe('参数配置页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.list.mockResolvedValue({
      list: [{ key: 'app.name', name: '应用名称', value: 'Tenon', group: '基础设置', encrypted: false, remark: '' }],
      total: 100,
    })
  })

  it('挂载后按第一页取数，并从结果累积分组候选项', async () => {
    const w = await mountPage(ConfigPage)
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.list)).toMatchObject({ page: 1, page_size: 20, group: undefined })
    expect(w.vm.groups).toEqual(['基础设置'])
    expect(w.text()).toContain('应用名称')
    w.unmount()
  })

  it('分组筛选随请求下发，翻页后分组候选项保留并继续累积', async () => {
    const w = await mountPage(ConfigPage)
    mocks.list.mockResolvedValue({
      list: [{ key: 'mail.host', name: 'SMTP 主机', value: 'smtp.x', group: '邮件', encrypted: false }],
      total: 100,
    })
    w.vm.filters.keyword = 'smtp'
    w.vm.filters.group = '邮件'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.list)).toMatchObject({ page: 2, keyword: 'smtp', group: '邮件' })
    expect(w.vm.groups).toEqual(['基础设置', '邮件'].sort())

    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.list)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.keyword).toBeUndefined()
    expect(p.group).toBeUndefined()
    w.unmount()
  })
})
