import { api } from './client'
import type { MonitorOverview, RouteInfo, SystemInfo } from './types'

export const monitorApi = {
  system: () => api.get<SystemInfo>('/monitor/system'),
  overview: () => api.get<MonitorOverview>('/monitor/overview'),
  routes: () => api.get<RouteInfo[]>('/monitor/routes'),
  restart: () => api.post<void>('/monitor/restart'),
}
