import { api } from './client'

/**
 * 配置中心接口（后端模块 govconfig）。
 *
 * 按命名空间管理业务配置，发布后由数据面按版本增量拉取。与服务治理的
 * 动态路由、服务目录共用一个全局修订号，但接口各自独立——本文件只放
 * /gov/config 下的调用。
 */

/** 一次发布产生的修订：路由与配置共用同一视图 */
export interface GovReleaseView {
  id: string
  domain: string
  revision: number
  checksum: string
  /** 灰度目标实例 ID 的 JSON 数组，空数组表示全量 */
  targets?: string
  stage: 'canary' | 'full' | string
  status: 'active' | 'done' | 'rolled_back' | string
  operator?: string
  note?: string
  createdAt: string
}

export interface GovNamespace {
  id: string
  namespace: string
  env: string
  desc: string
  createdAt: string
  updatedAt: string
}

export interface GovConfigItem {
  id: string
  namespace: string
  key: string
  /** 加密项回显为掩码，保存时回传掩码表示不改动 */
  value: string
  type: string
  encrypted: boolean
  scope: string
  service: string
  updatedBy: string
}

export interface GovConfigItemInput {
  key: string
  value: string
  type: string
  encrypted: boolean
  scope: string
  service: string
}

export const govconfigApi = {
  namespaces: () =>
    api.get<{ list: GovNamespace[] }>('/gov/config/namespaces').then((r) => r.list ?? []),

  createNamespace: (payload: { namespace: string; env: string; desc: string }) =>
    api.post<GovNamespace>('/gov/config/namespaces', payload),

  removeNamespace: (id: string) => api.del<unknown>(`/gov/config/namespaces/${id}`),

  items: (namespace: string) =>
    api.get<{ list: GovConfigItem[] }>('/gov/config/items', { namespace }).then((r) => r.list ?? []),

  saveItems: (namespace: string, items: GovConfigItemInput[]) =>
    api.post<{ saved: number }>('/gov/config/items', { namespace, items }),

  removeItem: (id: string) => api.del<unknown>(`/gov/config/items/${id}`),

  publish: (payload: { namespace: string; note: string }) =>
    api.post<GovReleaseView>('/gov/config/publish', payload),

  releases: (namespace: string) =>
    api
      .get<{ list: GovReleaseView[] }>('/gov/config/releases', { namespace })
      .then((r) => r.list ?? []),

  rollback: (id: string) => api.post<GovReleaseView>(`/gov/config/releases/${id}/rollback`),
}
