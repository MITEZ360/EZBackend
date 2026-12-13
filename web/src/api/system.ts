import { api } from './client'
import type {
  ConfigRow,
  DeptNode,
  DictItem,
  DictTypeRow,
  EnvPublic,
  EnvRow,
  ListQuery,
  MenuNode,
  NoticeRow,
  PageResult,
  RoleRow,
} from './types'

/* ------------------------------------------------------------------ 角色 */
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

/* ------------------------------------------------------------------ 菜单 */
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

/* ------------------------------------------------------------------ 部门 */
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

/* ------------------------------------------------------------------ 字典 */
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

/* ------------------------------------------------------------------ 参数 */
export interface ConfigPayload {
  key: string
  value: string
  name: string
  group: string
  encrypted: boolean
  public: boolean
  remark?: string
}

export const configApi = {
  list: (query: ListQuery) => api.get<PageResult<ConfigRow>>('/configs', query),
  create: (payload: ConfigPayload) => api.post<ConfigRow>('/configs', payload),
  update: (id: string, payload: ConfigPayload) => api.put<void>(`/configs/${id}`, payload),
  remove: (id: string) => api.del<void>(`/configs/${id}`),
}

/* ------------------------------------------------------------ 公开配置 */
/** 登录页与全局静态配置：匿名可读，外观默认值也走这条 */
export const publicConfigApi = {
  all: () => api.get<Record<string, string>>('/public/configs', undefined, { silent: true }),
}

/* -------------------------------------------------------- 运行期模块清单 */
/**
 * 本进程实际启用的模块：匿名可读，前端挂载前取一次。
 * Product 为空表示全量产物；Modules 已含常驻模块与依赖补齐。
 */
export const publicModulesApi = {
  list: () =>
    api.get<{ product: string; modules: string[] }>('/public/modules', undefined, {
      silent: true,
    }),
}

/* -------------------------------------------------------- 系统默认外观 */
/**
 * 系统默认外观：管理员统一配置，用户可各自覆盖。
 * 未配置时 theme 为空串，前端回落到环境色/出厂色。
 */
export const themeApi = {
  get: () => api.get<{ theme: string }>('/theme/default'),
  save: (theme: string) => api.put<{ theme: string }>('/theme/default', { theme }),
  reset: () => api.del<void>('/theme/default'),
}

/* ------------------------------------------------------------------ 公告 */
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

/* ------------------------------------------------------------------ 环境 */
export interface EnvPayload {
  name: string
  env: string
  scheme: 'http' | 'https'
  host: string
  port: number
  color: string
  sort: number
  status: number
  remark?: string
}

export const environmentApi = {
  /** 本环境标识：公开接口，登录页也要用 */
  current: () => api.get<EnvPublic>('/public/environment', undefined, { silent: true }),
  list: (query: ListQuery) => api.get<PageResult<EnvRow>>('/environments', query),
  /** 可跳转环境（登录后）：设置页未授权时页头仍能切换 */
  switchable: () => api.get<EnvRow[]>('/environments/switchable'),
  /** 本机候选 IPv4：编辑本环境地址时给下拉用 */
  localIPs: () => api.get<string[]>('/environments/local-ips'),
  create: (payload: EnvPayload) => api.post<EnvRow>('/environments', payload),
  update: (id: string, payload: EnvPayload) => api.put<void>(`/environments/${id}`, payload),
  remove: (id: string) => api.del<void>(`/environments/${id}`),
}
