/**
 * 主题：基色、外壳（侧栏 / 顶栏）、圆角与视觉辅助。
 *
 * 三条硬规则：
 *   1. 色值只出现在 `styles/tokens.scss` 与本文件，组件样式一律引用变量；
 *   2. 用户只选一个基色，七级色阶由基色派生 —— 手工配七档必然配出
 *      对比度不足的组合，参考 vue-vben-admin / RuoYi 的做法都是「选色 + 派生」；
 *   3. 偏好先过白名单再上屏与落盘，服务端存的是同一份 JSON。
 *
 * 优先级：用户主题色 > 环境色（`--env-color`）> 出厂品牌色。
 * 环境色始终保留给页头徽标与顶部色带 —— 换主题不该丢掉「这是哪个环境」的提示。
 */

export type SurfaceStyle = 'light' | 'dark' | 'brand' | 'custom'
export type RadiusStyle = 'compact' | 'default' | 'large'

/** 用户可调的全部外观项；空色值表示「跟随环境色 / 出厂色」 */
export interface ThemePrefs {
  color: string
  menu: SurfaceStyle
  menuBg: string
  header: SurfaceStyle
  headerBg: string
  radius: RadiusStyle
  dark: boolean
  grey: boolean
  weak: boolean
}

export const THEME_KEY = 'tenon.theme'

/** 出厂值：与 tokens.scss 里的默认令牌一致，改这里必须同步改样式文件 */
export const DEFAULT_THEME: ThemePrefs = {
  color: '',
  menu: 'light',
  menuBg: '#151a22',
  header: 'light',
  headerBg: '#151a22',
  radius: 'default',
  dark: false,
  grey: false,
  weak: false,
}

/** 预设基色：覆盖常见品牌色相，最后一个留给取色器 */
export const PRESET_COLORS: { value: string; label: string }[] = [
  { value: '#4f46e5', label: '靛蓝' },
  { value: '#2563eb', label: '湖蓝' },
  { value: '#0891b2', label: '青碧' },
  { value: '#0f766e', label: '墨绿' },
  { value: '#16a34a', label: '翠绿' },
  { value: '#ca8a04', label: '琥珀' },
  { value: '#ea580c', label: '橙' },
  { value: '#dc2626', label: '朱红' },
  { value: '#db2777', label: '玫红' },
  { value: '#7c3aed', label: '紫' },
  { value: '#475467', label: '石板' },
]

const HEX = /^#[0-9a-fA-F]{6}$/

type RGB = [number, number, number]

const WHITE: RGB = [255, 255, 255]
const BLACK: RGB = [0, 0, 0]
/** 深色主题的卡片底色：派生的暗色阶以它为目标色，才与卡片背景融为一体 */
const CARD_DARK: RGB = [26, 31, 39]
/** 侧栏 / 顶栏选「深色」时的固定底色：比卡片再深一档，形成层次 */
export const GROUND_DARK = '#151a22'
export const FACTORY_BRAND = '#4f46e5'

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

function isHex(value: string | null | undefined): value is string {
  return Boolean(value && HEX.test(value))
}

/* ------------------------------------------------------------------ 归一化 */

const SURFACES: SurfaceStyle[] = ['light', 'dark', 'brand', 'custom']
const RADII: RadiusStyle[] = ['compact', 'default', 'large']

function pickSurface(value: unknown, fallback: SurfaceStyle): SurfaceStyle {
  return SURFACES.includes(value as SurfaceStyle) ? (value as SurfaceStyle) : fallback
}

function pickColor(value: unknown, fallback: string): string {
  return typeof value === 'string' && isHex(value) ? value : fallback
}

/**
 * 把任意来源（本地存储、服务端旧版本、用户手改）的偏好收敛成合法值。
 * 未知键直接丢弃：前端版本迭代时旧字段不该把新页面搞坏。
 */
export function normalizeTheme(input: unknown): ThemePrefs {
  const raw = (input ?? {}) as Record<string, unknown>
  return {
    color: typeof raw.color === 'string' && isHex(raw.color) ? raw.color : '',
    menu: pickSurface(raw.menu, DEFAULT_THEME.menu),
    menuBg: pickColor(raw.menuBg, DEFAULT_THEME.menuBg),
    header: pickSurface(raw.header, DEFAULT_THEME.header),
    headerBg: pickColor(raw.headerBg, DEFAULT_THEME.headerBg),
    radius: RADII.includes(raw.radius as RadiusStyle)
      ? (raw.radius as RadiusStyle)
      : DEFAULT_THEME.radius,
    dark: raw.dark === true,
    grey: raw.grey === true,
    weak: raw.weak === true,
  }
}

