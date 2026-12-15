import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({ prompt: vi.fn() }))

vi.mock('element-plus', () => ({ ElMessageBox: { prompt: mocks.prompt } }))

import { setLocale } from '@/i18n'
import { confirmDanger } from '@/utils/confirm'

describe('confirmDanger 高危操作二次确认', () => {
  beforeEach(() => {
    setLocale('zh-CN')
    mocks.prompt.mockReset()
  })

  it('默认要求输入 yes，忽略大小写与首尾空白', async () => {
    mocks.prompt.mockResolvedValue({ value: 'yes', action: 'confirm' })
    const ok = await confirmDanger({ title: '回滚数据库版本', message: '可能删表/删列' })
    expect(ok).toBe(true)
    expect(mocks.prompt).toHaveBeenCalledTimes(1)
    const [message, title, opts] = mocks.prompt.mock.calls[0]
    expect(title).toBe('回滚数据库版本')
    expect(message).toContain('可能删表/删列')
    expect(message).toContain('请输入 yes 确认。')
    expect(opts.type).toBe('error')
    expect(opts.inputPlaceholder).toBe('yes')
    expect(opts.inputPattern.test('yes')).toBe(true)
    expect(opts.inputPattern.test(' YES ')).toBe(true)
    expect(opts.inputPattern.test('no')).toBe(false)
    expect(opts.inputPattern.test('')).toBe(false)
  })

  it('用户取消时返回 false，不执行后续操作', async () => {
    mocks.prompt.mockRejectedValue(new Error('cancel'))
    expect(await confirmDanger({ title: '重启服务', message: '将重启全部节点' })).toBe(false)
  })

  it('自定义确认词与按钮文案生效', async () => {
    mocks.prompt.mockResolvedValue({ value: 'CLEAR', action: 'confirm' })
    const ok = await confirmDanger({
      title: '清空缓存',
      message: '所有用户需要重新登录',
      phrase: 'CLEAR',
      confirmButtonText: '确认清空',
    })
    expect(ok).toBe(true)
    const opts = mocks.prompt.mock.calls[0][2]
    expect(opts.confirmButtonText).toBe('确认清空')
    expect(opts.inputPlaceholder).toBe('CLEAR')
    expect(opts.inputErrorMessage).toBe('确认词不匹配，请输入 CLEAR')
    expect(opts.inputPattern.test('clear')).toBe(true)
    expect(opts.inputPattern.test('yes')).toBe(false)
  })
})
