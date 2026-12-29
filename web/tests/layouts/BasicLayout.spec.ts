import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n } from '@/i18n'
import BasicLayout from '@/layouts/BasicLayout.vue'

const viewport = vi.hoisted(() => ({ isMobile: null as any, isTablet: null as any }))

vi.mock('@/composables/useViewport', async () => {
  const { ref } = await import('vue')
  viewport.isMobile = ref(false)
  viewport.isTablet = ref(false)
  return {
    useViewport: () => ({
      isMobile: viewport.isMobile,
      isTablet: viewport.isTablet,
      isDesktop: ref(true),
      kind: ref('desktop'),
    }),
  }
})

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    user: { locale: 'zh-CN' },
    menus: [],
    displayName: '管理员',
    initial: '管',
    isSuper: true,
    logout: vi.fn(),
    savePreferences: vi.fn(),
  }),
}))

vi.mock('@/stores/environment', () => ({
  useEnvironmentStore: () => ({
    siteName: 'Keel',
    siteIcon: '',
    color: '',
    label: '开发环境',
    list: [],
    switchable: [],
    loadCurrent: vi.fn(),
    loadList: vi.fn(),
    jumpTo: vi.fn(),
  }),
}))

vi.mock('@/api/membership', () => ({ membershipApi: { me: vi.fn().mockRejectedValue(new Error('skip')) } }))
vi.mock('@/utils/modules', () => ({ hasModule: () => false }))

const Stub = { template: '<div />' }

async function mountLayout() {
  setActivePinia(createPinia())
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: Stub },
      { path: '/profile', component: Stub },
      { path: '/dashboard', component: Stub },
    ],
  })
  await router.push('/dashboard')
  await router.isReady()
  const wrapper = mount(BasicLayout, {
    global: {
      plugins: [i18n, ElementPlus, router],
      stubs: { MessageBell: true, ThemeDrawer: true },
      directives: { perm: {} },
    },
    attachTo: document.body,
  })
  await flushPromises()
  return { wrapper, router }
}

describe('BasicLayout 响应式侧栏', () => {
  beforeEach(() => {
    viewport.isMobile.value = false
    viewport.isTablet.value = false
    localStorage.clear()
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('手机：点顶栏菜单打开抽屉，点遮罩/按 Esc/切路由都会关闭', async () => {
    viewport.isMobile.value = true
    const { wrapper, router } = await mountLayout()
    const side = wrapper.find('.side')
    expect(side.classes()).not.toContain('open')
    expect(wrapper.find('.side-mask').exists()).toBe(false)

    await wrapper.find('.top .icon-btn').trigger('click')
    expect(side.classes()).toContain('open')
    expect(wrapper.find('.side-mask').exists()).toBe(true)

    await wrapper.find('.side-mask').trigger('click')
    expect(side.classes()).not.toContain('open')

    await wrapper.find('.top .icon-btn').trigger('click')
    expect(side.classes()).toContain('open')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await wrapper.vm.$nextTick()
    expect(side.classes()).not.toContain('open')

    await wrapper.find('.top .icon-btn').trigger('click')
    await router.push('/profile')
    await wrapper.vm.$nextTick()
    expect(side.classes()).not.toContain('open')
    wrapper.unmount()
  })

  it('平板：默认折叠为图标栏，点击按钮可展开/收起，不写桌面折叠偏好', async () => {
    viewport.isTablet.value = true
    const { wrapper } = await mountLayout()
    const side = wrapper.find('.side')
    expect(side.classes()).toContain('mini')

    await wrapper.find('.top .icon-btn').trigger('click')
    expect(side.classes()).not.toContain('mini')

    await wrapper.find('.top .icon-btn').trigger('click')
    expect(side.classes()).toContain('mini')
    expect(localStorage.getItem('tenon.side.mini')).toBeNull()
    wrapper.unmount()
  })

  it('桌面：沿用本地折叠偏好并写回', async () => {
    localStorage.setItem('tenon.side.mini', '1')
    const { wrapper } = await mountLayout()
    const side = wrapper.find('.side')
    expect(side.classes()).toContain('mini')

    await wrapper.find('.top .icon-btn').trigger('click')
    expect(side.classes()).not.toContain('mini')
    expect(localStorage.getItem('tenon.side.mini')).toBe('0')
    wrapper.unmount()
  })
})
