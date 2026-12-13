import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  __queueForTest,
  __resetTelemetryForTest,
  flush,
  reportError,
  reportPageview,
  setCurrentPage,
  track,
} from '@/utils/telemetry'

// 埋点自身出问题不该影响业务，但也绝不能静默不发送——所以这里验证的是
// 「攒批、脱敏、通道回退」这三件容易写错的事。

beforeEach(() => {
  __resetTelemetryForTest()
  vi.useFakeTimers()
  localStorage.clear()
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('前端埋点', () => {
  it('错误进队列并带上当前页面与类型', () => {
    setCurrentPage('/system/user/:id')
    reportError('vue', new Error('boom'), 'render')

    const q = __queueForTest()
    expect(q).toHaveLength(1)
    expect(q[0].type).toBe('error')
    expect(q[0].kind).toBe('vue')
    expect(q[0].page).toBe('/system/user/:id')
    expect(q[0].message).toContain('boom')
    expect(q[0].message).toContain('render')
  })

  it('超长栈被截断，避免一条错误撑爆请求体', () => {
    const err = new Error('x')
    err.stack = 'a'.repeat(10000)
    reportError('js', err)

    expect(__queueForTest()[0].stack!.length).toBeLessThanOrEqual(4096)
  })

  it('track 入队业务事件，name 与服务端上限一致', () => {
    setCurrentPage('/system/user')
    track('export.done')
    const [ev] = __queueForTest()
    expect(ev.type).toBe('event')
    expect(ev.name).toBe('export.done')
    expect(ev.page).toBe('/system/user')

    // 超长名字按 64 截断：服务端也会截，但前端先截能少传无效数据
    track('x'.repeat(200))
    expect(__queueForTest()[1].name!.length).toBeLessThanOrEqual(64)
  })

  it('track 可显式指定页面，不依赖当前路由', () => {
    setCurrentPage('/dashboard')
    track('bulk.delete', '/system/user')
    expect(__queueForTest()[0].page).toBe('/system/user')
  })

  it('页面访问按比例采样，不总是上报', () => {
    const spy = vi.spyOn(Math, 'random')
    spy.mockReturnValue(0.5) // 大于 0.1 阈值
    reportPageview('/dashboard')
    expect(__queueForTest()).toHaveLength(0)

    spy.mockReturnValue(0.05)
    reportPageview('/dashboard')
    expect(__queueForTest()).toHaveLength(1)
  })

  it('flush 优先走 sendBeacon，失败退回 fetch keepalive', async () => {
    const beacon = vi.fn().mockReturnValue(false)
    Object.defineProperty(navigator, 'sendBeacon', { value: beacon, configurable: true })
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)

    reportError('js', new Error('boom'))
    flush()

    expect(beacon).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [, init] = fetchMock.mock.calls[0]
    expect(init.keepalive).toBe(true)
    expect(__queueForTest()).toHaveLength(0)
  })

  it('队列空了不发送任何请求', () => {
    const beacon = vi.fn()
    Object.defineProperty(navigator, 'sendBeacon', { value: beacon, configurable: true })
    flush()
    expect(beacon).not.toHaveBeenCalled()
  })
})
