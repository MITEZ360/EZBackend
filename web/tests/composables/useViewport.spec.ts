import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'

/**
 * useViewport 把「响应式断点」从 CSS 里的一行 @media 提升为组件可读取的状态，
 * 必须钉住三件事：
 *  1. 四个关键宽度（375 / 767 / 768 / 1024）落在哪个档位；
 *  2. 视口跨过断点时状态跟着变（不刷新页面）；
 *  3. 断点值与 responsive.scss 的 @media 一致（贴在样式测试里守）。
 *
 * 模块在导入时读取 matchMedia，所以每个用例重置模块后按当前宽度重新安装替身。
 */
interface MediaLike {
  matches: boolean
  media: string
  addEventListener: (type: string, cb: (e: { matches: boolean }) => void) => void
  removeEventListener: () => void
  addListener: () => void
  removeListener: () => void
}

function installMatchMedia(initialWidth: number) {
  let width = initialWidth
  const listeners: { query: string; cb: (e: { matches: boolean }) => void }[] = []
  const evaluate = (query: string) => {
    const min = /min-width:\s*(\d+)px/.exec(query)
    const max = /max-width:\s*(\d+)px/.exec(query)
    return (!min || width >= Number(min[1])) && (!max || width <= Number(max[1]))
  }
  window.matchMedia = ((query: string): MediaLike => ({
    get matches() {
      return evaluate(query)
    },
    media: query,
    addEventListener: (_type, cb) => {
      listeners.push({ query, cb })
    },
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
  })) as unknown as typeof window.matchMedia

  return {
    setWidth(next: number) {
      width = next
      for (const l of listeners) l.cb({ matches: evaluate(l.query) })
    },
  }
}

async function loadViewport(width: number) {
  vi.resetModules()
  const media = installMatchMedia(width)
  const mod = await import('@/composables/useViewport')
  return { ...mod.useViewport(), media }
}

describe('useViewport', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it.each([
    [375, 'mobile', true, false],
    [767, 'mobile', true, false],
    [768, 'tablet', false, true],
    [1023, 'tablet', false, true],
    [1024, 'desktop', false, false],
  ])('宽度 %ipx 对应 %s', async (width, kind, mobile, tablet) => {
    const vp = await loadViewport(width)
    expect(vp.kind.value).toBe(kind)
    expect(vp.isMobile.value).toBe(mobile)
    expect(vp.isTablet.value).toBe(tablet)
    expect(vp.isDesktop.value).toBe(kind === 'desktop')
  })

  it('视口跨断点时状态实时变化，无需重新加载', async () => {
    const vp = await loadViewport(1024)
    expect(vp.kind.value).toBe('desktop')

    vp.media.setWidth(820)
    await nextTick()
    expect(vp.kind.value).toBe('tablet')
    expect(vp.isTablet.value).toBe(true)
    expect(vp.isMobile.value).toBe(false)

    vp.media.setWidth(390)
    await nextTick()
    expect(vp.kind.value).toBe('mobile')
    expect(vp.isMobile.value).toBe(true)
    expect(vp.isDesktop.value).toBe(false)
  })

  it('多次调用共享同一份状态，避免重复注册 matchMedia 监听', async () => {
    vi.resetModules()
    installMatchMedia(390)
    const mod = await import('@/composables/useViewport')
    const a = mod.useViewport()
    const b = mod.useViewport()
    expect(a.isMobile).toBe(b.isMobile)
  })
})
