import { beforeEach, describe, expect, it } from 'vitest'
import {
  DEFAULT_THEME,
  FACTORY_BRAND,
  GROUND_DARK,
  THEME_KEY,
  applyEnvColor,
  applyTheme,
  clearTheme,
  normalizeTheme,
  parseThemeJSON,
  readTheme,
  resolveSurface,
  surfaceColor,
  surfaceEdge,
  themeEquals,
  writeTheme,
  type ThemePrefs,
} from '@/utils/theme'

/** 读根节点上由 applyTheme 写入的行内变量 */
function cssVar(name: string): string {
  return document.documentElement.style.getPropertyValue(name).trim()
}

beforeEach(() => {
  document.documentElement.removeAttribute('style')
  delete document.documentElement.dataset.theme
  delete document.documentElement.dataset.menu
  delete document.documentElement.dataset.header
  document.documentElement.className = ''
  localStorage.clear()
})

describe('normalizeTheme：任何来源的脏数据都要收敛成合法偏好', () => {
  it('空输入回落到出厂值', () => {
    expect(normalizeTheme(DEFAULT_THEME)).toEqual(DEFAULT_THEME)
    expect(normalizeTheme({})).toEqual(DEFAULT_THEME)
    expect(normalizeTheme(null)).toEqual(DEFAULT_THEME)
  })

  it('非法色值一律当「没选色」，而不是原样透传', () => {
    // 手改 localStorage、旧版本存的 rgb()、取色器给的短 hex 都要兜住
    for (const bad of ['red', '#f00', '#12345', 'rgb(1,2,3)', '', 42]) {
      expect(normalizeTheme({ color: bad }).color).toBe('')
    }
    expect(normalizeTheme({ color: '#3B82F6' }).color).toBe('#3B82F6')
  })

  it('枚举越界回落到默认档，不影响其它字段', () => {
    const got = normalizeTheme({ menu: 'neon', header: 'dark', radius: 'huge', color: '#2563eb' })
    expect(got.menu).toBe(DEFAULT_THEME.menu)
    expect(got.header).toBe('dark')
    expect(got.radius).toBe(DEFAULT_THEME.radius)
    expect(got.color).toBe('#2563eb')
  })

  it('布尔项只认 true，字符串 "true" 不算', () => {
    expect(normalizeTheme({ dark: true }).dark).toBe(true)
    expect(normalizeTheme({ dark: 'true' }).dark).toBe(false)
    expect(normalizeTheme({ grey: 1 }).grey).toBe(false)
  })

  it('未知键被丢弃，旧字段不会把新页面搞坏', () => {
    const got = normalizeTheme({ radius: 'large', legacySidebar: 'blue' })
    expect(got).not.toHaveProperty('legacySidebar')
    expect(got.radius).toBe('large')
  })
})

describe('parseThemeJSON：坏数据当没存过', () => {
  it('空值与坏 JSON 都返回 null', () => {
    expect(parseThemeJSON(undefined)).toBeNull()
    expect(parseThemeJSON(null)).toBeNull()
    expect(parseThemeJSON('')).toBeNull()
    expect(parseThemeJSON('{oops')).toBeNull()
  })

  it('合法 JSON 走归一化', () => {
    expect(parseThemeJSON('{"color":"#dc2626","dark":true}')).toMatchObject({
      color: '#dc2626',
      dark: true,
      radius: DEFAULT_THEME.radius,
    })
  })
})

describe('本机缓存读写', () => {
  it('写进去的能原样读回来', () => {
    const prefs: ThemePrefs = { ...DEFAULT_THEME, color: '#0891b2', radius: 'large' }
    writeTheme(prefs)
    expect(readTheme()).toEqual(prefs)
  })

  it('清除后读到 null（= 没自定义过，跟随系统默认）', () => {
    writeTheme({ ...DEFAULT_THEME, color: '#0891b2' })
    clearTheme()
    expect(readTheme()).toBeNull()
    expect(localStorage.getItem(THEME_KEY)).toBeNull()
  })
})

