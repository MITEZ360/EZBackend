import { beforeEach, describe, expect, it } from 'vitest'
import zh from '@/i18n/locales/zh-CN'
import en from '@/i18n/locales/en'
import { setLocale, translate } from '@/i18n'

/**
 * 含 {占位符} 的文案必须在中文与英文包都登记。
 *
 * vue-i18n 在中文侧查不到 key 时会把 key 原文原样输出，{n}/{d} 不会被替换——
 * 英文词条写进模块 i18n 也救不了中文界面，必须同时有 zh-CN 的 identity 条目。
 */
describe('占位符词条登记', () => {
  it('源码中带 {占位符} 的文案必须同时在 zh-CN 与 en 登记', () => {
    const sources = import.meta.glob('/src/**/*.{vue,ts}', {
      query: '?raw',
      import: 'default',
      eager: true,
    }) as Record<string, string>
    const missing: string[] = []
    for (const [file, text] of Object.entries(sources)) {
      if (file.includes('/i18n/locales/')) continue
      for (const m of text.matchAll(/(?:\$t|\bt)\(\s*'([^']*\{[^']*)'/g)) {
        const key = m[1]
        if (!(key in zh) || !(key in en)) missing.push(`${key} (${file})`)
      }
    }
    expect(missing).toEqual([])
  })
})

describe('中文界面占位符插值', () => {
  beforeEach(() => setLocale('zh-CN'))

  it('运行参数模块列表的计数与依赖文案完成插值', () => {
    expect(translate('当前运行 {n} 个模块', { n: 3 })).toBe('当前运行 3 个模块')
    expect(translate('依赖 {d}', { d: 'auth、registry' })).toBe('依赖 auth、registry')
  })

  it('其他模块的占位符文案同样插值', () => {
    expect(translate('权限点 {n}', { n: 12 })).toBe('权限点 12')
    expect(translate('匿名 {n}', { n: 2 })).toBe('匿名 2')
    expect(translate('系统申请 {mem}', { mem: '128 MB' })).toBe('系统申请 128 MB')
    expect(translate('确定删除环境「{name}」？', { name: 'prod' })).toBe('确定删除环境「prod」？')
    expect(translate('下架后客户端立刻查不到「{title}」，重新上架不受影响。', { title: '测试' })).toBe(
      '下架后客户端立刻查不到「测试」，重新上架不受影响。',
    )
  })
})
