import { describe, expect, it } from 'vitest'
import zh from '@/i18n/locales/zh-CN'
import en from '@/i18n/locales/en'

/**
 * 词条一致性。
 *
 * 这个仓库的约定是「中文原文即 key」：zh-CN 列出已审校的 key，en 是同一批 key 的译文，
 * 缺失时 vue-i18n 回退显示中文原文 —— 也就是说漏翻译不会报错，只会在英文界面里
 * 冒出一句中文。这类问题靠人工看界面很难发现（要切到英文、还要恰好走到那个页面），
 * 用一条断言覆盖掉最省事。
 */
describe('中英词条', () => {
  const zhKeys = Object.keys(zh as Record<string, string>)

  it('zh-CN 里的每个 key 在 en 里都有对应条目', () => {
    const missing = zhKeys.filter((k) => !(k in (en as Record<string, string>)))
    expect(missing, `英文包缺这些词条: ${missing.join(' / ')}`).toEqual([])
  })

  it('译文不能是空串（空串比缺失更隐蔽：界面直接白一块）', () => {
    const empty = zhKeys.filter((k) => {
      const v = (en as Record<string, string>)[k]
      return typeof v === 'string' && v.trim() === ''
    })
    expect(empty, `英文译文为空: ${empty.join(' / ')}`).toEqual([])
  })

  it('带插值的词条两边占位符要一致，否则参数会被吞掉', () => {
    const bad: string[] = []
    for (const k of zhKeys) {
      const zhSlots = k.match(/\{\w+\}/g) ?? []
      const enValue = (en as Record<string, string>)[k] ?? ''
      const enSlots = String(enValue).match(/\{\w+\}/g) ?? []
      // 顺序无关，但数量与名字必须对得上
      const a = [...zhSlots].sort().join(',')
      const b = [...enSlots].sort().join(',')
      if (a !== b) bad.push(`${k} -> ${enValue}`)
    }
    expect(bad, `占位符不一致: ${bad.join(' / ')}`).toEqual([])
  })
})
