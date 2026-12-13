import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { MessageItem } from '@/api/types'

// 铃铛未读数只有一个真实风险：轮询叠加。start 被重复调用（布局重挂、
// 路由切换重复执行）时若不清旧定时器，请求次数会随刷新次数线性增长，
// 内网常驻标签页一天能多打几千次。这里用假时钟把这件事钉住。
const mocks = vi.hoisted(() => ({
  unreadCount: vi.fn(),
  recent: vi.fn(),
}))
vi.mock('@/api/message', () => ({ messageApi: mocks }))

async function freshStore() {
  vi.resetModules()
  setActivePinia(createPinia())
  const { useMessageStore } = await import('@/stores/message')
  return useMessageStore()
}

function item(id: string): MessageItem {
  return { id, title: id, content: '', read: false, createdAt: '2026-12-13T00:00:00Z' } as MessageItem
}

beforeEach(() => {
  vi.useFakeTimers()
  mocks.unreadCount.mockReset().mockResolvedValue({ count: 3 })
  mocks.recent.mockReset().mockResolvedValue([item('m1')])
})

afterEach(() => {
  vi.useRealTimers()
})

describe('message store', () => {
  it('刷新后写入未读数与最近消息', async () => {
    const store = await freshStore()
    await store.refresh()
    expect(store.unread).toBe(3)
    expect(store.recent).toHaveLength(1)
    expect(store.loading).toBe(false)
  })

  it('接口失败时保留上一次的数值，不把铃铛清零', async () => {
    const store = await freshStore()
    await store.refresh()
    mocks.unreadCount.mockRejectedValueOnce(new Error('断网'))
    await store.refresh()
    expect(store.unread).toBe(3)
    expect(store.loading).toBe(false)
  })

  it('重复 start 不叠加定时器', async () => {
    const store = await freshStore()
    store.start(1000)
    store.start(1000)
    // 每次 start 立即刷新一次，两次 start 共 2 次；随后 2 秒应只轮询 2 次
    await vi.advanceTimersByTimeAsync(2100)
    expect(mocks.unreadCount).toHaveBeenCalledTimes(4)
    store.stop()
  })

  it('reset 停表并清空状态', async () => {
    const store = await freshStore()
    await store.refresh()
    store.start(1000)
    store.reset()
    expect(store.unread).toBe(0)
    expect(store.recent).toHaveLength(0)
    const before = mocks.unreadCount.mock.calls.length
    await vi.advanceTimersByTimeAsync(5000)
    expect(mocks.unreadCount.mock.calls.length).toBe(before)
  })
})
