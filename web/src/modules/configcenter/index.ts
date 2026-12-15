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
  i18n: {
    '与下方勾选不一致时，说明改动尚未重启': 'Differs from the selection below — changes take effect after restart',
    '常驻': 'Always on',
  },
})