describe('themeEquals：用来跳过无意义的重复上屏', () => {
  it('逐字段比对，任一字段不同即不等', () => {
    expect(themeEquals(DEFAULT_THEME, { ...DEFAULT_THEME })).toBe(true)
    expect(themeEquals(DEFAULT_THEME, { ...DEFAULT_THEME, weak: true })).toBe(false)
    expect(themeEquals(DEFAULT_THEME, { ...DEFAULT_THEME, menuBg: '#000000' })).toBe(false)
  })
})

describe('resolveSurface：外壳表面派生', () => {
  it('light 表示「跟随界面」，不派生任何表面', () => {
    expect(resolveSurface('light', '', FACTORY_BRAND)).toBeNull()
  })

  it('dark 用固定的深色底，比卡片再深一档', () => {
    const spec = resolveSurface('dark', '', FACTORY_BRAND)
    expect(spec?.bg).toBe(GROUND_DARK)
  })

  it('brand 用品牌色本身作底，字色自动选对比度更高的一边', () => {
    const indigo = resolveSurface('brand', '', FACTORY_BRAND)
    expect(indigo?.bg).toBe(FACTORY_BRAND)
    // 靛蓝够深 -> 白字；白线（说明底色被判定为深色）
    expect(surfaceEdge(indigo!.fg)).toBe('rgba(16, 24, 40, 0.22)')

    const amber = resolveSurface('brand', '', '#ca8a04')
    expect(amber?.bg).toBe('#ca8a04')
    // 琥珀是中间亮度 -> 深字。这一条就是「浅色品牌配白字」那次事故的回归点
    expect(surfaceEdge(amber!.fg)).toBe('rgba(255, 255, 255, 0.22)')
  })

  it('custom 但色值非法时退回不派生，而不是画出黑壳', () => {
    expect(resolveSurface('custom', 'not-a-color', FACTORY_BRAND)).toBeNull()
    expect(resolveSurface('custom', '#123456', FACTORY_BRAND)?.bg).toBe('#123456')
  })

  it('选中块与底色必须拉开差距，否则看不见选中项', () => {
    for (const style of ['dark', 'brand'] as const) {
      const spec = resolveSurface(style, '', '#ca8a04')!
      expect(spec.activeBg).not.toBe(spec.bg)
    }
  })
})

describe('surfaceColor：缩略图只看「看起来像什么」', () => {
  it('四种外壳各自对应一种底色', () => {
    expect(surfaceColor('dark', '', FACTORY_BRAND, false)).toBe(GROUND_DARK)
    expect(surfaceColor('brand', '', '#ca8a04', false)).toBe('#ca8a04')
    expect(surfaceColor('custom', '#123456', FACTORY_BRAND, false)).toBe('#123456')
  })

  it('跟随界面时按深浅切换：亮色与卡片同白，深色与卡片同深', () => {
    expect(surfaceColor('light', '', FACTORY_BRAND, false)).toBe('#ffffff')
    expect(surfaceColor('light', '', FACTORY_BRAND, true)).toBe('#1a1f27')
  })

  it('自定义色非法时与深色一致，不返回空串', () => {
    expect(surfaceColor('custom', 'bad', FACTORY_BRAND, false)).toBe(GROUND_DARK)
  })
})

describe('surfaceEdge：细线要能压在底色上看见', () => {
  it('浅底用深线，深底用白线', () => {
    expect(surfaceEdge('#ffffff')).toBe('rgba(16, 24, 40, 0.22)')
    expect(surfaceEdge(GROUND_DARK)).toBe('rgba(255, 255, 255, 0.22)')
  })
})

