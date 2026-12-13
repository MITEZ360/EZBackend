import { beforeEach, describe, expect, it, vi } from 'vitest'

/**
 * 存储封装的关键行为是「存储不可用时不抛异常」。
 *
 * Safari 无痕模式与配额已满都会让 localStorage.setItem 抛 QuotaExceededError，
 * 页面直接调用时的表现是"登录成功但下一次请求没令牌"。这里逐条钉住降级路径。
 */

// 每个用例重新加载模块：available 是模块级缓存，跨用例会互相影响
async function freshStorage() {
  vi.resetModules()
  return import('@/utils/storage')
}

describe('存储封装', () => {
  beforeEach(() => {
    window.localStorage.clear()
  })

  it('正常环境下读写删都生效', async () => {
    const s = await freshStorage()
    expect(s.setItem('tenon.test', 'v1')).toBe(true)
    expect(s.getItem('tenon.test')).toBe('v1')
    expect(window.localStorage.getItem('tenon.test')).toBe('v1')

    s.removeItem('tenon.test')
    expect(s.getItem('tenon.test')).toBeNull()
  })

  it('写入抛异常时退回内存，本次会话内仍读得到', async () => {
    const s = await freshStorage()
    // 让 setItem 抛（模拟配额满 / 隐私模式）
    const spy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('quota', 'QuotaExceededError')
    })

    expect(s.setItem('tenon.k', 'v')).toBe(false)
    expect(s.getItem('tenon.k')).toBe('v')

    spy.mockRestore()
  })

  it('整体不可用时也不抛，读返回 null', async () => {
    const s = await freshStorage()
    const spy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })
    const getSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })

    expect(() => s.setItem('tenon.x', '1')).not.toThrow()
    expect(s.getItem('tenon.x')).toBe('1')
    expect(s.getItem('tenon.never')).toBeNull()

    spy.mockRestore()
    getSpy.mockRestore()
  })

  it('getJSON 遇到脏数据返回 fallback，不让解析异常炸掉调用方', async () => {
    const s = await freshStorage()
    window.localStorage.setItem('tenon.bad', '{not json')
    expect(s.getJSON('tenon.bad', { ok: false })).toEqual({ ok: false })

    window.localStorage.setItem('tenon.good', '{"ok":true}')
    expect(s.getJSON('tenon.good', { ok: false })).toEqual({ ok: true })

    expect(s.getJSON('tenon.missing', 7)).toBe(7)
  })
})
