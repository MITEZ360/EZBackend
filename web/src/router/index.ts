import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useEnvironmentStore } from '@/stores/environment'
import { translate } from '@/i18n'
import { reportPageview, setCurrentPage } from '@/utils/telemetry'
import type { MenuNode } from '@/api/types'
import { MODULE_PUBLIC_ROUTES, MODULE_ROUTES, moduleOfRoute } from '@/modules/registry'
import { hasModule } from '@/utils/modules'

declare module 'vue-router' {
  interface RouteMeta {
    title?: string
    /** 免登录访问 */
    public?: boolean
    /** 不在面包屑/菜单中体现 */
    hidden?: boolean
  }
}

/**
 * 路由表由两段拼成：
 *
 *  1. 应用壳：登录、第三方回调、个人中心、错误页。任何发行版都有；
 *  2. 业务页面：来自 web/src/modules/<name>/index.ts，registry 自动发现，
 *     按 VITE_MODULES 裁剪。加页面只改模块目录，不改这里。
 */
const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'login',
    component: () => import('@/pages/login/index.vue'),
    meta: { title: '登录', public: true, hidden: true },
  },
  // 布局之外的模块页面（当前只有 cnauth 的自助注册）
  ...MODULE_PUBLIC_ROUTES,
  {
    path: '/oauth/callback',
    name: 'oauth-callback',
    component: () => import('@/pages/oauth/callback.vue'),
    meta: { title: '第三方登录', public: true, hidden: true },
  },
  {
    // 强制改密独立成页：不套布局，避免用户在侧栏里点到别的菜单再被弹回来。
    path: '/change-password',
    name: 'change-password',
    component: () => import('@/pages/change-password/index.vue'),
    meta: { title: '修改初始密码', hidden: true },
  },
  {
    path: '/',
    component: () => import('@/layouts/BasicLayout.vue'),
    redirect: '/dashboard',
    children: [
      ...MODULE_ROUTES,
      {
        path: 'profile',
        name: 'profile',
        component: () => import('@/pages/profile/index.vue'),
        meta: { title: '个人中心' },
      },
    ],
  },
  {
    path: '/403',
    name: 'forbidden',
    component: () => import('@/pages/error/403.vue'),
    meta: { title: '无权访问', hidden: true },
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('@/pages/error/404.vue'),
    meta: { title: '页面不存在', public: true, hidden: true },
  },
]

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
  scrollBehavior: () => ({ top: 0 }),
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  const hasToken = Boolean(localStorage.getItem('tenon.access.token'))

  // 需要身份的页面才预加载资料；公开页（登录、404）不查库也不查缓存。
  if (!to.meta.public && hasToken && !auth.loaded) {
    try {
      await auth.loadProfile()
    } catch {
      auth.reset()
      return { name: 'login', query: { redirect: to.fullPath } }
    }
  }

  const decided = decideRoute(
    { path: to.path, name: to.name as string | null | undefined, fullPath: to.fullPath, meta: to.meta },
    { mustChangePassword: auth.mustChangePassword, menus: auth.menus },
    hasToken,
  )
  if (decided !== true) return decided

  // 运行期裁剪：页面在全量产物里存在，但这台服务器没启用它的模块。
  // 直接落 404，而不是让用户进去看一堆 404 的接口。
  const moduleName = moduleOfRoute(to.name as string | null | undefined)
  if (moduleName && !hasModule(moduleName)) return { name: 'not-found' }

  return true
})

/** 守卫判定所需的用户态，抽出来是为了让 decideRoute 可以脱离 Pinia 单测。 */
export interface GuardContext {
  mustChangePassword: boolean
  menus: MenuNode[]
}

/** 守卫能看到的导航目标（只取用到的字段，便于在测试里构造） */
export interface GuardTarget {
  path: string
  name?: string | null
  fullPath: string
  meta: { public?: boolean }
}

/**
 * decideRoute 决定一次导航：放行返回 true，否则返回重定向目标。
 *
 * 把判定抽成纯函数的原因：这段逻辑有 6 个分支（公开页、未登录、强制改密、
 * 首页兜底、菜单权限、免菜单），写在 beforeEach 里只能靠端到端点，而端到端
 * 跑不到「强制改密」这种需要特定账号状态的路径。纯函数可以被逐条断言。
 */
