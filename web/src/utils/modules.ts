/**
 * 当前这次的模块集合。
 *
 * 有两层：
 *
 *  1. 构建期 `VITE_MODULES`：哪些页面被打进产物。为空表示全量产物
 *     （`pnpm dev` 或未注入清单的构建）。
 *  2. 运行期 `/api/v1/public/modules`：这次部署实际启用了哪些。全量二进制
 *     也可以用 modules.enabled 再裁一遍，所以构建期清单不能当权威。
 *
 * 用途只有一个：软依赖的降级。页面调用了某个可选模块的接口时，先用它问
 * 一句"这个模块在不在这台服务器上"，不在就不发请求、不显示入口。硬依赖
 * 不要用它——那种情况应该写进 index.ts 的 backendDeps，让构建期直接拦住。
 */

const ENABLED = (import.meta.env.VITE_MODULES ?? '')
  .split(/[\s,]+/)
  .map((s) => s.trim())
  .filter(Boolean)

/** 运行期清单；null 表示尚未拿到，回退到构建期清单。 */
let runtime: Set<string> | null = null

/**
 * 设置运行期模块清单。
 *
 * 空数组/未定义视为"没拿到有效信息"，保持构建期回退，而不是当成"一个模块都
 * 没有"——后端至少还有常驻模块，返回空集合本身就不正常。
 */
export function setRuntimeModules(names: string[] | null | undefined): void {
  const list = (names ?? []).map((s) => s.trim()).filter(Boolean)
  runtime = list.length > 0 ? new Set(list) : null
}

/** 当前是否可用。运行期清单优先，拿不到时回退到构建期清单。 */
export function hasModule(name: string): boolean {
  if (runtime) return runtime.has(name)
  return ENABLED.length === 0 || ENABLED.includes(name)
}

/** 仅供测试：恢复"没有运行期清单"的初始状态。 */
export function resetRuntimeModules(): void {
  runtime = null
}
