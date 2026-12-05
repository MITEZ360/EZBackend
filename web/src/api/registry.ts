import { api } from './client'

/**
 * 服务注册发现接口（后端模块 registry）。
 *
 * 服务目录、实例健康、版本分布。配置中心与动态路由的服务下拉都从这里取，
 * 因此两个页面在发行版里能否完整可用，取决于 registry 是否一起装配。
 */

/** 服务目录中的一项，附带实例统计 */
export interface GovServiceView {
  id: string
  name: string
  owner: string
  group: string
  desc: string
  meta?: string
  status: string
  checkType: string
  checkPath: string
  checkInterval: number
  checkTimeout: number
  checkFailThreshold: number
  /** 实例总数 */
  instances: number
  /** 在线实例数 */
  online: number
  /** 出现过的版本数 */
  versions: number
  createdAt: string
  updatedAt: string
}

export interface GovServicePayload {
  name: string
  owner: string
  group: string
  desc: string
  meta?: string
  status: string
  checkType: string
  checkPath: string
  checkInterval: number
  checkTimeout: number
  checkFailThreshold: number
}

export interface GovInstanceView {
  id: string
  serviceId: string
  /** 实例自报的稳定标识，默认 host:port */
  instanceId: string
  name: string
  host: string
  port: number
  version: string
  zone: string
  weight: number
  labels?: string
  status: 'online' | 'draining' | 'offline' | string
  configVersion: number
  lastSeen: string
  startedAt: string
}

export interface GovVersionStat {
  service: string
  version: string
  count: number
}

export const registryApi = {
  // silent：服务列表只用于填充配置中心、路由规则的下拉框。取不到时页面已降级
  // 成空列表，不必再弹一个 toast——它不影响任何主流程。
  services: () =>
    api
      .get<{ list: GovServiceView[] }>('/gov/services', undefined, { silent: true })
      .then((r) => r.list ?? []),

  createService: (payload: GovServicePayload) => api.post<GovServiceView>('/gov/services', payload),

  updateService: (id: string, payload: GovServicePayload) =>
    api.put<GovServiceView>(`/gov/services/${id}`, payload),

  removeService: (id: string) => api.del<{ deleted: boolean }>(`/gov/services/${id}`),

  instances: (query: { service?: string; status?: string } = {}) =>
    api.get<{ list: GovInstanceView[] }>('/gov/instances', query).then((r) => r.list ?? []),

  setInstanceStatus: (id: string, status: 'online' | 'draining' | 'offline') =>
    api.put<{ status: string }>(`/gov/instances/${id}/status`, { status }),

  versions: () =>
    api.get<{ list: GovVersionStat[] }>('/gov/versions').then((r) => r.list ?? []),
}
