/**
 * 测试环境垫片。
 *
 * jsdom 没有实现少数浏览器 API，而 Element Plus 的弹层/表格在挂载时会碰它们。
 * 这里给最小可用的替身，避免每个用例各写一遍 —— 注意是「能跑」，不是「行为正确」：
 * 单测不该依赖布局，需要真实尺寸的场景放到实机验证。
 */
import axios, { type AxiosAdapter } from 'axios'

// el-dialog / el-select 用 ResizeObserver 监听尺寸变化
class NoopObserver {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
  takeRecords(): [] {
    return []
  }
}

globalThis.ResizeObserver ??= NoopObserver as unknown as typeof ResizeObserver
globalThis.IntersectionObserver ??= NoopObserver as unknown as typeof IntersectionObserver

// 主题按「系统深色」判断时会查 prefers-color-scheme
if (!globalThis.matchMedia) {
  globalThis.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof globalThis.matchMedia
}

// el-dialog 的滚动锁会读写 body 样式；happy-dom 支持，但部分用例会清空 body，
// 这里只保证 document.body 始终存在。
if (!document.body) document.body = document.createElement('body')

/**
 * 断网：单测一律不许真的发 HTTP。
 *
 * axios 在 `create()` 时就把 `defaults.adapter` 拷进实例，所以适配器必须在这里
 * 装（setup 先于被测模块求值），在用例里改 `axios.defaults.adapter` 是改不动的。
 * 想发请求的用例往 `adapterHolder.handler` 上挂假适配器即可，请求仍会走
 * 真实的拦截器链路 —— 测的是我们自己的逻辑，不是 mock 出来的近路。
 */
const adapterHolder: { handler: AxiosAdapter | null } = ((globalThis as Record<string, unknown>)
  .__tenonAdapter ??= { handler: null }) as { handler: AxiosAdapter | null }

const offline: AxiosAdapter = (config) =>
  Promise.reject(
    Object.assign(new Error('单元测试禁止联网：请先在用例里注册假适配器'), {
      config,
      isAxiosError: true,
    }),
  )

axios.defaults.adapter = (config) => (adapterHolder.handler ?? offline)(config)

export { adapterHolder }
