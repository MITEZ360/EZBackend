import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  items: vi.fn(),
  save: vi.fn(),
  reload: vi.fn(),
  envCurrent: vi.fn(),
  dispatch: vi.fn(),
}))

vi.mock('@/api/configcenter', () => ({
  configApi: { items: mocks.items, save: mocks.save, reload: mocks.reload },
}))
vi.mock('@/api/cluster', () => ({
  clusterApi: { dispatch: mocks.dispatch },
}))
vi.mock('@/api/environment', () => ({
  environmentApi: { current: mocks.envCurrent, switchable: vi.fn(), list: vi.fn(), create: vi.fn(), update: vi.fn(), remove: vi.fn() },
}))

import ConfigCenterPage from '@/modules/configcenter/pages/index.vue'
import SystemIconField from '@/components/SystemIconField.vue'

function groups(icon = '') {
  return [
    {
      name: 'basic',
      label: '基础',
      description: '',
      items: [
        {
          key: 'app.name', group: 'basic', name: '服务名称', description: '', type: 'string',
          default: '', hot: false, restart: true, secret: false, value: '消息平台',
          source: 'file', overridden: false, editable: true,
        },
        {
          key: 'app.icon', group: 'basic', name: '系统图标', description: '', type: 'string',
          default: '', hot: true, restart: false, secret: false, value: icon,
          source: 'default', overridden: false, editable: true,
        },
      ],
    },
  ]
}

describe('运行参数页：系统图标', () => {
  beforeEach(() => {
    mocks.items.mockReset()
    mocks.save.mockReset()
    mocks.envCurrent.mockReset()
    mocks.dispatch.mockReset()
    mocks.items.mockResolvedValue({ groups: groups(), deploy: { items: [], note: '' } })
    mocks.envCurrent.mockResolvedValue({
      name: '开发环境', env: 'dev', color: '', siteName: '消息平台', icon: '/uploads/brand/new.png', version: '1.0.0',
    })
  })

  it('app.icon 渲染专用图标控件；保存后刷新公开环境信息', async () => {
    const w = await mountPage(ConfigCenterPage)
    const field = w.findComponent(SystemIconField)
    expect(field.exists()).toBe(true)
    expect(field.props('fallback')).toBe('消息平台')

    field.vm.$emit('update:modelValue', '/uploads/brand/new.png')
    await flushPromises()
    mocks.save.mockResolvedValue({ applied: ['app.icon'], needRestart: [], changed: 1, configVersion: 2, message: '已应用' })
    await w.vm.save()
    await flushPromises()

    expect(mocks.save).toHaveBeenCalledWith([{ key: 'app.icon', value: '/uploads/brand/new.png' }])
    expect(mocks.envCurrent).toHaveBeenCalled()
    w.unmount()
  })
})
