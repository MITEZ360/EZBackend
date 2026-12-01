import MarkdownIt from 'markdown-it'
import DOMPurify from 'dompurify'

/** 正文格式，与后端 model.ContentFormats 一一对应 */
export type ContentFormat = 'plain' | 'markdown' | 'html'

export const CONTENT_FORMATS: ContentFormat[] = ['plain', 'markdown', 'html']

export function isContentFormat(v: unknown): v is ContentFormat {
  return v === 'plain' || v === 'markdown' || v === 'html'
}

/**
 * html: false 是刻意的。正文全部来自第三方爬虫，允许 markdown 里嵌 HTML
 * 等于给上游开了一个注入入口——他们被入侵，我们的管理端就跟着执行脚本。
 * 需要富文本就走 html 格式，那条路径会过 DOMPurify。
 */
const md = new MarkdownIt({ html: false, linkify: true, breaks: true })

const SANITIZE = {
  FORBID_TAGS: ['style', 'script', 'iframe', 'form', 'input', 'object', 'embed'],
  FORBID_ATTR: ['style'],
  ADD_ATTR: ['target'],
}

DOMPurify.addHook('afterSanitizeAttributes', (node) => {
  if (node.tagName === 'A') {
    node.setAttribute('target', '_blank')
    node.setAttribute('rel', 'noopener noreferrer nofollow')
  }
})

export interface RenderedContent {
  /** 可直接 v-html 的安全 HTML；纯文本时为 null */
  html: string | null
  /** 纯文本展示用（保留换行，交给 CSS pre-wrap） */
  text: string
}

/**
 * 按格式渲染正文。
 *
 * 不认识的格式一律降级成纯文本：内容比样式重要，客户端没升级时
 * 显示带符号的原文，也好过整块空白。
 */
export function renderContent(content: string, format?: string): RenderedContent {
  if (!content) return { html: null, text: '' }
  switch (format) {
    case 'markdown':
      return { html: DOMPurify.sanitize(md.render(content), SANITIZE), text: content }
    case 'html':
      return { html: DOMPurify.sanitize(content, SANITIZE), text: content }
    default:
      return { html: null, text: content }
  }
}

export const FORMAT_LABEL: Record<ContentFormat, string> = {
  plain: '纯文本',
  markdown: 'Markdown',
  html: '富文本',
}

/** 未知格式一律按纯文本展示文案，与渲染的降级策略保持一致 */
export function formatLabel(v?: string): string {
  return isContentFormat(v) ? FORMAT_LABEL[v] : FORMAT_LABEL.plain
}
