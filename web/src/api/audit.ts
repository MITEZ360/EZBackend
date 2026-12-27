import { api } from './client'
import type { ListQuery, LoginLogRow, OnlineSessionRow, OperationLogRow, PageResult } from './types'

export const logApi = {
  logins: (query: ListQuery) => api.get<PageResult<LoginLogRow>>('/logs/login', query),
  clearLogins: (days: number) => api.del<{ deleted: number }>(`/logs/login?days=${days}`),

  operations: (query: ListQuery) =>
    api.get<PageResult<OperationLogRow>>('/logs/operation', query),
  operation: (id: string) => api.get<OperationLogRow>(`/logs/operation/${id}`),
  /**
   * 按链路号取同一次请求的全部审计记录。
   *
   * 单独一个接口而不是在列表上加参数：链路视图要的是「按时间正序的完整序列」，
   * 分页列表的排序、筛选语义都不适合它，混用会让前端拼两次请求。
   */
  trace: (traceId: string) =>
    api.get<{ list: OperationLogRow[]; total: number }>(`/logs/trace/${encodeURIComponent(traceId)}`),
  clearOperations: (days: number) =>
    api.del<{ deleted: number }>(`/logs/operation?days=${days}`),

  online: (query: ListQuery) =>
    api.get<PageResult<OnlineSessionRow>>('/online/sessions', query),
  kick: (id: string) => api.del<void>(`/online/sessions/${id}`),
}
