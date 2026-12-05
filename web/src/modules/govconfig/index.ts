import { defineWebModule } from '../types'

export default defineWebModule({
  name: 'govconfig',
  // 页面上的"按服务"作用域要查服务目录，后端模块已把 registry 声明为硬依赖，
  // 这里同步声明：装配清单里少了 registry，构建期就会拦住。
  backendDeps: ['registry'],
  routes: [
    {
      path: 'gov/config',
      name: 'gov-config-center',
      component: () => import('./pages/govconfig.vue'),
      meta: { title: '配置中心' },
    },
  ],
})
