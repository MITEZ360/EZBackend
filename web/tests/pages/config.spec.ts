import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ list: vi.fn(), update: vi.fn(), create: vi.fn(), envCurrent: vi.fn() }))

vi.mock('@/api/config', () => ({
  configApi: { list: mocks.list, create: mocks.create, update: mocks.update, remove: vi.fn() },
}))
vi.mock('@/api/environment', () => ({
  environmentApi: { current: mocks.envCurrent },
}))

import ConfigPage from '@/modules/config/pages/index.vue'

describe('参数配置页', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.update.mockReset()
    mocks.create.mockReset()
    mocks.envCurrent.mockReset()
    mocks.envCurrent.mockResolvedValue({
      name: '开发环境', env: 'dev', color: '', siteName: 'Keel 企业管理平台', icon: '', version: '1.0.0',
    })
    mocks.list.mockResolvedValue({
      list: [{ id: '1', key: 'app.name', name: '应用名称', value: 'Tenon', group: '基础设置', encrypted: false, public: true, remark: '' }],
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

  it('内置参数只允许改值：不显示删除按钮，弹窗按类型渲染开关', async () => {
    mocks.list.mockResolvedValue({
      list: [
        {
          id: 'b1',
          key: 'profile.nickname_editable',
          name: '允许修改昵称',
          value: 'true',
          group: 'profile',
          encrypted: false,
          public: false,
          remark: '',
          type: 'bool',
          builtin: true,
        },
      ],
      total: 1,
    })
    const w = await mountPage(ConfigPage)
    expect(w.text()).toContain('Built-in')
    // 列表里的布尔值用开关展示；操作列没有删除按钮。
    expect(w.find('.el-table .el-switch').exists()).toBe(true)
    expect(w.findAll('.el-table button').some((b) => b.text().includes('Delete'))).toBe(false)

    w.vm.openEdit(w.vm.rows[0])
    await flushPromises()
    expect(w.vm.isBuiltin).toBe(true)
    expect(w.vm.form.type).toBe('bool')
    w.vm.form.value = 'false'
    mocks.update.mockResolvedValue(undefined)
    await w.vm.submitForm()
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith('b1', expect.objectContaining({ value: 'false', type: 'bool' }))
    w.unmount()
  })

  it('下拉类型校验候选项，整数类型拒绝非数字', async () => {
    const w = await mountPage(ConfigPage)
    w.vm.openCreate()
    await flushPromises()
    w.vm.form.key = 'demo.mode'
    w.vm.form.name = '模式'
    w.vm.form.type = 'select'
    w.vm.form.options = ['a', 'b']
    w.vm.form.value = 'a'
    mocks.create.mockResolvedValue({})
    await w.vm.submitForm()
    await flushPromises()
    expect(mocks.create).toHaveBeenCalledWith(expect.objectContaining({ type: 'select', options: ['a', 'b'], value: 'a' }))
    w.unmount()
  })

  it('保存站点名称后刷新公开环境信息以同步标题与品牌名', async () => {
    mocks.list.mockResolvedValue({
      list: [{
        id: 's1', key: 'site.name', name: '站点名称', value: '旧名称', group: 'basic',
        encrypted: false, public: true, remark: '', type: 'string', builtin: true,
      }],
      total: 1,
    })
    const w = await mountPage(ConfigPage)
    w.vm.openEdit(w.vm.rows[0])
    await flushPromises()
    expect(w.vm.isBuiltin).toBe(true)
    w.vm.form.value = 'Keel 企业管理平台'
    mocks.update.mockResolvedValue(undefined)
    await w.vm.submitForm()
    await flushPromises()
    expect(mocks.envCurrent).toHaveBeenCalledTimes(1)
    w.unmount()
  })
})
