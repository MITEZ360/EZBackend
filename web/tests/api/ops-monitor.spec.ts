import type { InternalAxiosRequestConfig } from 'axios'
import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'

import { adapterHolder } from '../setup'
import { monitorApi } from '@/api/monitor'

const seen: InternalAxiosRequestConfig[] = []
const overview = {
  http: { total: 100, success: 99, failure: 1, successRate: 99, p95Ms: 12.5 },
  db: { total: 200, success: 198, failure: 2, successRate: 99, p95Ms: 3.2 },
  outbound: { total: 10, success: 8, failure: 2, successRate: 80, p95Ms: 240 },
  inflight: 1,
}

beforeEach(() => {
  setLocale('zh-CN')
  seen.length = 0
  adapterHolder.handler = async (cfg) => {
    seen.push(cfg as InternalAxiosRequestConfig)
    return {
      data: { code: 0, data: overview },
      status: 200,
      statusText: '',
      headers: {},
      config: cfg,
    }
  }
})

describe('monitorApi.overview', () => {
  it('打到概览路径并原样返回指标', async () => {
    const got = await monitorApi.overview()
    expect(seen).toHaveLength(1)
    expect(seen[0].url).toContain('/monitor/overview')
    expect(got.http.successRate).toBe(99)
    expect(got.db.total).toBe(200)
    expect(got.outbound.p95Ms).toBe(240)
  })
})