export function parseThemeJSON(text?: string | null): ThemePrefs | null {
  if (!text) return null
  try {
    return normalizeTheme(JSON.parse(text))
  } catch {
    return null
  }
}

export function themeEquals(a: ThemePrefs, b: ThemePrefs): boolean {
  return (
    a.color === b.color &&
    a.menu === b.menu &&
    a.menuBg === b.menuBg &&
    a.header === b.header &&
    a.headerBg === b.headerBg &&
    a.radius === b.radius &&
    a.dark === b.dark &&
    a.grey === b.grey &&
    a.weak === b.weak
  )
}

/** 读本机缓存的个人偏好；没有则返回 null，表示没自定义过、跟随系统默认 */
export function readTheme(): ThemePrefs | null {
  return parseThemeJSON(localStorage.getItem(THEME_KEY))
}

export function writeTheme(prefs: ThemePrefs): void {
  localStorage.setItem(THEME_KEY, JSON.stringify(prefs))
}

/** 清除个人偏好（恢复系统默认） */
export function clearTheme(): void {
  localStorage.removeItem(THEME_KEY)
}

/**
 * 系统默认外观的本机副本。
 *
 * 存它只为首屏：服务端默认值要等 `/public/configs` 回来才知道，没有副本的话
 * 每次开页面都会先闪一下出厂配色再跳到系统默认。它只是缓存，不是偏好来源。
 */
export const SYSTEM_KEY = 'tenon.theme.system'

export function readSystemTheme(): ThemePrefs | null {
  return parseThemeJSON(localStorage.getItem(SYSTEM_KEY))
}

export function writeSystemTheme(prefs: ThemePrefs | null): void {
  if (prefs) localStorage.setItem(SYSTEM_KEY, JSON.stringify(prefs))
  else localStorage.removeItem(SYSTEM_KEY)
}

/* -------------------------------------------------------------------- 应用 */

const RADIUS_SETS: Record<RadiusStyle, [string, string, string, string, string]> = {
  compact: ['3px', '4px', '6px', '8px', '10px'],
  default: ['4px', '6px', '8px', '12px', '14px'],
  large: ['6px', '8px', '12px', '16px', '20px'],
}

const BRAND_VARS = [
  '--brand-50',
  '--brand-100',
  '--brand-200',
  '--brand-400',
  '--brand-500',
  '--brand-600',
  '--brand-700',
]

const EL_PRIMARY_VARS = [
  '--el-color-primary-light-3',
  '--el-color-primary-light-5',
  '--el-color-primary-light-7',
  '--el-color-primary-light-8',
  '--el-color-primary-light-9',
  '--el-color-primary-dark-2',
]

/** 外壳表面的一整套派生变量：底色、三档文字、悬停、选中、描边 */
interface SurfaceSpec {
  bg: string
  fg: string
  fgMid: string
  fgDim: string
  hoverBg: string
  activeBg: string
  activeFg: string
  border: string
}

