import type { InternalAxiosRequestConfig } from 'axios'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { setLocale } from '@/i18n'

// 提示层不是本测试的对象，但它的调用次数是行为的一部分（silent 要真的静音）
const toast = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessage: toast }))

import { adapterHolder } from '../setup'
import { ApiError, api, request, setUnauthorizedHandler, tokenStore } from '@/api/client'

interface Reply {
  status: number
  data: unknown
}

/**
 * 假适配器：把 axios 从「网络」上摘掉。
 *
 * 走的是 axios 真实的请求/响应拦截器链路，所以被测的是我们自己的拦截逻辑，
 * 不是 mock 出来的近路。
 */
const calls: InternalAxiosRequestConfig[] = []
let reply: (cfg: InternalAxiosRequestConfig) => Reply | Promise<Reply> = () => ({
  status: 200,
  data: { code: 0, data: null },
})

adapterHolder.handler = async (cfg) => {
  calls.push(cfg as InternalAxiosRequestConfig)
  const r = await reply(cfg as InternalAxiosRequestConfig)
  const response = {
    data: r.data,
    status: r.status,
    statusText: '',
    headers: {},
    config: cfg,
  }
  if (r.status >= 200 && r.status < 300) return response
  // axios 的拦截器只认这一形状的拒绝
  throw { isAxiosError: true, config: cfg, response, message: `Request failed with status code ${r.status}` }
}

/** 按 url 分派的简化写法 */
function route(map: Record<string, Reply | ((cfg: InternalAxiosRequestConfig) => Reply)>) {
  reply = (cfg) => {
    const path = (cfg.url ?? '').replace('/api/v1', '')
    const hit = map[path] ?? map['*']
    if (!hit) return { status: 200, data: { code: 0, data: null } }
    return typeof hit === 'function' ? hit(cfg) : hit
  }
}

const ok = (data: unknown): Reply => ({ status: 200, data: { code: 0, message: 'ok', data } })

beforeEach(() => {
  setLocale('zh-CN')
  localStorage.clear()
  calls.length = 0
  toast.error.mockReset()
  setUnauthorizedHandler(() => {})
  reply = () => ok(null)
})

describe('请求拦截器', () => {
  it('有令牌就带上 Authorization，并按界面语言带协商头', async () => {
    tokenStore.save('tk-1', 'rt-1')
    await api.get('/ping')

    const cfg = calls[0]
    expect(cfg.headers.Authorization).toBe('Bearer tk-1')
    expect(cfg.headers['X-Locale']).toBe('zh-CN')
    expect(cfg.headers['Accept-Language']).toBe('zh-CN')
  })

  it('没令牌时不带 Authorization（登录页不能发空 Bearer）', async () => {
    await api.get('/ping')
    expect(calls[0].headers.Authorization).toBeUndefined()
  })
})

describe('响应解包与错误映射', () => {
  it('业务码为 0 时只返回 data', async () => {
    route({ '/thing': ok({ id: 1 }) })
    await expect(api.get('/thing')).resolves.toEqual({ id: 1 })
  })

  it('业务码非 0 抛 ApiError，携带业务码与 HTTP 状态', async () => {
    route({ '/thing': { status: 200, data: { code: 40301, message: '没有权限', data: { need: 'role' } } } })
    const err = await api.get('/thing').catch((e) => e)

    expect(err).toBeInstanceOf(ApiError)
    expect(err.code).toBe(40301)
    expect(err.status).toBe(200)
    expect(err.detail).toEqual({ need: 'role' })
    expect(err.message).toBe('没有权限')
  })

  it('HTTP 错误优先用后端文案，没有就用兜底文案', async () => {
    route({ '/a': { status: 500, data: { code: 50000, message: '数据库炸了' } } })
    await expect(api.get('/a')).rejects.toMatchObject({ message: '数据库炸了', status: 500 })

    route({ '/b': { status: 502, data: '<html>bad gateway</html>' } })
    await expect(api.get('/b')).rejects.toMatchObject({ message: expect.stringContaining('502') })
  })

  it('网络异常（无 status）给出可读提示而不是 "undefined"', async () => {
    reply = () => {
      throw { isAxiosError: true, config: { url: '/x' }, message: 'Network Error' }
    }
    const err = await api.get('/x').catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(0)
    expect(err.message).toContain('网络')
  })

  it('默认弹全局提示；silent 请求不弹（页面要自己处理）', async () => {
    route({ '/a': { status: 400, data: { code: 40001, message: '参数不对' } } })
    await api.get('/a').catch(() => {})
    expect(toast.error).toHaveBeenCalledTimes(1)

    toast.error.mockReset()
    await api.get('/a', undefined, { silent: true }).catch(() => {})
    expect(toast.error).not.toHaveBeenCalled()
  })
})

