/**
 * 本地存储的统一入口。
 *
 * 为什么不直接用 localStorage：
 *  - Safari 无痕模式与"存储配额已满"时 `setItem` 会抛 QuotaExceededError，
 *    页面里直接调用会把异常抛进业务逻辑。写令牌时抛异常，表现是"登录成功但
 *    下一次请求没有令牌"，用户看到的是莫名其妙地掉登录。
 *  - `getItem` 在禁用存储的环境下也可能抛（部分企业策略），读偏好时不该
 *    让整个应用起不来。
 *
 * 因此这里的规则是：读失败返回 null，写失败静默降级到内存。内存态在本次会话
 * 内仍然有效，只是刷新后会丢——比崩掉或静默掉登录好。
 *
 * 键名统一 `tenon.` 前缀，避免与同域下的其他应用（或调试时手写的键）冲突。
 */

/** 内存兜底：存储不可用时，本次会话内仍然读写一致 */
const memory = new Map<string, string>()

/** 探测一次存储是否可用，避免每次读写都进 try/catch 的异常路径 */
let available: boolean | undefined

function usable(): boolean {
  if (available !== undefined) return available
  try {
    const probe = '__tenon_probe__'
    window.localStorage.setItem(probe, '1')
    window.localStorage.removeItem(probe)
    available = true
  } catch {
    available = false
  }
  return available
}

export function getItem(key: string): string | null {
  if (!usable()) return memory.get(key) ?? null
  try {
    return window.localStorage.getItem(key)
  } catch {
    return memory.get(key) ?? null
  }
}

/** 写入；返回是否落到了持久存储（false 表示只在内存里） */
export function setItem(key: string, value: string): boolean {
  if (!usable()) {
    memory.set(key, value)
    return false
  }
  try {
    window.localStorage.setItem(key, value)
    return true
  } catch {
    // 配额满或隐私模式：退到内存，至少本次会话内行为一致
    memory.set(key, value)
    return false
  }
}

export function removeItem(key: string): void {
  memory.delete(key)
  if (!usable()) return
  try {
    window.localStorage.removeItem(key)
  } catch {
    // 删不掉不影响正确性：读的时候已经取不到需要的数据
  }
}

/** 读 JSON；解析失败或不存在时返回 fallback，不让脏数据炸掉调用方 */
export function getJSON<T>(key: string, fallback: T): T {
  const raw = getItem(key)
  if (raw === null) return fallback
  try {
    return JSON.parse(raw) as T
  } catch {
    return fallback
  }
}

export function setJSON(key: string, value: unknown): boolean {
  return setItem(key, JSON.stringify(value))
}
