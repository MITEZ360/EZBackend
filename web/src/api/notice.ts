import { api } from './client'
import type { ListQuery, NoticeRow, PageResult } from './types'

export interface NoticePayload {
  title: string
  content: string
  type: string
  status: number
}

export const noticeApi = {
  list: (query: ListQuery) => api.get<PageResult<NoticeRow>>('/notices', query),
  get: (id: string) => api.get<NoticeRow>(`/notices/${id}`),
  create: (payload: NoticePayload) => api.post<NoticeRow>('/notices', payload),
  update: (id: string, payload: NoticePayload) => api.put<void>(`/notices/${id}`, payload),
  remove: (id: string) => api.del<void>(`/notices/${id}`),
}
