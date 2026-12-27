import { api } from './client'
import type { ConfigApplyResult, ConfigListResult } from './types'

export const configApi = {
  items: () => api.get<ConfigListResult>('/ops/config/items'),
  save: (items: { key: string; value: string }[]) =>
    api.put<ConfigApplyResult>('/ops/config/items', { items }),
  reload: () => api.post<ConfigApplyResult>('/ops/config/reload'),
}
