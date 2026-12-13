import { afterEach, describe, expect, it } from 'vitest'
import { hasModule, resetRuntimeModules, setRuntimeModules } from '@/utils/modules'

// 构建期清单在 vitest 里未注入（VITE_MODULES 为空），等价于全量产物。
// 这里只验运行期清单的优先级与降级规则——那正是线上"全量二进制裁了模块"
// 与"接口没回来"两种情况的判定依据。

afterEach(() => resetRuntimeModules())

describe('hasModule', () => {
  it('没有运行期清单时按构建期清单（未注入即全量）', () => {
    expect(hasModule('membership')).toBe(true)
    expect(hasModule('news')).toBe(true)
  })

  it('运行期清单优先于构建期清单', () => {
    setRuntimeModules(['user', 'role'])
    expect(hasModule('user')).toBe(true)
    expect(hasModule('membership')).toBe(false)
  })

  it('空清单视为没拿到信息，回退而不清空', () => {
    setRuntimeModules([])
    expect(hasModule('membership')).toBe(true)
  })

  it('传 null 等同于没有运行期清单', () => {
    setRuntimeModules(null)
    expect(hasModule('membership')).toBe(true)
  })
})
