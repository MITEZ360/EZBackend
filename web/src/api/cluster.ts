import { api } from './client'
import type { ClusterCommand, ClusterCommandsResult, ClusterNodesResult } from './types'

export const clusterApi = {
  nodes: () => api.get<ClusterNodesResult>('/ops/cluster/nodes'),
  dispatch: (payload: { action: 'restart' | 'reload-config'; scope: 'all' | 'selected'; nodeIds?: string[] }) =>
    api.post<ClusterCommand>('/ops/cluster/dispatch', payload),
  commands: () => api.get<ClusterCommandsResult>('/ops/cluster/commands'),
}
