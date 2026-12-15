import { api } from './client'

/**
 * 配置中心接口（后端模块 govconfig）。
 *
 * 按命名空间管理业务配置，发布后由数据面按版本增量拉取。每个命名空间可
 * 在基础层（所有环境共享）之上为单个环境（app.env，如 dev / test / prod）
 * 覆盖同键取值，未覆盖的键继承基础层。与服务治理的动态路由、服务目录共用
 * 一个全局修订号，但接口各自独立——本文件只放 /gov/config 下的调用。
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
  desc: string
  createdAt: string
  updatedAt: string
}

export interface GovConfigItem {
  id: string
  namespace: string
  /** 空串是基础层（所有环境共享）；非空是该环境的覆盖项 */
  env: string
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
  /** 已出现过的环境列表，current 是治理面自身 app.env */
  envs: () =>
    api
      .get<{ list: string[]; current?: string }>('/gov/config/envs')
      .then((r) => ({ list: r.list ?? [], current: r.current ?? '' })),

  namespaces: () =>
    api.get<{ list: GovNamespace[] }>('/gov/config/namespaces').then((r) => r.list ?? []),

  createNamespace: (payload: { namespace: string; desc: string }) =>
    api.post<GovNamespace>('/gov/config/namespaces', payload),

  removeNamespace: (id: string) => api.del<unknown>(`/gov/config/namespaces/${id}`),

  items: (namespace: string, env: string) =>
    api
      .get<{ list: GovConfigItem[] }>('/gov/config/items', { namespace, env })
      .then((r) => r.list ?? []),

  saveItems: (namespace: string, env: string, items: GovConfigItemInput[]) =>
    api.post<{ saved: number }>('/gov/config/items', { namespace, env, items }),

  removeItem: (id: string) => api.del<unknown>(`/gov/config/items/${id}`),

  publish: (payload: { namespace: string; env: string; note: string }) =>
    api.post<GovReleaseView>('/gov/config/publish', payload),

  releases: (namespace: string, env: string) =>
    api
      .get<{ list: GovReleaseView[] }>('/gov/config/releases', { namespace, env })
      .then((r) => r.list ?? []),

  rollback: (id: string) => api.post<GovReleaseView>(`/gov/config/releases/${id}/rollback`),
}
