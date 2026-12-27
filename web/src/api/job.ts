import { api } from './client'
import type { JobLogRow, JobRow, ListQuery, PageResult } from './types'

export interface JobPayload {
  name: string
  cron: string
  handler: string
  params?: string
  status: number
  remark?: string
}

export const jobApi = {
  list: (query: ListQuery) => api.get<PageResult<JobRow>>('/jobs', query),
  handlers: () => api.get<string[]>('/jobs/handlers'),
  create: (payload: JobPayload) => api.post<JobRow>('/jobs', payload),
  update: (id: string, payload: JobPayload) => api.put<void>(`/jobs/${id}`, payload),
  remove: (id: string) => api.del<void>(`/jobs/${id}`),
  setStatus: (id: string, status: number) => api.put<void>(`/jobs/${id}/status`, { status }),
  run: (id: string) => api.post<unknown>(`/jobs/${id}/run`),
  logs: (query: ListQuery & { jobId?: string }) =>
    api.get<PageResult<JobLogRow>>('/jobs/logs', query),
}
