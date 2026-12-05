import type { RouteRecordRaw } from 'vue-router'

/**
 * 前端模块契约。
 *
 * 每个业务模块在 web/src/modules/<name>/index.ts 默认导出本结构，
 * registry 用 import.meta.glob 自动发现，router 与 i18n 据此装配。
 * name 必须与后端 internal/modules/<name> 的 modulekit.Spec.Name 一致——
 * 这是前后端裁剪保持同步的唯一依据（见 docs/frontend-modules.md）。
 */
export interface WebModule {
  /** 模块名，与后端 modulekit.Spec.Name 相同 */
  name: string
  /**
   * 前端会调用哪些**其它**后端模块的接口。
   *
   * 存在的理由：模块能被裁掉，页面不能凭空调用一个不存在的接口。少声明
   * 或漏声明，装配出一个"页面在、接口 404"的发行版只是时间问题。这里写
   * 下来，构建期由 scripts/check-module-deps.mjs 双向校验（声明 ↔ 实际
   * import ↔ 装配清单），任一不一致就让构建失败。
   */
  backendDeps?: string[]
  /**
   * 软依赖：页面会用到的其它模块接口，但缺失时可以降级。
   *
   * 写进这里的模块，页面必须用 `hasModule('xxx')` 守卫——不守卫就是硬依赖，
   * 该写进 backendDeps。构建期不强制这条，因为"是否降级"只有写代码的人知道，
   * 但校验脚本会要求它出现在两个清单之一。
   */
  optionalBackendDeps?: string[]
  /** 挂在 BasicLayout 下的页面，path 不带前导斜杠 */
  routes?: RouteRecordRaw[]
  /** 布局之外的页面（如自助注册），path 要带前导斜杠 */
  publicRoutes?: RouteRecordRaw[]
  /** 中文原文 → 英文。中文包以原文为 key，因此不必登记中文侧 */
  i18n?: Record<string, string>
}

/** 参数化定义，只为让 index.ts 里的对象获得类型提示 */
export function defineWebModule(mod: WebModule): WebModule {
  return mod
}