describe('applyTheme：偏好落到根节点', () => {
  it('深浅由 data-theme 与 color-scheme 同时决定（原生控件要一起跟）', () => {
    applyTheme({ ...DEFAULT_THEME, dark: true })
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(document.documentElement.style.colorScheme).toBe('dark')

    applyTheme({ ...DEFAULT_THEME, dark: false })
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(document.documentElement.style.colorScheme).toBe('light')
  })

  it('圆角三档分别落到 --r-md（6 / 8 / 12px）', () => {
    applyTheme({ ...DEFAULT_THEME, radius: 'compact' })
    expect(cssVar('--r-md')).toBe('6px')
    applyTheme({ ...DEFAULT_THEME, radius: 'default' })
    expect(cssVar('--r-md')).toBe('8px')
    applyTheme({ ...DEFAULT_THEME, radius: 'large' })
    expect(cssVar('--r-md')).toBe('12px')
  })

  it('没选色时不写品牌变量，交回 tokens.scss 的出厂色阶', () => {
    applyTheme({ ...DEFAULT_THEME, color: '' })
    expect(cssVar('--brand-600')).toBe('')
    expect(cssVar('--on-brand')).toBe('')
  })

  it('选了色时导出完整色阶，600 就是所选基色本身', () => {
    applyTheme({ ...DEFAULT_THEME, color: '#16a34a' })
    expect(cssVar('--brand-600')).toBe('#16a34a')
    for (const name of ['--brand-50', '--brand-100', '--brand-200', '--brand-400', '--brand-500', '--brand-700']) {
      expect(cssVar(name)).toMatch(/^#[0-9a-f]{6}$/)
    }
  })

  it('品牌实底上的字色按对比度选，琥珀配深字、靛蓝配白字', () => {
    applyTheme({ ...DEFAULT_THEME, color: '#ca8a04' })
    expect(cssVar('--on-brand')).toBe('#101828')
    applyTheme({ ...DEFAULT_THEME, color: '#4f46e5' })
    expect(cssVar('--on-brand')).toBe('#ffffff')
  })

  it('从选色改回不选色时，上一轮的变量必须被清掉', () => {
    applyTheme({ ...DEFAULT_THEME, color: '#16a34a' })
    applyTheme({ ...DEFAULT_THEME, color: '' })
    expect(cssVar('--on-brand')).toBe('')
    expect(cssVar('--el-color-primary-light-9')).toBe('')
  })

  it('外壳跟随界面：不写 --side-bg，并标记 menu=light', () => {
    applyTheme({ ...DEFAULT_THEME, menu: 'light' })
    expect(cssVar('--side-bg')).toBe('')
    expect(document.documentElement.dataset.menu).toBe('light')
  })

  it('外壳深色：写入深色底并标记 menu=solid', () => {
    applyTheme({ ...DEFAULT_THEME, menu: 'dark' })
    expect(cssVar('--side-bg')).toBe(GROUND_DARK)
    expect(document.documentElement.dataset.menu).toBe('solid')
  })

  it('顶栏与侧栏各自独立，互不影响', () => {
    applyTheme({ ...DEFAULT_THEME, menu: 'light', header: 'brand', color: '#db2777' })
    expect(cssVar('--side-bg')).toBe('')
    expect(cssVar('--top-bg')).toBe('#db2777')
    expect(document.documentElement.dataset.header).toBe('solid')
  })

  it('灰色与色弱模式靠 class 开关，重复应用可来回切换', () => {
    applyTheme({ ...DEFAULT_THEME, grey: true, weak: true })
    expect(document.documentElement.classList.contains('theme-grey')).toBe(true)
    expect(document.documentElement.classList.contains('theme-weak')).toBe(true)
    applyTheme({ ...DEFAULT_THEME })
    expect(document.documentElement.classList.contains('theme-grey')).toBe(false)
    expect(document.documentElement.classList.contains('theme-weak')).toBe(false)
  })

  it('未选色但环境有色时，用环境色派生色阶（外壳也要跟着变）', () => {
    applyTheme({ ...DEFAULT_THEME, menu: 'brand' }, '#0f766e')
    expect(cssVar('--brand-600')).toBe('#0f766e')
    expect(cssVar('--side-bg')).toBe('#0f766e')
  })
})

describe('applyEnvColor：只负责徽标与色带', () => {
  it('合法色值写入主色与浅色两档', () => {
    applyEnvColor('#0a4392')
    expect(cssVar('--env-color')).toBe('#0a4392')
    expect(cssVar('--env-color-soft')).toMatch(/^#[0-9a-f]{6}$/)
    // soft 是往白里混，比主色亮
    expect(surfaceEdge(cssVar('--env-color-soft'))).toBe('rgba(16, 24, 40, 0.22)')
  })

  it('非法或未提供时清掉，避免残留上一个环境的颜色', () => {
    applyEnvColor('#0a4392')
    applyEnvColor(undefined)
    expect(cssVar('--env-color')).toBe('')
    expect(cssVar('--env-color-soft')).toBe('')
    applyEnvColor('#0a4392')
    applyEnvColor('blue')
    expect(cssVar('--env-color')).toBe('')
  })
})

