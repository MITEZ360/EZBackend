import { api } from './client'
import type { GovReleaseView } from './govconfig'

/**
 * 动态路由接口（后端模块 route）。
 *
 * 导出名带 gov 前缀：ops.ts 里也有一个 routeApi，那个是"静态路由清单与
 * 鉴权策略"（routemanage），与这里的"网关动态路由规则"是两件事，同名会
 * 让阅读者反复确认到底是哪一个。
 */

/** 一条按版本分流的分配项，权重只表达比例 */
export interface GovSplit {
  version: string
  weight: number
}

export interface GovRouteView {
  id: string
  name: string
  priority: number
  /** 可选主机匹配条件，支持精确域名与 *.example.com；空表示任意主机 */
  host?: string
  prefix: string
  /** 逗号分隔的方法白名单，空表示不限 */
  methods?: string
  /** JSON 对象字符串 */
  headers?: string
  query?: string
  service: string
  version?: string
  /** 分流表（JSON 字符串），优先级高于 version */
  splits?: string
  weight: number
  strip: boolean
  timeoutMs: number
  retries: number
  status: 'draft' | 'published' | 'archived' | string
  createdAt: string
  updatedAt: string
}

export interface GovRoutePayload {
  name: string
  priority: number
  host?: string
  prefix: string
  methods: string[]
  headers: Record<string, string>
  query: Record<string, string>
  service: string
  version: string
  splits?: GovSplit[]
  weight: number
  strip: boolean
  timeoutMs: number
  retries: number
  status: string
}

/** 编译后的规则：与规则表同构，但方法/条件已解析成结构化形态 */
export interface GovCompiledRoute {
  id: string
  name: string
  priority: number
  host?: string
  prefix: string
  methods?: string[]
  headers?: Record<string, string>
  query?: Record<string, string>
  service: string
  version?: string
  splits?: GovSplit[]
  weight: number
  strip: boolean
  timeoutMs: number
  retries: number
}

export const govRouteApi = {
  list: () => api.get<{ list: GovRouteView[] }>('/gov/routes').then((r) => r.list ?? []),

  create: (payload: GovRoutePayload) => api.post<GovRouteView>('/gov/routes', payload),

  update: (id: string, payload: GovRoutePayload) =>
    api.put<GovRouteView>(`/gov/routes/${id}`, payload),

  remove: (id: string) => api.del<unknown>(`/gov/routes/${id}`),

  /** 只校验不落库，返回编译后的匹配顺序 */
  compile: (routes: GovRoutePayload[]) =>
    api.post<{ routes: GovCompiledRoute[]; count: number }>('/gov/routes/compile', routes),

  publish: (payload: { targets: string[]; note: string }) =>
    api.post<GovReleaseView>('/gov/routes/publish', payload),

  releases: () => api.get<{ list: GovReleaseView[] }>('/gov/releases').then((r) => r.list ?? []),

  promote: (id: string) => api.post<GovReleaseView>(`/gov/releases/${id}/promote`),

  rollback: (id: string) => api.post<GovReleaseView>(`/gov/releases/${id}/rollback`),
}