/** WCAG 相对亮度（sRGB 线性化），用于算对比度而不是凭感觉挑字色 */
function relLuminance(hex: string): number {
  const [r, g, b] = parse(hex).map((v) => {
    const s = v / 255
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrastRatio(a: string, b: string): number {
  const la = relLuminance(a)
  const lb = relLuminance(b)
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05)
}

/** 底色上该配白字还是深字：取对比度更高的那个，不再按亮度猜阈值 */
function readableOn(bg: string): string {
  return contrastRatio(bg, '#ffffff') >= contrastRatio(bg, '#101828') ? '#ffffff' : '#101828'
}

function buildSurface(bg: string, brand: string, brandSurface = false): SurfaceSpec {
  // 字色方向按对比度选，不按亮度阈值猜：琥珀、翠绿这类中间亮度的底色
  // 亮度值落在"看起来像深色"的区间，猜错就会得到浅字压浅底。
  const useWhite = contrastRatio(bg, '#ffffff') >= contrastRatio(bg, '#101828')
  const toward: RGB = useWhite ? WHITE : BLACK
  // 选中块：侧栏本身就是品牌色时用近白的「药丸」，选中项靠明度差跳出来
  // （叠自己等于没叠，整体压暗又会让浅色品牌色的字糊掉）；
  // 深色底叠品牌色形成强调块；浅色底压一层淡品牌色。
  const activeBg = brandSurface
    ? mix(bg, WHITE, 0.88)
    : useWhite
      ? mix(bg, parse(brand), 0.85)
      : mix(bg, parse(brand), 0.12)
  return {
    bg,
    fg: mix(bg, toward, 0.8),
    fgMid: mix(bg, toward, 0.62),
    fgDim: mix(bg, toward, 0.46),
    hoverBg: useWhite ? mix(bg, WHITE, 0.08) : mix(bg, BLACK, 0.05),
    activeBg,
    activeFg: readableOn(activeBg),
    border: useWhite ? mix(bg, WHITE, 0.09) : mix(bg, BLACK, 0.09),
  }
}

export function resolveSurface(
  style: SurfaceStyle,
  custom: string,
  brand: string,
): SurfaceSpec | null {
  if (style === 'light') return null
  if (style === 'brand') return buildSurface(brand, brand, true)
  if (style === 'custom') return isHex(custom) ? buildSurface(custom, brand) : null
  return buildSurface(GROUND_DARK, brand)
}

/** 缩略图用的底色：只关心「看起来像什么」，不做对比度派生 */
export function surfaceColor(
  style: SurfaceStyle,
  custom: string,
  brand: string,
  dark: boolean,
): string {
  if (style === 'dark') return GROUND_DARK
  if (style === 'brand') return brand
  if (style === 'custom') return isHex(custom) ? custom : GROUND_DARK
  return dark ? '#1a1f27' : '#ffffff'
}

/**
 * 缩略图里外壳块的分界细线颜色。
 *
 * 缩略图只有一百多像素宽，「随界面」的白色侧栏与页面底色只差 2~3%，没有这条线
 * 就看不出侧栏在哪——图上看不见的东西，用户会以为选它就是「没有侧栏」。
 * 按表面亮度选黑线或白线，跟侧栏文字用的是同一套判断。
 */
export function surfaceEdge(color: string): string {
  return relLuminance(color) > 0.5 ? 'rgba(16, 24, 40, 0.22)' : 'rgba(255, 255, 255, 0.22)'
}

function setVars(names: string[], spec: SurfaceSpec | null, prefix: 'menu' | 'top'): void {
  const root = document.documentElement
  const map: Record<string, string> = spec
    ? {
        '--side-bg': spec.bg,
        '--side-border': spec.border,
        '--side-fg': spec.fg,
        '--side-fg-dim': spec.fgDim,
        '--side-foot-border': spec.border,
        '--menu-fg': spec.fgMid,
        '--menu-fg-hover': spec.fg,
        '--menu-hover-bg': spec.hoverBg,
        '--menu-active-bg': spec.activeBg,
        '--menu-active-fg': spec.activeFg,
        '--top-bg': spec.bg,
        '--top-border': spec.border,
        '--top-fg': spec.fg,
        '--top-fg-mid': spec.fgMid,
        '--top-fg-dim': spec.fgDim,
        '--top-hover-bg': spec.hoverBg,
        '--top-divider': spec.border,
      }
    : {}
  for (const name of names) {
    const value = map[name]
    if (value) root.style.setProperty(name, value)
    else root.style.removeProperty(name)
  }
  // 折叠态的子菜单弹层是 teleport 到 body 的，不在 .side 里，
  // 用根节点上的 data-* 标记让全局样式也能命中它。
  if (prefix === 'menu') root.dataset.menu = spec ? 'solid' : 'light'
  else root.dataset.header = spec ? 'solid' : 'light'
}

/**
 * 应用品牌色阶。传空串表示回落到出厂色（由 tokens.scss 提供）。
 *
 * 直接写行内变量而不是切 class：颜色来自运行时数据，构建期无法枚举。
 */
function applyBrand(color: string, dark: boolean): void {
  const root = document.documentElement
  if (!color) {
    for (const name of [...BRAND_VARS, ...EL_PRIMARY_VARS, '--on-brand']) root.style.removeProperty(name)
    return
  }
  // 品牌色实底上的字：琥珀这类中间亮度用深字，靛蓝、藏蓝用白字。
  // 悬停时按钮只换底色不换字色，字号又小，猜错就是「深字压深底」。
  root.style.setProperty('--on-brand', readableOn(color))
  const target = dark ? CARD_DARK : WHITE
  // 深色主题下浅色阶改往卡片底色里混：否则 brand-50 仍是接近白的浅块，
  // 深色页面里会出现一片刺眼的亮斑；同时 700 往白里混，充当浅底上的强调文字。
  const ramp: [string, RGB, number][] = dark
    ? [
        ['--brand-50', target, 0.88],
        ['--brand-100', target, 0.78],
        ['--brand-200', target, 0.62],
        ['--brand-400', WHITE, 0.3],
        ['--brand-500', WHITE, 0.14],
        ['--brand-600', BLACK, 0],
        ['--brand-700', WHITE, 0.44],
      ]
    : [
        ['--brand-50', WHITE, 0.92],
        ['--brand-100', WHITE, 0.82],
        ['--brand-200', WHITE, 0.64],
        ['--brand-400', WHITE, 0.3],
        ['--brand-500', WHITE, 0.12],
        ['--brand-600', BLACK, 0],
        ['--brand-700', BLACK, 0.18],
      ]
  for (const [name, toward, ratio] of ramp) {
    root.style.setProperty(name, mix(color, toward, ratio))
  }
  // Element Plus 的 light-N 是「往底色里混 N×10%」的阶梯，dark-2 是加深档
  for (const [step, ratio] of [
    [3, 0.3],
    [5, 0.5],
    [7, 0.7],
    [8, 0.8],
    [9, 0.9],
  ] as [number, number][]) {
    root.style.setProperty(`--el-color-primary-light-${step}`, mix(color, target, ratio))
  }
  root.style.setProperty(
    '--el-color-primary-dark-2',
    dark ? mix(color, WHITE, 0.2) : mix(color, BLACK, 0.18),
  )
}

/** 环境色只负责徽标与色带，品牌色阶优先用用户选的基色 */
export function applyEnvColor(color?: string): void {
  const root = document.documentElement
  if (isHex(color)) {
    root.style.setProperty('--env-color', color)
    root.style.setProperty('--env-color-soft', mix(color, WHITE, 0.9))
  } else {
    root.style.removeProperty('--env-color')
    root.style.removeProperty('--env-color-soft')
  }
}

/**
 * 把偏好写到根节点。
 *
 * @param prefs 归一化后的偏好
 * @param envColor 本环境配色，用作未选基色时的兜底
 */
export function applyTheme(prefs: ThemePrefs, envColor = ''): void {
  const root = document.documentElement
  const brand = prefs.color || (isHex(envColor) ? envColor : FACTORY_BRAND)

  applyBrand(isHex(prefs.color) ? prefs.color : isHex(envColor) ? envColor : '', prefs.dark)

  const menu = resolveSurface(prefs.menu, prefs.menuBg, brand)
  const top = resolveSurface(prefs.header, prefs.headerBg, brand)
  setVars(
    [
      '--side-bg',
      '--side-border',
      '--side-fg',
      '--side-fg-dim',
      '--side-foot-border',
      '--menu-fg',
      '--menu-fg-hover',
      '--menu-hover-bg',
      '--menu-active-bg',
      '--menu-active-fg',
    ],
    menu,
    'menu',
  )
  setVars(
    [
      '--top-bg',
      '--top-border',
      '--top-fg',
      '--top-fg-mid',
      '--top-fg-dim',
      '--top-hover-bg',
      '--top-divider',
    ],
    top,
    'top',
  )

  const [xs, sm, md, lg, xl] = RADIUS_SETS[prefs.radius]
  root.style.setProperty('--r-xs', xs)
  root.style.setProperty('--r-sm', sm)
  root.style.setProperty('--r-md', md)
  root.style.setProperty('--r-lg', lg)
  root.style.setProperty('--r-xl', xl)

  root.dataset.theme = prefs.dark ? 'dark' : 'light'
  root.classList.toggle('theme-grey', prefs.grey)
  root.classList.toggle('theme-weak', prefs.weak)
  // 原生控件（滚动条、输入框光标、下拉列表）跟随深浅
  root.style.colorScheme = prefs.dark ? 'dark' : 'light'
}