export function decideRoute(
  to: GuardTarget,
  ctx: GuardContext,
  hasToken: boolean,
): true | { path: string } | { name: string; query?: Record<string, string> } {
  if (to.meta.public) {
    // 已登录再访问登录页，直接进控制台
    if (to.name === 'login' && hasToken) return { path: '/dashboard' }
    return true
  }

  if (!hasToken) {
    return { name: 'login', query: to.fullPath === '/' ? undefined : { redirect: to.fullPath } }
  }

  // 强制改密：口令由别人设定的会话只能待在这一页；后端闸门会拦下其它接口，
  // 这里负责别让用户看到一堆 403。改完密码标记消失，再放行到正常页面。
  if (ctx.mustChangePassword && to.path !== '/change-password') {
    return { path: '/change-password' }
  }
  if (!ctx.mustChangePassword && to.name === 'change-password') {
    return { path: homePath(ctx.menus) }
  }

  // 首页兜底：定制发行版未必含 dashboard 模块（make dist 按需组装），
  // 写死 /dashboard 会让登录后直接撞上 403。落到菜单里第一个可访问页面。
  if ((to.path === '/' || to.path === '/dashboard') && !inMenus(to.path, ctx.menus)) {
    const home = homePath(ctx.menus)
    if (home !== to.path) return { path: home }
  }

  // 页面级权限：以服务端返回的菜单树为唯一依据，避免用户点到空白页
  if (to.name !== 'forbidden' && !isFreeRoute(to.path) && !inMenus(to.path, ctx.menus)) {
    return { name: 'forbidden' }
  }
  return true
}

/** 菜单树里第一个可访问的页面路径 */
function homePath(nodes: MenuNode[] = useAuthStore().menus): string {
  return pickPath(nodes) || '/profile'
}

/** 目录节点本身没有页面，取它的第一个页面后代；递归空串表示这条分支没有可用页面 */
function pickPath(nodes: MenuNode[]): string {
  for (const node of nodes) {
    if (node.type === 'button') continue
    if (node.type === 'dir') {
      const inner = pickPath(node.children ?? [])
      if (inner) return inner
      continue
    }
    if (node.path) return node.path
  }
  return ''
}

/** profile 等不在菜单中的页面放行 */
function isFreeRoute(path: string): boolean {
  return path === '/profile' || path === '/change-password'
}

/** 判断路径是否出现在当前用户的菜单树中（含子节点） */
function inMenus(path: string, nodes = useAuthStore().menus): boolean {
  for (const node of nodes) {
    if (node.path === path) return true
    if (node.children?.length && inMenus(path, node.children)) return true
  }
  return false
}

/**
 * 服务端渲染首页时会把 <title> 替换成参数配置里的站点名；记下这个首屏值，
 * 作为公开环境接口尚未返回时的兜底，避免首屏闪回写死的默认标题。
 */
const initialDocumentTitle = typeof document !== 'undefined' ? document.title.trim() : ''

/** 页面标题以中文原文作为翻译 key，切换语言时由 App.vue 重新调用；基础标题取参数配置下发的站点名 */
export function applyDocumentTitle(title?: string) {
  const site = useEnvironmentStore().siteName
  const fallback = translate('Tenon 管理控制台')
  // 服务端注入的站点名优先于出厂占位标题；与占位标题相同或为空时按语言翻译兜底。
  const base = site || (initialDocumentTitle && initialDocumentTitle !== 'Tenon 管理控制台' ? initialDocumentTitle : fallback)
  document.title = title ? `${translate(title)} · ${base}` : base
}

router.afterEach((to) => {
  applyDocumentTitle(to.meta.title)
  // 埋点用路由模板（/system/user/:id）而不是完整 URL：查询参数不进指标标签。
  const page = to.matched.length > 0 ? to.matched[to.matched.length - 1].path : to.path
  setCurrentPage(page)
  reportPageview(page)
})

export default router
