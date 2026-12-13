import { defineComponent, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { usePolling } from '@/composables/usePolling'

/**
 * 轮询的三条行为都要钉住：
 *  1. 挂载后立即执行一次，随后按间隔重复；
 *  2. 页面隐藏时停止，恢复可见时立刻补一次（不能等下一个周期）；
 *  3. 卸载后不再触发，且不残留定时器。
 *
 * 这三条正是三个页面各自实现时都漏掉的（尤其第 2 条）。
 */

function mountPolling(fn: () => void, intervalMs = 1000, enabled?: any) {
  const Comp = defineComponent({
    setup() {
      usePolling(fn, intervalMs, { enabled })
      return () => null
    },
  })
  return mount(Comp)
}

function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('usePolling', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    Object.defineProperty(document, 'hidden', { value: false, configurable: true })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('挂载后立即执行并按间隔重复', async () => {
    const fn = vi.fn()
    const w = mountPolling(fn, 1000)
    await nextTick()
    expect(fn).toHaveBeenCalledTimes(1)

    // 逐周期推进：tick 是 async，一次跳过三个周期会让第二、三个落在
    // 「上一轮还没结束」的窗口里被跳过——真实环境里间隔 1 秒远大于微任务队列，
    // 但测试用假定时器时必须让微任务有机会跑。
    for (let i = 0; i < 3; i++) {
      vi.advanceTimersByTime(1000)
      await nextTick()
    }
    expect(fn).toHaveBeenCalledTimes(4)
    w.unmount()
  })

  it('页面隐藏时暂停，恢复时立刻补一次', async () => {
    const fn = vi.fn()
    const w = mountPolling(fn, 1000)
    await nextTick()
    expect(fn).toHaveBeenCalledTimes(1)

    setHidden(true)
    vi.advanceTimersByTime(5000)
    expect(fn).toHaveBeenCalledTimes(1) // 后台不再请求

    setHidden(false)
    await nextTick()
    // 恢复时立刻补一次，而不是等下一个 1 秒
    expect(fn).toHaveBeenCalledTimes(2)
    w.unmount()
  })

  it('卸载后不再触发', async () => {
    const fn = vi.fn()
    const w = mountPolling(fn, 1000)
    await nextTick()
    w.unmount()

    vi.advanceTimersByTime(5000)
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('上一次未结束时跳过这一轮，避免慢接口叠成并发', async () => {
    let resolve: (() => void) | undefined
    const fn = vi.fn().mockImplementation(
      () =>
        new Promise<void>((r) => {
          resolve = r
        }),
    )
    const w = mountPolling(fn, 1000)
    await nextTick()

    // 第一轮还挂着，推进两个周期不应再调用
    vi.advanceTimersByTime(2000)
    expect(fn).toHaveBeenCalledTimes(1)

    resolve?.()
    await nextTick()
    vi.advanceTimersByTime(1000)
    expect(fn).toHaveBeenCalledTimes(2)
    w.unmount()
  })
})
