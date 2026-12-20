import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { useEnvironmentStore } from '@/stores/environment'
import { applyDocumentTitle } from '@/router'

// 浏览器标题与登录页/侧栏品牌名都以配置中心基础信息的 app.name（站点名）为准；
// 公开环境接口未返回站点名前，回退到内置标题，不能让标签页空着。
describe('applyDocumentTitle', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    setLocale('zh-CN')
    document.title = ''
  })

  it('未取到站点名时回退到内置标题', () => {
    applyDocumentTitle('登录')
    expect(document.title).toBe('登录 · Tenon 管理控制台')
    applyDocumentTitle()
    expect(document.title).toBe('Tenon 管理控制台')
  })

  it('取到站点名后，页面标题与无页面标题的后缀都改成站点名', () => {
    const env = useEnvironmentStore()
    env.current = {
      name: '本环境',
      env: 'dev',
      color: '',
      siteName: '我的业务平台',
      icon: '',
      version: '1.0.0',
    }
    applyDocumentTitle('工作台')
    expect(document.title).toBe('工作台 · 我的业务平台')
    applyDocumentTitle()
    expect(document.title).toBe('我的业务平台')
  })
})
