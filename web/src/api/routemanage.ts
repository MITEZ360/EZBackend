import { api } from './client'
import type { ListQuery, PolicyPage, RoutePage } from './types'

export const routeApi = {
  list: (query: ListQuery & { method?: string; group?: string; kind?: string }) =>
    api.get<RoutePage>('/routes', query),
  /** 接口鉴权配置：当前值、代码默认值与可改性 */
  policies: () => api.get<PolicyPage>('/routes/policies'),
  setPolicy: (body: {
    method: string
    path: string
    kind: string
    perm?: string
    reason?: string
    remark?: string
  }) => api.put<{ message: string }>('/routes/policies', body),
  resetPolicy: (method: string, path: string) =>
    api.del<{ message: string }>('/routes/policies', { method, path }),
}
