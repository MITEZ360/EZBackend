import { api } from './client'
import type { DictItem, DictTypeRow, ListQuery, PageResult } from './types'

export interface DictTypePayload {
  code: string
  name: string
  remark?: string
  status: number
}

export interface DictItemPayload {
  typeCode: string
  label: string
  value: string
  tagColor?: string
  sort: number
  status: number
  remark?: string
}

export const dictApi = {
  types: (query: ListQuery) => api.get<PageResult<DictTypeRow>>('/dicts/types', query),
  createType: (payload: DictTypePayload) => api.post<DictTypeRow>('/dicts/types', payload),
  updateType: (id: string, payload: DictTypePayload) => api.put<void>(`/dicts/types/${id}`, payload),
  removeType: (id: string) => api.del<void>(`/dicts/types/${id}`),
  items: (code: string) => api.get<DictItem[]>(`/dicts/types/${code}/items`),
  createItem: (payload: DictItemPayload) => api.post<DictItem>('/dicts/items', payload),
  updateItem: (id: string, payload: DictItemPayload) => api.put<void>(`/dicts/items/${id}`, payload),
  removeItem: (id: string) => api.del<void>(`/dicts/items/${id}`),
  /** 前端下拉数据（公开接口，带缓存） */
  data: (code: string) => api.get<DictItem[]>(`/public/dicts/${code}`),
}
