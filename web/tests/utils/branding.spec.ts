import { beforeEach, describe, expect, it } from 'vitest'
import { DEFAULT_FAVICON, applyFavicon } from '@/utils/branding'

// 浏览器标签页图标跟随 app.icon：自定义图片去掉 SVG type，清空后回落内置图标。
describe('applyFavicon', () => {
  beforeEach(() => {
    document.head.innerHTML = '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />'
  })

  function icon(): HTMLLinkElement {
    const el = document.head.querySelector<HTMLLinkElement>('link[rel="icon"]')
    if (!el) throw new Error('缺少 favicon link')
    return el
  }

  it('设置自定义图标时替换 href 并移除 svg type，避免 png 按 svg 解析', () => {
    applyFavicon('  /uploads/brand/icon.png  ')
    expect(icon().getAttribute('href')).toBe('/uploads/brand/icon.png')
    expect(icon().hasAttribute('type')).toBe(false)
  })

  it('空值或空白回落到内置 favicon', () => {
    applyFavicon('/uploads/brand/icon.png')
    applyFavicon('')
    expect(icon().getAttribute('href')).toBe(DEFAULT_FAVICON)
    expect(icon().getAttribute('type')).toBe('image/svg+xml')
    applyFavicon('   ')
    expect(icon().getAttribute('href')).toBe(DEFAULT_FAVICON)
  })

  it('页面里没有 icon link 时自动补一个', () => {
    document.head.innerHTML = ''
    applyFavicon('/uploads/brand/icon.png')
    expect(icon().getAttribute('href')).toBe('/uploads/brand/icon.png')
  })
})
