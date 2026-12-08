import { describe, expect, it } from 'vitest'
import {
  CONTENT_FORMATS,
  FORMAT_LABEL,
  formatLabel,
  isContentFormat,
  renderContent,
} from '@/utils/content'

describe('isContentFormat', () => {
  it('只认三种约定格式', () => {
    for (const f of CONTENT_FORMATS) expect(isContentFormat(f)).toBe(true)
    for (const bad of ['Markdown', 'richtext', '', null, undefined, 1]) {
      expect(isContentFormat(bad)).toBe(false)
    }
  })
})

describe('formatLabel', () => {
  it('未知格式按纯文本展示，与渲染降级保持一致', () => {
    expect(formatLabel('markdown')).toBe(FORMAT_LABEL.markdown)
    expect(formatLabel('weird')).toBe(FORMAT_LABEL.plain)
    expect(formatLabel()).toBe(FORMAT_LABEL.plain)
  })
})

describe('renderContent：正文来自第三方爬虫，必须按不可信输入处理', () => {
  it('空内容返回空结构，不产生 <p></p>', () => {
    expect(renderContent('', 'markdown')).toEqual({ html: null, text: '' })
  })

  it('纯文本与未知格式都不产出 HTML（交给 CSS pre-wrap 显示）', () => {
    expect(renderContent('<b>x</b>', 'plain').html).toBeNull()
    expect(renderContent('<b>x</b>', 'whatever').html).toBeNull()
    expect(renderContent('hi', 'plain').text).toBe('hi')
  })

  it('markdown 正常渲染', () => {
    const { html } = renderContent('# 标题\n\n**粗**', 'markdown')
    expect(html).toContain('<h1>')
    expect(html).toContain('<strong>粗</strong>')
  })

  it('markdown 里嵌的 HTML 不执行——这是刻意的降级而不是副作用', () => {
    const { html } = renderContent('正常文字 <img src=x onerror=alert(1)>', 'markdown')
    // 标签被转义成文本：看得见内容，但不会产生一个真的 <img> 去加载 x
    expect(html).not.toContain('<img')
    expect(html).toContain('&lt;img')
  })

  it('富文本会去掉脚本、内联样式与嵌入框', () => {
    const dirty = [
      '<p style="color:red">ok</p>',
      '<script>alert(1)</script>',
      '<iframe src="//evil"></iframe>',
      '<form><input name="p"></form>',
    ].join('')
    const { html } = renderContent(dirty, 'html')!
    expect(html).toContain('ok')
    expect(html).not.toContain('script')
    expect(html).not.toContain('iframe')
    expect(html).not.toContain('input')
    expect(html).not.toContain('style=')
  })

  it('外链一律补 target 与 rel，避免新窗口拿到 opener', () => {
    const { html } = renderContent('<a href="https://example.com">外链</a>', 'html')!
    expect(html).toContain('target="_blank"')
    expect(html).toContain('noopener')
    expect(html).toContain('noreferrer')
  })

  it('text 始终是原文，供「查看源码」式展示', () => {
    const raw = '**保留标记**'
    expect(renderContent(raw, 'markdown').text).toBe(raw)
  })
})
