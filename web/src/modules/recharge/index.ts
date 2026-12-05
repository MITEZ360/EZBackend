import { defineWebModule } from '../types'

export default defineWebModule({
  name: 'recharge',
  backendDeps: ['cnauth', 'membership'],
  routes: [
    {
      path: 'recharge',
      name: 'recharge',
      component: () => import('./pages/index.vue'),
      meta: { title: '会员充值' },
    },
  ],
})