describe('401：换令牌后重放，且并发只刷新一次', () => {
  it('刷新成功 -> 用新令牌重放原请求', async () => {
    tokenStore.save('old', 'rt')
    let first = true
    route({
      '/auth/refresh': () => ok({ accessToken: 'new', refreshToken: 'rt2' }),
      '/data': () => {
        if (first) {
          first = false
          return { status: 401, data: { code: 40100, message: 'expired' } }
        }
        return ok({ v: 1 })
      },
    })

    await expect(api.get('/data')).resolves.toEqual({ v: 1 })
    expect(tokenStore.access()).toBe('new')
    expect(tokenStore.refresh()).toBe('rt2')
    // 原请求被重放了一次，且换上了新令牌
    const replay = calls.filter((c) => c.url === '/data')[1]
    expect(replay.headers.Authorization).toBe('Bearer new')
  })

  it('并发多个 401 只触发一次刷新', async () => {
    tokenStore.save('tk-concurrent', 'rt')
    let refreshed = 0
    route({
      '/auth/refresh': () => {
        refreshed += 1
        return ok({ accessToken: 'new', refreshToken: 'rt2' })
      },
      '*': (cfg) =>
        cfg.headers.Authorization === 'Bearer new'
          ? ok({ ok: true })
          : { status: 401, data: { code: 40100, message: 'expired' } },
    })

    // 三个请求同时拿到 401：没有单飞就会轮换三次，后两次用废掉的 refreshToken 失败
    const results = await Promise.all([api.get('/a'), api.get('/b'), api.get('/c')])
    expect(results).toHaveLength(3)
    expect(refreshed).toBe(1)
  })

  it('刷新失败后晚到的 401 直接退出，不会拿着过期令牌反复重放', async () => {
    const onExpired = vi.fn()
    setUnauthorizedHandler(onExpired)
    // 先用一个令牌把「刷新失败」这条路走完，再让同一个令牌撞一次迟到的 401
    tokenStore.save('tk-late', 'rt')
    route({
      '/auth/refresh': { status: 401, data: { code: 40100, message: 'refresh expired' } },
      '*': { status: 401, data: { code: 40100, message: 'expired' } },
    })
    await api.get('/first').catch(() => {})
    expect(onExpired).toHaveBeenCalledOnce()

    // 第二轮：refreshToken 已被清掉，但请求还带着旧令牌出门
    tokenStore.save('tk-late', '')
    await expect(api.get('/late')).rejects.toMatchObject({ code: 40100 })
    expect(onExpired).toHaveBeenCalledTimes(2)
  })

  it('没有 refreshToken -> 清空会话并回调，抛 40100', async () => {
    const onExpired = vi.fn()
    setUnauthorizedHandler(onExpired)
    tokenStore.save('tk-no-refresh', '')
    route({ '*': { status: 401, data: { code: 40100, message: 'expired' } } })

    const err = await api.get('/a').catch((e) => e)
    expect(err.code).toBe(40100)
    expect(onExpired).toHaveBeenCalledOnce()
    expect(tokenStore.access()).toBe('')
  })

  it('刷新失败也走同一条退出路径，而不是原地死循环', async () => {
    const onExpired = vi.fn()
    setUnauthorizedHandler(onExpired)
    tokenStore.save('tk-refresh-fails', 'rt')
    route({
      '/auth/refresh': { status: 401, data: { code: 40100, message: 'refresh expired' } },
      '*': { status: 401, data: { code: 40100, message: 'expired' } },
    })

    await expect(api.get('/a')).rejects.toMatchObject({ code: 40100 })
    expect(onExpired).toHaveBeenCalledOnce()
  })

  it('登录接口的 401 是业务失败，不能拿去换令牌', async () => {
    tokenStore.save('old', 'rt')
    route({ '/auth/login': { status: 401, data: { code: 40102, message: '密码错误' } } })

    const err = await api.post('/auth/login', { username: 'a', password: 'b' }).catch((e) => e)
    expect(err.code).toBe(40102)
    // 没有发出刷新请求
    expect(calls.some((c) => c.url === '/auth/refresh')).toBe(false)
    // 登录失败也不该把已有会话清掉
    expect(tokenStore.access()).toBe('old')
  })
})

describe('其它入口', () => {
  it('download 走 blob，不解包信封', async () => {
    const blob = new Blob(['x'])
    reply = (cfg) => {
      expect(cfg.responseType).toBe('blob')
      return { status: 200, data: blob }
    }
    await expect(api.download('/export')).resolves.toBe(blob)
  })

  it('upload 用 multipart 且不带默认 JSON Content-Type', async () => {
    await api.upload('/upload', new FormData())
    expect(calls[0].headers['Content-Type']).toBe('multipart/form-data')
  })

  it('request 支持自定义方法', async () => {
    route({ '/patch': ok(true) })
    await expect(request({ url: '/patch', method: 'PATCH', data: {} })).resolves.toBe(true)
    expect(calls[0].method).toBe('patch')
  })
})
