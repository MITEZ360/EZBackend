/** 时间、字节、时长等展示格式化（语言与时区跟随 i18n 偏好） */
import { translate } from '@/i18n'

/** 当前用户时区；空值或非法值回退浏览器本地时区 */
function zone(): string | undefined {
  try {
    const tz = (window as unknown as { __tenonTz?: string }).__tenonTz
    if (!tz) return undefined
    new Intl.DateTimeFormat('en-US', { timeZone: tz }).format(new Date())
    return tz
  } catch {
    return undefined
  }
}

/** 由偏好模块设置展示时区，格式化工具不直接依赖 store，避免循环引用 */
export function setDisplayTimezone(tz?: string) {
  ;(window as unknown as { __tenonTz?: string }).__tenonTz = tz || undefined
}

function parts(d: Date) {
  const tz = zone()
  const fmt = new Intl.DateTimeFormat('en-CA', {
    timeZone: tz, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
  })
  const map: Record<string, string> = {}
  for (const p of fmt.formatToParts(d)) map[p.type] = p.value
  // en-CA 的 24 小时制在部分环境会输出 24:00:00，归零为 00
  const hour = map.hour === '24' ? '00' : map.hour
  return { date: `${map.year}-${map.month}-${map.day}`, time: `${hour}:${map.minute}:${map.second}` }
}

export function fmtTime(value?: string | Date | null, withSeconds = true): string {
  if (!value) return '-'
  const d = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(d.getTime())) return String(value)
  const { date, time } = parts(d)
  return `${date} ${withSeconds ? time : time.slice(0, 5)}`
}

/**
 * 短格式 MM-DD HH:mm，用于表格内的时间列。
 *
 * 单独提供而不是让页面自己 new Date + padStart：页面那样做会绕开用户的时区
 * 偏好，服务器与浏览器时区不同时，同一行数据在两个页面显示不同时间。
 */
export function fmtShortTime(value?: string | Date | null): string {
  if (!value) return '-'
  const d = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(d.getTime())) return String(value)
  const { date, time } = parts(d)
  return `${date.slice(5)} ${time.slice(0, 5)}`
}

export function fmtDate(value?: string | Date | null): string {
  if (!value) return '-'
  const d = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(d.getTime())) return String(value)
  return parts(d).date
}

/** 相对时间：3 分钟前 / 昨天 / 2026-10-01 */
export function fromNow(value?: string | Date | null): string {
  if (!value) return '-'
  const d = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(d.getTime())) return String(value)
  const diff = Date.now() - d.getTime()
  // 未来时间（如任务的下次执行）需要正向表达，否则一律落到「刚刚」
  if (diff < 0) {
    const mins = Math.ceil(-diff / 60000)
    if (mins < 60) return translate('{n} 分钟后', { n: mins })
    const hours = Math.floor(mins / 60)
    if (hours < 24) return translate('{n} 小时后', { n: hours })
    return translate('{n} 天后', { n: Math.floor(hours / 24) })
  }
  const min = Math.floor(diff / 60000)
  if (min < 1) return translate('刚刚')
  if (min < 60) return translate('{n} 分钟前', { n: min })
  const hour = Math.floor(min / 60)
  if (hour < 24) return translate('{n} 小时前', { n: hour })
  const day = Math.floor(hour / 24)
  if (day === 1) return translate('昨天')
  if (day < 30) return translate('{n} 天前', { n: day })
  return fmtDate(d)
}

export function fmtBytes(n?: number | null): string {
  if (n === undefined || n === null) return '-'
  if (n < 1024) return `${n} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let value = n
  let i = -1
  do {
    value /= 1024
    i += 1
  } while (value >= 1024 && i < units.length - 1)
  return `${value.toFixed(1)} ${units[i]}`
}

export function fmtDuration(seconds?: number | null): string {
  if (!seconds && seconds !== 0) return '-'
  if (seconds < 60) return `${Math.round(seconds)} ${translate('秒')}`
  if (seconds < 3600) return `${Math.floor(seconds / 60)} ${translate('分钟')}`
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} ${translate('小时')}`
  return `${Math.floor(seconds / 86400)} ${translate('天')}`
}

/**
 * 数字千分位。固定 locale 而不是跟随 navigator.language。
 *
 * `Number.toLocaleString()` 不传参时按浏览器语言环境格式化：同一份数据在
 * 中文 Windows 是 `1,234,567`，在某些 locale 用窄空格分组。内网终端语言环境
 * 不统一，同一个页面在两台机器上显示不同的数字分隔符，对账时会被当成数据差异。
 */
export function fmtNumber(n?: number | null): string {
  if (n === undefined || n === null || Number.isNaN(n)) return '-'
  return new Intl.NumberFormat('zh-CN').format(n)
}

/**
 * 复制文本到剪贴板，返回是否成功。
 *
 * 优先用 Clipboard API，失败或不可用时回退 execCommand：
 * Clipboard API 只在安全上下文（HTTPS 或 localhost）可用，内网 HTTP 部署下
 * `navigator.clipboard` 直接是 undefined——页面里四处直接调用的结果是用户点
 * "复制"没有任何反应。execCommand 已被标记废弃，但它是 HTTP 环境下唯一能用
 * 的路径，比"静默失败"好。
 */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // 权限被拒或非安全上下文：继续走回退路径
  }
  return legacyCopy(text)
}

function legacyCopy(text: string): boolean {
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    // 放到视口外，避免页面滚动跳动
    ta.style.position = 'fixed'
    ta.style.top = '-1000px'
    ta.setAttribute('readonly', '')
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

/** 触发浏览器下载 */
export function saveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}
