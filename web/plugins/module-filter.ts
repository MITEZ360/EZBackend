import type { Plugin } from 'vite'

/** 匹配 web/src/modules/<name>/index.ts，兼容 Windows 反斜杠 */
const MODULE_ENTRY = /[\\/]src[\\/]modules[\\/]([^\\/]+)[\\/]index\.ts$/

/**
 * 按 VITE_MODULES 裁剪前端模块，并把这份清单写进产物。
 *
 * 未列出的模块，其 index.ts 被替换成空模块——里面的动态 import 不会展开，
 * 对应页面 chunk 也就不进产物。这样 `make dist MODULES="user news"` 的前端
 * 与后端保持同一份清单，而不是靠运行期开关隐藏入口。
 *
 * 产物里的 modules.json 是给后端启动自检用的：二进制把前端嵌进来之后，
 * 启动时拿这份清单和实际注册的模块集合比对，不一致就拒绝启动。没有这份
 * 清单，"发行版嵌错前端"只能等用户点开页面看到 404 才发现。
 *
 * VITE_MODULES 为空（pnpm dev）时不做任何替换，清单也如实写空。
 */
export function moduleFilter(): Plugin {
  const enabled = (process.env.VITE_MODULES ?? '')
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean)
  const product = (process.env.VITE_PRODUCT ?? '').trim()

  return {
    name: 'tenon:module-filter',
    enforce: 'pre',
    load(id) {
      if (!enabled.length) return null
      const matched = MODULE_ENTRY.exec(id)
      if (!matched || enabled.includes(matched[1])) return null
      return 'export default { name: "", routes: [], publicRoutes: [], i18n: {} }'
    },
    generateBundle() {
      this.emitFile({
        type: 'asset',
        fileName: 'modules.json',
        source: `${JSON.stringify({ product, modules: enabled }, null, 2)}\n`,
      })
    },
  }
}
