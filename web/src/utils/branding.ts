/** 默认站点图标：跟随构建 base（VITE_BASE_PATH=/admin/ 时位于 /admin/favicon.svg） */
const BASE = (import.meta.env.BASE_URL || '/').replace(/\/?$/, '/')
export const DEFAULT_FAVICON = `${BASE}favicon.svg`

/**
 * 把站点图标（app.icon）应用到浏览器标签页。
 *
 * 上传的可能是 png / webp / ico 等非 SVG 图片：保留旧的 type="image/svg+xml"
 * 会让浏览器按 SVG 解析而显示不出来，因此自定义图标时移除 type 交给浏览器嗅探。
 * 空值（未配置或已清除）回落到内置 favicon。
 */
export function applyFavicon(icon?: string | null): void {
  if (typeof document === 'undefined') return
  const custom = (icon ?? '').trim()
  let link = document.head.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (!link) {
    link = document.createElement('link')
    link.rel = 'icon'
    document.head.appendChild(link)
  }
  if (custom) {
    link.setAttribute('href', custom)
    link.removeAttribute('type')
    return
  }
  link.setAttribute('href', DEFAULT_FAVICON)
  link.setAttribute('type', 'image/svg+xml')
}
