/**
 * 当前发行版装了哪些模块。
 *
 * 依据是构建时注入的 VITE_MODULES，来源与后端装配是同一份清单（Makefile
 * 里 distgen -print 的输出），不是前端自己维护的第二份名单。
 *
 * 未注入（pnpm dev、默认 pnpm build）表示全量构建，一切模块都在。
 *
 * 用途只有一个：软依赖的降级。页面调用了某个可选模块的接口时，先用它问
 * 一句"这个模块在不在"，不在就不发请求、不显示入口。硬依赖不要用它——
 * 那种情况应该写进 index.ts 的 backendDeps，让构建期直接拦住。
 */
const ENABLED = (import.meta.env.VITE_MODULES ?? '')
  .split(/[\s,]+/)
  .map((s) => s.trim())
  .filter(Boolean)

export function hasModule(name: string): boolean {
  return ENABLED.length === 0 || ENABLED.includes(name)
}
