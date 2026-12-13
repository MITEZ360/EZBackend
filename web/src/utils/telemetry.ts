/**
 * 前端埋点：错误、页面访问、Web Vitals。
 *
 * 三部分都按事实标准来，没有自造模型：
 * - 错误：window.onerror / unhandledrejection / 框架 errorHandler 三个标准钩子；
 * - 性能：web-vitals 库的 LCP / INP / CLS / FCP / TTFB（Core Web Vitals 的官方度量）；
 * - 传输：navigator.sendBeacon（W3C Beacon，页面卸载时也能送出），失败回退 fetch+keepalive。
 *
 * 只做批量、采样与脱敏，事件模型保持四类（见后端 handler 的白名单）。
 * page 一律用路由模板而不是完整 URL：查询参数不进标签，避免基数爆炸与泄漏。
 */

export type FrontendEvent = {
  type: 'error' | 'pageview' | 'event' | 'web-vital'
  name?: string
  value?: number
  page?: string
  message?: string
  stack?: string
  kind?: string
  traceId?: string
  ts: number
}

// 公开组（/api/v1 下的 public 路由组）：匿名可调，不走令牌。
// 不用 /api/open/v1：那一组的前提是 apikey 模块，裁剪掉 apikey 的发行版里整组不存在。
const ENDPOINT = '/api/v1/frontend/events'
// 与服务端 frontendEventLimit 保持一致；超出部分丢弃而不是被整批拒绝。
const MAX_BATCH = 50
const FLUSH_DELAY = 5000
const PAGEVIEW_SAMPLE = 0.1

let queue: FrontendEvent[] = []
let timer: number | undefined
let currentPage = ''
let installed = false

/** 由路由钩子调用：记录当前页面的路由模板（如 /system/user） */
export function setCurrentPage(page: string) {
  currentPage = page
}

function truncate(s: string | undefined, max: number): string | undefined {
  if (!s) return undefined
  return s.length > max ? s.slice(0, max) : s
}

function push(event: FrontendEvent) {
  if (queue.length >= MAX_BATCH) {
    // 队列满时先冲刷，避免无限占用内存
    void flush()
  }
  queue.push(event)
  if (timer === undefined) {
    timer = window.setTimeout(() => void flush(), FLUSH_DELAY)
  }
}

/** 立即发送队列；页面隐藏/卸载时调用 */
export function flush() {
  if (timer !== undefined) {
    window.clearTimeout(timer)
    timer = undefined
  }
  if (queue.length === 0) return
  const batch = queue
  queue = []

  const body = JSON.stringify({ events: batch })
  // sendBeacon 是卸载阶段唯一可靠的通道；返回 false 表示浏览器拒收（队列满），
  // 这时回退 fetch+keepalive，再不行只能丢弃——埋点不该反过来影响业务。
  try {
    const blob = new Blob([body], { type: 'application/json' })
    if (navigator.sendBeacon?.(ENDPOINT, blob)) return
  } catch {
    /* 落到下面的 fetch */
  }
  void fetch(ENDPOINT, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body,
    keepalive: true,
  }).catch(() => {
    /* 上报失败静默：不弹窗、不重试，避免与业务错误混淆 */
  })
}

/** 记录一次页面访问（采样） */
export function reportPageview(page: string) {
  if (Math.random() > PAGEVIEW_SAMPLE) return
  push({ type: 'pageview', page, ts: Date.now() })
}

/**
 * 记录一次业务事件。新页面要埋「导出成功」「批量删除」这类动作时调用它，
 * 不要各自拼 sendBeacon——队列、批量、脱敏、通道回退都在这里。
 *
 * name 只进日志明细，不进指标标签：标签基数必须由服务端决定，否则任何调用方
 * 都能用随机名字把 tenon_frontend_events_total 打爆。
 */
export function track(name: string, page?: string) {
  push({
    type: 'event',
    // 与错误、页面访问一样按字段上限截断，服务端还会再截一次
    name: truncate(name, 64),
    page: page ? truncate(page, 128) : currentPage,
    ts: Date.now(),
  })
}

/** 记录一次前端错误 */
export function reportError(kind: string, err: unknown, extra?: string) {
  const message =
    err instanceof Error ? err.message : typeof err === 'string' ? err : JSON.stringify(err)
  const stack = err instanceof Error ? err.stack : undefined
  push({
    type: 'error',
    kind,
    page: currentPage,
    message: truncate(extra ? `${message} (${extra})` : message, 512),
    stack: truncate(stack, 4096),
    ts: Date.now(),
  })
}

/**
 * 安装全局钩子。幂等：重复调用不会重复注册。
 *
 * Vue 组件的 render/watch 异常不会冒泡到 window.onerror，必须由框架的
 * errorHandler 捕获——两者都挂，才能覆盖「渲染期崩」与「回调里崩」。
 */
export function installTelemetry() {
  if (installed) return
  installed = true

  window.addEventListener('error', (e) => {
    // 资源加载失败（img/script/css）不产生 message，target 是元素
    const target = e.target as HTMLElement | null
    if (target && target !== (window as unknown as HTMLElement) && target.tagName) {
      reportError('resource', `加载失败: ${target.tagName.toLowerCase()}`)
      return
    }
    reportError('js', e.error ?? e.message)
  })

  window.addEventListener('unhandledrejection', (e) => {
    reportError('promise', e.reason)
  })

  // 页面切到后台/卸载时立刻冲刷：定时器已经不会再触发
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') flush()
  })
  window.addEventListener('pagehide', flush)

  // Web Vitals 只上报一次（每页）
  if (typeof PerformanceObserver !== 'undefined') {
    void import('web-vitals').then((m) => {
      const onMetric = (metric: { name: string; value: number }) => {
        push({ type: 'web-vital', name: metric.name, value: metric.value, page: currentPage, ts: Date.now() })
      }
      m.onLCP(onMetric)
      m.onINP(onMetric)
      m.onCLS(onMetric)
      m.onFCP(onMetric)
      m.onTTFB(onMetric)
    })
  }
}

/** 测试用：重置内部队列 */
export function __resetTelemetryForTest() {
  queue = []
  if (timer !== undefined) {
    window.clearTimeout(timer)
    timer = undefined
  }
  installed = false
  currentPage = ''
}

/** 测试用：读取当前队列 */
export function __queueForTest(): FrontendEvent[] {
  return queue
}
