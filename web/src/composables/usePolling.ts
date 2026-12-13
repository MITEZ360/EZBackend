import { onBeforeUnmount, onMounted, watch, type Ref } from 'vue'

/**
 * 轮询的公用实现。
 *
 * 三个页面（集群、监控、消息）各写了一份 `setInterval + onUnmounted 清理`，
 * 共同缺陷是**没有处理页面可见性**：标签页切到后台后请求照发。浏览器会把后台
 * 定时器节流到分钟级，但仍然会打接口；十几个标签页开着，后端看到的是持续的
 * 无意义流量。
 *
 * 这里的规则：
 *  - 页面隐藏时暂停，恢复可见时立刻补一次（用户切回来看到的是新数据；
 *    等下一个周期会让页面"沉默"十几秒）；
 *  - 卸载时清理，且清理后在途的 tick 不再更新状态，避免 unmount 后赋值告警；
 *  - `enabled` 为 false 时停止，恢复时立即刷一次。
 *
 * 不在这里做请求去重与并发控制：调用方传入的 fn 自己决定要不要跳过（比如
 * loading 中不重入）。轮询只管"什么时候该调"。
 */
export function usePolling(
  fn: () => void | Promise<void>,
  intervalMs: number,
  options: { enabled?: Ref<boolean>; immediate?: boolean } = {},
) {
  const { enabled, immediate = true } = options
  let timer: number | undefined
  let disposed = false
  let running = false

  async function tick() {
    // 上次还没跑完就跳过这一轮：慢接口 + 短间隔会叠成并发风暴
    if (running || disposed) return
    running = true
    try {
      await fn()
    } finally {
      running = false
    }
  }

  function stop() {
    if (timer !== undefined) {
      window.clearInterval(timer)
      timer = undefined
    }
  }

  function start() {
    stop()
    if (disposed) return
    if (enabled && !enabled.value) return
    // 页面在后台时不启动：切回来时由 visibilitychange 触发一次
    if (document.hidden) return
    timer = window.setInterval(() => void tick(), intervalMs)
  }

  function onVisibility() {
    if (document.hidden) {
      stop()
      return
    }
    // 回到前台立刻补一次，再继续周期
    void tick()
    start()
  }

  onMounted(() => {
    document.addEventListener('visibilitychange', onVisibility)
    if (immediate) void tick()
    start()
  })

  onBeforeUnmount(() => {
    disposed = true
    stop()
    document.removeEventListener('visibilitychange', onVisibility)
  })

  if (enabled) {
    watch(enabled, (on) => {
      if (on) {
        void tick()
        start()
      } else {
        stop()
      }
    })
  }

  return {
    /** 手动刷新一次（不改变轮询节奏） */
    refresh: tick,
    start,
    stop,
  }
}
