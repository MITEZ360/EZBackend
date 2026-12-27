import { api } from './client'
import type { EnvPublic, EnvRow, ListQuery, PageResult } from './types'

export interface EnvPayload {
  name: string
  env: string
  scheme: 'http' | 'https'
  host: string
  port: number
  color: string
  sort: number
  status: number
  remark?: string
}

export const environmentApi = {
  /** 本环境标识：公开接口，登录页也要用 */
  current: () => api.get<EnvPublic>('/public/environment', undefined, { silent: true }),
  list: (query: ListQuery) => api.get<PageResult<EnvRow>>('/environments', query),
  /** 可跳转环境（登录后）：设置页未授权时页头仍能切换 */
  switchable: () => api.get<EnvRow[]>('/environments/switchable'),
  /** 本机候选 IPv4：编辑本环境地址时给下拉用 */
  localIPs: () => api.get<string[]>('/environments/local-ips'),
  create: (payload: EnvPayload) => api.post<EnvRow>('/environments', payload),
  update: (id: string, payload: EnvPayload) => api.put<void>(`/environments/${id}`, payload),
  remove: (id: string) => api.del<void>(`/environments/${id}`),
}
