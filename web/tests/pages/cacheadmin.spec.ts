import { flushPromises } from '@vue/test-utils'
import { ElMessageBox } from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({ keys: vi.fn(), overview: vi.fn(), flush: vi.fn() }))

vi.mock('@/api/cacheadmin', () => ({
  cacheApi: {
    keys: mocks.keys,
    overview: mocks.overview,
    remove: vi.fn(),
    flush: mocks.flush,
  },
}))

import CacheAdminPage from '@/modules/cacheadmin/pages/index.vue'

describe('缓存管理页', () => {
  beforeEach(() => {
    mocks.keys.mockReset()
    mocks.overview.mockReset()
    mocks.flush.mockReset()
    mocks.keys.mockResolvedValue({
      list: [{ key: 'user:1', namespace: 'user', type: 'string', size: 12, ttl: -1 }],
      total: 100,
      truncated: true,
    })
    mocks.overview.mockResolvedValue({
      kind: 'local', prefix: '', version: '', dbKeys: 1, usedMemory: 0, hits: 0, misses: 0,
      capacity: 1000, keys: 1, expiring: 0, persistent: 1, keyBytes: 12, truncated: false, namespaces: [],
    })
  })

  it('挂载后同时拉取概况与第一页键列表，并同步 truncated 标记', async () => {
    const w = await mountPage(CacheAdminPage)
    expect(mocks.keys).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.keys)).toMatchObject({ page: 1, page_size: 20, keyword: undefined, namespace: undefined })
    expect(mocks.overview).toHaveBeenCalledTimes(1)
    expect(w.vm.truncated).toBe(true)
    w.unmount()
  })

  it('关键字去空白后下发，命名空间筛选与翻页生效', async () => {
    const w = await mountPage(CacheAdminPage)
    w.vm.filters.keyword = ' user '
    w.vm.filters.namespace = 'user'
    await w.vm.changePage(2)
    await flushPromises()
    expect(lastParam(mocks.keys)).toMatchObject({ page: 2, keyword: 'user', namespace: 'user' })

    // 清理后 truncated 标记应随后端响应复位
    mocks.keys.mockResolvedValue({ list: [], total: 0, truncated: false })
    await w.vm.resetFilters()
    await flushPromises()
    const p = lastParam(mocks.keys)
    expect(p).toMatchObject({ page: 1, page_size: 20 })
    expect(p.keyword).toBeUndefined()
    expect(p.namespace).toBeUndefined()
    expect(w.vm.truncated).toBe(false)
    w.unmount()
  })

  it('清空缓存要求输入确认词，取消或输入不符时不调用清理接口', async () => {
    const w = await mountPage(CacheAdminPage)
    mocks.flush.mockResolvedValue({ deleted: 2 })
    const prompt = vi.spyOn(ElMessageBox, 'prompt')
      .mockRejectedValueOnce(new Error('cancel'))
      .mockRejectedValueOnce(new Error('input does not match'))
      .mockResolvedValueOnce({ value: 'yes', action: 'confirm' } as never)

    await w.vm.flushNamespace('sess', 2)
    await w.vm.flushNamespace('sess', 2)
    expect(mocks.flush).not.toHaveBeenCalled()
    expect(prompt.mock.calls[0][2]?.inputPlaceholder).toBe('yes')

    await w.vm.flushNamespace('sess', 2)
    expect(mocks.flush).toHaveBeenCalledWith('sess')
    prompt.mockRestore()
  })

  it('Cloudflare KV 后端按远端缓存展示且提示一致性限制', async () => {
    mocks.overview.mockResolvedValue({
      kind: 'cloudflare_kv', prefix: 'tenon', version: '', dbKeys: 0, usedMemory: 0, hits: 0, misses: 0,
      capacity: 0, keys: 1, expiring: 1, persistent: 0, keyBytes: 0, truncated: false, namespaces: [],
    })
    const w = await mountPage(CacheAdminPage)
    expect(w.text()).toContain('Cloudflare KV')
    expect(w.text()).toContain('Eventually consistent')
    w.unmount()
  })
})
