import { api } from './client'
import type { CacheKeyPage, CacheOverview, ListQuery } from './types'

export const cacheApi = {
  overview: () => api.get<CacheOverview>('/cache/overview'),
  keys: (query: ListQuery & { namespace?: string }) => api.get<CacheKeyPage>('/cache/keys', query),
  remove: (keys: string[]) => api.del<{ deleted: number }>('/cache/keys', { keys }),
  flush: (namespace: string) =>
    api.post<{ deleted: number }>('/cache/flush', { namespace, confirm: true }),
}
