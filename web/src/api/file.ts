import { api } from './client'
import type { FileRow, ListQuery, PageResult } from './types'

export const fileApi = {
  list: (query: ListQuery) => api.get<PageResult<FileRow>>('/files', query),
  upload: (form: FormData) => api.upload<FileRow>('/files', form),
  remove: (id: string) => api.del<void>(`/files/${id}`),
  download: (id: string) => api.download(`/files/${id}/download`),
}
