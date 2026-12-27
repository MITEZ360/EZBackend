import { api } from './client'
import type { MenuNode } from './types'

export interface MenuPayload {
  parentId: string
  name: string
  type: 'dir' | 'menu' | 'button'
  path?: string
  component?: string
  icon?: string
  perm?: string
  sort: number
  visible?: boolean
  keepAlive?: boolean
  status?: number
}

export const menuApi = {
  list: () => api.get<MenuNode[]>('/menus'),
  tree: () => api.get<MenuNode[]>('/menus/tree'),
  create: (payload: MenuPayload) => api.post<MenuNode>('/menus', payload),
  update: (id: string, payload: MenuPayload) => api.put<void>(`/menus/${id}`, payload),
  remove: (id: string) => api.del<void>(`/menus/${id}`),
}
