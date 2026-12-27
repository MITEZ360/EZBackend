import { api } from './client'
import type { ListQuery, PageResult, RoleRow } from './types'

export interface RolePayload {
  code: string
  name: string
  description?: string
  dataScope: number
  sort: number
  status: number
}

export const roleApi = {
  list: (query: ListQuery) => api.get<PageResult<RoleRow>>('/roles', query),
  get: (id: string) => api.get<RoleRow>(`/roles/${id}`),
  create: (payload: RolePayload) => api.post<RoleRow>('/roles', payload),
  update: (id: string, payload: RolePayload) => api.put<void>(`/roles/${id}`, payload),
  remove: (id: string) => api.del<void>(`/roles/${id}`),
  /** 角色已勾选的菜单 ID */
  menus: (id: string) => api.get<string[]>(`/roles/${id}/menus`),
  setMenus: (id: string, menuIds: string[]) => api.put<void>(`/roles/${id}/menus`, { menuIds }),
  options: () => api.get<RoleRow[]>('/options/roles'),
}
