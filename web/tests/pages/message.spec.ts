import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lastParam, mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  inbox: vi.fn(),
  sent: vi.fn(),
  storeRefresh: vi.fn(),
}))

vi.mock('@/api/message', () => ({
  messageApi: {
    inbox: mocks.inbox,
    sent: mocks.sent,
    detail: vi.fn(),
    markRead: vi.fn(),
    markAllRead: vi.fn(),
    remove: vi.fn(),
    batchRemove: vi.fn(),
    clearRead: vi.fn(),
    revoke: vi.fn(),
    send: vi.fn(),
  },
}))
vi.mock('@/api/system', () => ({ roleApi: { options: vi.fn().mockResolvedValue([]) } }))
vi.mock('@/api/user', () => ({ userApi: { options: vi.fn().mockResolvedValue([]) } }))
vi.mock('@/stores/message', () => ({
  useMessageStore: () => ({ refresh: mocks.storeRefresh }),
}))

import MessagePage from '@/modules/message/pages/index.vue'

function inboxRow(id: string, title: string) {
  return { messageId: id, title, type: 'notice', read: false, createdAt: new Date().toISOString() }
}

describe('消息中心页', () => {
  beforeEach(() => {
    mocks.inbox.mockReset()
    mocks.sent.mockReset()
    mocks.storeRefresh.mockReset()
    mocks.inbox.mockResolvedValue({ list: [inboxRow('m1', '欢迎使用')], total: 100 })
    mocks.sent.mockResolvedValue({
      list: [{ id: 's1', title: '系统公告', type: 'notice', audience: 'all', total: 10, read: 4, createdAt: new Date().toISOString() }],
      total: 100,
    })
    mocks.storeRefresh.mockResolvedValue(undefined)
  })

  it('挂载后按第一页取收件箱并刷新未读状态，不预先拉发送记录', async () => {
    const w = await mountPage(MessagePage)
    expect(mocks.inbox).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.inbox)).toMatchObject({ page: 1, page_size: 20 })
    expect(lastParam(mocks.inbox).status).toBeUndefined()
    expect(mocks.storeRefresh).toHaveBeenCalled()
    expect(mocks.sent).not.toHaveBeenCalled()
    expect(w.text()).toContain('欢迎使用')
    w.unmount()
  })

  it('翻页后丢弃已不在当前页的勾选，避免批量删除误伤', async () => {
    const w = await mountPage(MessagePage)
    w.vm.selected = ['m1']
    mocks.inbox.mockResolvedValue({ list: [inboxRow('m2', '上一条消息')], total: 100 })
    await w.vm.changeInboxPage(2)
    await flushPromises()
    expect(lastParam(mocks.inbox)).toMatchObject({ page: 2, page_size: 20 })
    expect(w.vm.selected).toEqual([])
    w.unmount()
  })

  it('切到发送记录按第一页取数，筛选与翻页各自独立', async () => {
    const w = await mountPage(MessagePage)
    w.vm.switchTab('sent')
    await flushPromises()
    expect(mocks.sent).toHaveBeenCalledTimes(1)
    expect(lastParam(mocks.sent)).toMatchObject({ page: 1, page_size: 10 })

    w.vm.sentFilters.keyword = '公告'
    w.vm.sentFilters.type = 'notice'
    w.vm.sentFilters.status = 'revoked'
    await w.vm.changeSentPage(2)
    await flushPromises()
    expect(lastParam(mocks.sent)).toMatchObject({
      page: 2,
      page_size: 10,
      keyword: '公告',
      type: 'notice',
      status: 'revoked',
    })

    // 两个列表互不影响：收件箱的请求仍按自己的筛选发
    mocks.inbox.mockClear()
    await w.vm.resetFilters()
    await flushPromises()
    expect(lastParam(mocks.inbox)).toMatchObject({ page: 1, page_size: 20 })
    expect(lastParam(mocks.inbox).keyword).toBeUndefined()
    expect(lastParam(mocks.inbox).type).toBeUndefined()
    expect(lastParam(mocks.inbox).status).toBeUndefined()
    w.unmount()
  })
})
