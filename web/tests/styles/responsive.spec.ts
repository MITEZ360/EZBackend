import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { BP_MOBILE, BP_TABLET } from '@/composables/useViewport'

const STYLE_DIR = join(__dirname, '../../src/styles')
const responsive = readFileSync(join(STYLE_DIR, 'responsive.scss'), 'utf8')
const indexScss = readFileSync(join(STYLE_DIR, 'index.scss'), 'utf8')

/**
 * 响应式断点在 JS（useViewport）与 CSS（responsive.scss）各写一份，
 * 最容易漂移的不变量：两边数字必须一致；入口必须引入响应式层；
 * 窄屏必须压住 Element Plus 的固定列与固定宽度弹窗。
 * 这里不测具体像素审美，只守会让移动端直接崩掉的几条结构约束。
 */
describe('响应式样式约束', () => {
  it('responsive.scss 的断点与 useViewport 常量一致', () => {
    expect(responsive).toContain(`max-width: ${BP_MOBILE - 1}px`)
    expect(responsive).toContain(`max-width: ${BP_TABLET - 1}px`)
  })

  it('样式入口引入响应式层', () => {
    expect(indexScss).toContain("@use './responsive.scss';")
  })

  it('手机断点下弹窗与抽屉不能超出视口', () => {
    const mobileBlock = responsive.slice(responsive.indexOf(`@media (max-width: ${BP_MOBILE - 1}px)`))
    expect(mobileBlock).toMatch(/\.el-dialog:not\(\.is-fullscreen\)\s*\{[^}]*width:\s*calc\(100vw - 20px\)\s*!important/s)
    expect(mobileBlock).toMatch(/\.el-drawer\.rtl,\s*\.el-drawer\.ltr\s*\{[^}]*width:\s*100vw\s*!important/s)
  })

  it('窄屏禁用固定右列，避免操作列遮住中间内容', () => {
    expect(responsive).toMatch(/\.el-table-fixed-column--right\s*\{[^}]*position:\s*static\s*!important/s)
  })
})
