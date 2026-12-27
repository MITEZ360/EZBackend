import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { describe, expect, it } from 'vitest'

const SRC_ROOT = join(__dirname, '../../src')

function collectVueFiles(dir: string): string[] {
  const out: string[] = []
  for (const name of readdirSync(dir)) {
    const full = join(dir, name)
    if (statSync(full).isDirectory()) {
      out.push(...collectVueFiles(full))
    } else if (name.endsWith('.vue')) {
      out.push(full)
    }
  }
  return out
}

describe('表格操作列间距约束', () => {
  it('混用 el-button 与 dropdown/tooltip/popconfirm 的操作列必须包在 .row-actions 内', () => {
    const violations: string[] = []
    const colRe = /<el-table-column\b([^>]*)>([\s\S]*?)<\/el-table-column>/g

    for (const file of collectVueFiles(SRC_ROOT)) {
      const content = readFileSync(file, 'utf8')
      let match: RegExpExecArray | null
      while ((match = colRe.exec(content)) !== null) {
        const attrs = match[1]
        const body = match[2]
        if (!body.includes('<el-button')) continue
        const hasWrapper =
          body.includes('<el-dropdown') ||
          body.includes('<el-popconfirm') ||
          (attrs.includes('fixed="right"') && body.includes('<el-tooltip'))
        if (hasWrapper && !body.includes('class="row-actions"')) {
          const line = content.slice(0, match.index).split('\n').length
          violations.push(`${relative(SRC_ROOT, file)}:${line}`)
        }
      }
    }

    expect(violations).toEqual([])
  })

  it('固定右侧操作列必须有表头且内容左对齐', () => {
    const violations: string[] = []
    const colTagRe = /<el-table-column\b([^>]*)>/g

    for (const file of collectVueFiles(SRC_ROOT)) {
      const content = readFileSync(file, 'utf8')
      let match: RegExpExecArray | null
      while ((match = colTagRe.exec(content)) !== null) {
        const attrs = match[1]
        if (!attrs.includes('fixed="right"')) continue
        const line = content.slice(0, match.index).split('\n').length
        const labelMatch = attrs.match(/(?::)?label="([^"]*)"/)
        if (!labelMatch || !labelMatch[1].trim()) {
          violations.push(`${relative(SRC_ROOT, file)}:${line} 缺少表头`)
        }
        const alignMatch = attrs.match(/align="([^"]*)"/)
        if (alignMatch && alignMatch[1] !== 'left') {
          violations.push(`${relative(SRC_ROOT, file)}:${line} align=${alignMatch[1]}`)
        }
      }
    }

    expect(violations).toEqual([])
  })
})
