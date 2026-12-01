/**
 * 环境主题色。
 *
 * 设计取舍：环境色不直接铺满页面，而是替换品牌色阶（--brand-*）并额外提供
 * --env-color 给页头徽标与顶部色带。理由和主流控制台一致（Sentry 的
 * environment 徽标、Argo CD 的 cluster 配色、各家云控制台的 region 指示）：
 *
 *   1. 整套换肤会让截图、文档、帮助中心里的界面与用户看到的对不上；
 *   2. 只换强调色，既能在切窗口时一眼分辨，又不影响任何布局与可读性；
 *   3. 色阶由基色派生，管理员只需选一个色，不会配出对比度不足的组合。
 */

const HEX = /^#[0-9a-fA-F]{6}$/

type RGB = [number, number, number]

function parse(hex: string): RGB {
  return [
    parseInt(hex.slice(1, 3), 16),
    parseInt(hex.slice(3, 5), 16),
    parseInt(hex.slice(5, 7), 16),
  ]
}

function toHex([r, g, b]: RGB): string {
  const h = (n: number) => Math.round(Math.min(255, Math.max(0, n))).toString(16).padStart(2, '0')
  return `#${h(r)}${h(g)}${h(b)}`
}

/** 与白/黑混合，ratio 是目标色所占比例 */
function mix(hex: string, target: RGB, ratio: number): string {
  const base = parse(hex)
  return toHex([
    base[0] + (target[0] - base[0]) * ratio,
    base[1] + (target[1] - base[1]) * ratio,
    base[2] + (target[2] - base[2]) * ratio,
  ])
}

const WHITE: RGB = [255, 255, 255]
const BLACK: RGB = [0, 0, 0]

/** 基色到底色的映射关系，深色靠混黑、浅色靠混白 */
const RAMP: Array<[string, RGB, number]> = [
  ['--brand-50', WHITE, 0.92],
  ['--brand-100', WHITE, 0.82],
  ['--brand-200', WHITE, 0.64],
  ['--brand-400', WHITE, 0.3],
  ['--brand-500', WHITE, 0.12],
  ['--brand-600', BLACK, 0],
  ['--brand-700', BLACK, 0.18],
]

/**
 * 应用环境主题色；传空或非法值时还原设计令牌里的默认品牌色。
 *
 * 直接写行内 CSS 变量而不是加一个 class：颜色来自运行时数据（每个环境不同），
 * 无法在构建期枚举。
 */
export function applyEnvTheme(color?: string): void {
  const root = document.documentElement
  const valid = Boolean(color && HEX.test(color))
  for (const [name, target, ratio] of RAMP) {
    if (valid) root.style.setProperty(name, mix(color as string, target, ratio))
    else root.style.removeProperty(name)
  }
  if (valid) {
    root.style.setProperty('--env-color', color as string)
    root.style.setProperty('--env-color-soft', mix(color as string, WHITE, 0.9))
  } else {
    root.style.removeProperty('--env-color')
    root.style.removeProperty('--env-color-soft')
  }
}

/** 环境色徽标的文字色：亮色底用深字，暗色底用白字 */
export function envTextColor(color?: string): string {
  if (!color || !HEX.test(color)) return '#fff'
  const [r, g, b] = parse(color)
  const luminance = (0.299 * r + 0.587 * g + 0.114 * b) / 255
  return luminance > 0.62 ? '#101828' : '#fff'
}
