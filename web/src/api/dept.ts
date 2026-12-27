import { api } from './client'
import type { DeptNode } from './types'

export interface DeptPayload {
  parentId: string
  name: string
  leader?: string
  phone?: string
  email?: string
  sort: number
  status: number
}

export const deptApi = {
  tree: () => api.get<DeptNode[]>('/depts/tree'),
  create: (payload: DeptPayload) => api.post<DeptNode>('/depts', payload),
  update: (id: string, payload: DeptPayload) => api.put<void>(`/depts/${id}`, payload),
  remove: (id: string) => api.del<void>(`/depts/${id}`),
  /** 下拉用，结构同树 */
  options: () => api.get<DeptNode[]>('/options/depts'),
}
