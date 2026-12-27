import { api } from './client'
import type { ConfigRow, ConfigValueType, ListQuery, PageResult } from './types'

export interface ConfigPayload {
  key: string
  value: string
  name: string
  group: string
  encrypted: boolean
  public: boolean
  remark?: string
  type?: ConfigValueType
  options?: string[]
}

export const configApi = {
  list: (query: ListQuery) => api.get<PageResult<ConfigRow>>('/configs', query),
  create: (payload: ConfigPayload) => api.post<ConfigRow>('/configs', payload),
  update: (id: string, payload: ConfigPayload) => api.put<void>(`/configs/${id}`, payload),
  remove: (id: string) => api.del<void>(`/configs/${id}`),
}
