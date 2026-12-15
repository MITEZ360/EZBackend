import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  envs: vi.fn(),
  namespaces: vi.fn(),
  items: vi.fn(),
  saveItems: vi.fn(),
  publish: vi.fn(),
  releases: vi.fn(),
  services: vi.fn(),
}))

vi.mock('@/api/govconfig', () => ({
  govconfigApi: {
    envs: mocks.envs,
    namespaces: mocks.namespaces,
    items: mocks.items,
    saveItems: mocks.saveItems,
    publish: mocks.publish,
    releases: mocks.releases,
    removeItem: vi.fn(),
    createNamespace: vi.fn(),
    removeNamespace: vi.fn(),
    rollback: vi.fn(),
  },
}))

vi.mock('@/api/registry', () => ({
  registryApi: { services: mocks.services },
}))

import GovConfigPage from '@/modules/govconfig/pages/govconfig.vue'

const baseItem = {
  id: 'b1',
  namespace: 'app',
  env: '',
  key: 'flag',
  value: 'on',
  type: 'string',
  encrypted: false,
  scope: 'global',
  service: '',
  updatedBy: 'admin',
}
const baseRate = { ...baseItem, id: 'b2', key: 'rate', value: '10' }
const prodOverride = { ...baseItem, id: 'p1', env: 'prod', key: 'flag', value: 'off' }

describe('配置中心页（环境覆盖）', () => {
  beforeEach(() => {
    mocks.envs.mockReset().mockResolvedValue({ list: ['staging'], current: 'dev' })
    mocks.namespaces.mockReset().mockResolvedValue([
      { id: 'n1', namespace: 'app', desc: '应用配置', createdAt: '', updatedAt: '' },
    ])
    mocks.items.mockReset().mockImplementation((_ns: string, env: string) => {
      if (env === 'prod') return Promise.resolve([prodOverride])
      if (env === 'dev') return Promise.resolve([])
      return Promise.resolve([baseItem, baseRate])
    })
    mocks.releases.mockReset().mockResolvedValue([])
    mocks.publish.mockReset().mockResolvedValue({ id: 'r1', revision: 7 })
    mocks.services.mockReset().mockResolvedValue([])
  })

  it('默认展示基础层，环境页签含治理面环境与已用过的环境', async () => {
    const w = await mountPage(GovConfigPage)
    expect(w.vm.selectedEnv).toBe('')
    expect(w.vm.envTabs).toEqual(['dev', 'prod', 'staging', 'test'])
    expect(w.vm.items.map((i: { key: string }) => i.key)).toEqual(['flag', 'rate'])
    expect(w.vm.items.every((i: { inherited: boolean }) => !i.inherited)).toBe(true)
    expect(mocks.items).toHaveBeenCalledWith('app', '')
    w.unmount()
  })

  it('切到 prod 环境：本环境覆盖生效，未覆盖的键标为继承默认', async () => {
    const w = await mountPage(GovConfigPage)
    w.vm.selectedEnv = 'prod'
    await flushPromises()

    expect(mocks.items).toHaveBeenCalledWith('app', 'prod')
    const rows = w.vm.items as Array<{ key: string; value: string; inherited: boolean }>
    expect(rows.map((r) => r.key)).toEqual(['flag', 'rate'])
    const flag = rows.find((r) => r.key === 'flag')!
    const rate = rows.find((r) => r.key === 'rate')!
    expect(flag.value).toBe('off')
    expect(flag.inherited).toBe(false)
    expect(rate.value).toBe('10')
    expect(rate.inherited).toBe(true)
    w.unmount()
  })

  it('发布按当前环境下发；自定义环境标识需小写合法', async () => {
    const w = await mountPage(GovConfigPage)
    w.vm.selectedEnv = 'prod'
    await flushPromises()
    w.vm.publishNote = 'prod 调整'
    await w.vm.doPublish()
    expect(mocks.publish).toHaveBeenCalledWith({ namespace: 'app', env: 'prod', note: 'prod 调整' })

    w.vm.applyCustomEnv('UAT')
    expect(w.vm.selectedEnv).toBe('uat')
    expect(w.vm.envTabs).toContain('uat')

    // 非法标识被拒绝，选中环境不变
    w.vm.applyCustomEnv('bad/env')
    expect(w.vm.selectedEnv).toBe('uat')
    w.unmount()
  })
})
