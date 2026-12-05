import { defineWebModule } from '../types'

export default defineWebModule({
  name: 'configcenter',
  optionalBackendDeps: ['cluster'],
  routes: [
    {
      path: 'ops/config',
      name: 'ops-config-center',
      component: () => import('./pages/index.vue'),
      meta: { title: '运行参数' },
    },
  ],
})
