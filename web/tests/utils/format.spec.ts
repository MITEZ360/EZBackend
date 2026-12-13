import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLocale } from '@/i18n'
import {
  copyText,
  fmtBytes,
  fmtDate,
  fmtDuration,
  fmtNumber,
  fmtTime,
  fromNow,
  saveBlob,
  setDisplayTimezone,
} from '@/utils/format'

// 断言里出现具体时间文本，就必须先钉死语言与时区，否则在任何 CI 机器上结果都不同。
beforeEach(() => {
  setLocale('zh-CN')
  setDisplayTimezone('Asia/Shanghai')
})

afterEach(() => {
  setDisplayTimezone(undefined)
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('fmtTime / fmtDate：空值与非法值都不能显示成 "Invalid Date"', () => {
  it('空值统一显示 "-"', () => {
    expect(fmtTime(null)).toBe('-')
    expect(fmtTime(undefined)).toBe('-')
    expect(fmtDate('')).toBe('-')
  })

  it('按展示时区格式化，而不是浏览器本地时区', () => {
    // 03:04:05Z 在上海是 11:04:05
    expect(fmtTime('2026-01-02T03:04:05Z')).toBe('2026-01-02 11:04:05')
    expect(fmtDate('2026-01-02T03:04:05Z')).toBe('2026-01-02')
  })

  it('不要秒时只留到分钟', () => {
    expect(fmtTime('2026-01-02T03:04:05Z', false)).toBe('2026-01-02 11:04')
  })

  it('时区换成 UTC 后同一时刻显示不同时间（确认时区真的生效）', () => {
    setDisplayTimezone('UTC')
    expect(fmtTime('2026-01-02T03:04:05Z')).toBe('2026-01-02 03:04:05')
  })

  it('无法解析的字符串原样回显，便于排查是哪条数据坏了', () => {
    expect(fmtTime('not-a-date')).toBe('not-a-date')
    expect(fmtDate('not-a-date')).toBe('not-a-date')
  })

  it('接受 Date 对象与时间戳字符串', () => {
    expect(fmtTime(new Date('2026-01-02T03:04:05Z'))).toBe('2026-01-02 11:04:05')
  })
})

describe('fromNow：中文相对时间', () => {
  const now = new Date('2026-12-08T12:00:00Z')

  function at(offsetMs: number): string {
    vi.useFakeTimers()
    vi.setSystemTime(now)
    return fromNow(new Date(now.getTime() - offsetMs))
  }

  it('一分钟以内算「刚刚」', () => {
    expect(at(30_000)).toBe('刚刚')
  })

  it('分钟 / 小时 / 天逐级降级', () => {
    expect(at(3 * 60_000)).toBe('3 分钟前')
    expect(at(3 * 3600_000)).toBe('3 小时前')
    expect(at(26 * 3600_000)).toBe('昨天')
    expect(at(5 * 24 * 3600_000)).toBe('5 天前')
  })

  it('超过 30 天回到具体日期', () => {
    expect(at(40 * 24 * 3600_000)).toMatch(/^\d{4}-\d{2}-\d{2}$/)
  })

  it('未来时间要正向表达（任务的「下次执行」不能显示成刚刚）', () => {
    expect(at(-10 * 60_000)).toBe('10 分钟后')
    expect(at(-3 * 3600_000)).toBe('3 小时后')
    expect(at(-3 * 24 * 3600_000)).toBe('3 天后')
  })

  it('空值与非法值同样回显占位', () => {
    expect(fromNow(null)).toBe('-')
    expect(fromNow('bad')).toBe('bad')
  })
})

describe('fmtBytes：按 1024 进位，保留一位小数', () => {
  it('空值显示占位而不是 0 B', () => {
    expect(fmtBytes(null)).toBe('-')
    expect(fmtBytes(undefined)).toBe('-')
  })

  it('小于 1KB 用字节，不带小数', () => {
    expect(fmtBytes(0)).toBe('0 B')
    expect(fmtBytes(512)).toBe('512 B')
  })

  it('逐级进位', () => {
    expect(fmtBytes(1024)).toBe('1.0 KB')
    expect(fmtBytes(1536)).toBe('1.5 KB')
    expect(fmtBytes(1024 ** 2)).toBe('1.0 MB')
    expect(fmtBytes(1024 ** 3)).toBe('1.0 GB')
  })

  it('超过 TB 后不再进位（否则会出现不存在的 EB 单位）', () => {
    expect(fmtBytes(1024 ** 6)).toMatch(/ TB$/)
  })
})

describe('fmtDuration', () => {
  it('0 秒是有效值，不能当成空', () => {
    expect(fmtDuration(0)).toBe('0 秒')
    expect(fmtDuration(null)).toBe('-')
  })

  it('按秒 / 分钟 / 小时 / 天分档', () => {
    expect(fmtDuration(45)).toBe('45 秒')
    expect(fmtDuration(90)).toBe('1 分钟')
    expect(fmtDuration(3700)).toBe('1 小时')
    expect(fmtDuration(90_000)).toBe('1 天')
  })
})

describe('saveBlob：下载后要释放对象 URL', () => {
  it('挂载 <a> 触发点击，再移除并 revoke', () => {
    const create = vi.fn(() => 'blob:fake')
    const revoke = vi.fn()
    vi.stubGlobal('URL', { ...URL, createObjectURL: create, revokeObjectURL: revoke })
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    saveBlob(new Blob(['x']), 'export.csv')

    expect(create).toHaveBeenCalledOnce()
    expect(click).toHaveBeenCalledOnce()
    expect(revoke).toHaveBeenCalledWith('blob:fake')
    // 不能留在 DOM 里：每次导出都挂一个隐藏 <a> 会越积越多
    expect(document.querySelectorAll('a[download]').length).toBe(0)
  })
})

// 数字千分位与剪贴板是这轮从各页面收敛出来的公用实现：
// 前者固定 locale，后者在非安全上下文（内网 HTTP）下必须有回退，
// 否则用户点"复制"没有任何反应。

describe('数字与剪贴板', () => {
  it('fmtNumber 固定 zh-CN 分组，不受浏览器 locale 影响', () => {
    expect(fmtNumber(1234567)).toBe('1,234,567')
    expect(fmtNumber(0)).toBe('0')
    // 空值显示占位符而不是 NaN
    expect(fmtNumber(undefined)).toBe('-')
    expect(fmtNumber(null)).toBe('-')
  })

  it('copyText 在 Clipboard API 可用时直接写入', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })

    await expect(copyText('abc')).resolves.toBe(true)
    expect(writeText).toHaveBeenCalledWith('abc')
  })

  it('copyText 在 Clipboard API 缺失时回退 execCommand', async () => {
    // 内网 HTTP 部署下 navigator.clipboard 是 undefined
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true })
    const exec = vi.fn().mockReturnValue(true)
    document.execCommand = exec

    await expect(copyText('abc')).resolves.toBe(true)
    expect(exec).toHaveBeenCalledWith('copy')
  })
})
