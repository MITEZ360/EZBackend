import { computed, readonly, ref } from 'vue'

/**
 * 视口断点：mobile ≤ 767px，tablet 768–1023px，desktop ≥ 1024px。
 *
 * 与 `src/styles/responsive.scss` 中的 @media 断点保持一致；改这里必须同步改样式。
 * 整个应用共享同一组 ref，避免每个组件各挂一个 matchMedia 监听。
 */
export const BP_MOBILE = 768
export const BP_TABLET = 1024

export type ViewportKind = 'mobile' | 'tablet' | 'desktop'

const MOBILE_QUERY = `(max-width: ${BP_MOBILE - 1}px)`
const TABLET_QUERY = `(min-width: ${BP_MOBILE}px) and (max-width: ${BP_TABLET - 1}px)`

function mediaMatches(query: string): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia(query).matches
}

const mobile = ref(mediaMatches(MOBILE_QUERY))
const tablet = ref(mediaMatches(TABLET_QUERY))

if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
  const bind = (query: string, target: { value: boolean }) => {
    const mq = window.matchMedia(query)
    const update = (e: MediaQueryListEvent) => {
      target.value = e.matches
    }
    // 旧版 Safari 只有 addListener；优先用标准方法
    if (typeof mq.addEventListener === 'function') mq.addEventListener('change', update)
    else mq.addListener(update)
  }
  bind(MOBILE_QUERY, mobile)
  bind(TABLET_QUERY, tablet)
}

const desktop = computed(() => !mobile.value && !tablet.value)
const kind = computed<ViewportKind>(() =>
  mobile.value ? 'mobile' : tablet.value ? 'tablet' : 'desktop',
)

/**
 * 响应式断点状态。返回只读 ref，组件直接读取即可随视口变化更新。
 *
 * 仅用于布局/结构切换（如移动端抽屉侧栏），纯样式差异请交给 CSS @media，
 * 不要用 JS 判断给元素加 class 来代替媒体查询。
 */
export function useViewport() {
  return {
    isMobile: readonly(mobile),
    isTablet: readonly(tablet),
    isDesktop: readonly(desktop),
    kind: readonly(kind),
  }
}

/** 仅供测试重置/设置视口状态。 */
export function setViewportForTest(kind: ViewportKind): void {
  mobile.value = kind === 'mobile'
  tablet.value = kind === 'tablet'
}
