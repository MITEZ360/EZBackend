import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  publicConfig: vi.fn(),
  sendEmailCode: vi.fn(),
  sendCode: vi.fn(),
  register: vi.fn(),
  replace: vi.fn(),
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({ replace: mocks.replace, push: mocks.replace }),
}))

vi.mock('@/api/cnauth', () => ({
  cnApi: {
    publicConfig: mocks.publicConfig,
    sendEmailCode: mocks.sendEmailCode,
    sendCode: mocks.sendCode,
    register: mocks.register,
  },
}))

import RegisterPage from '@/modules/cnauth/pages/index.vue'

describe('用户注册页', () => {
  beforeEach(() => {
    mocks.publicConfig.mockReset()
    mocks.sendEmailCode.mockReset()
    mocks.sendCode.mockReset()
    mocks.register.mockReset()
    mocks.replace.mockReset()
    mocks.publicConfig.mockResolvedValue({
      registerEnabled: true,
      emailRegisterEnabled: true,
      smsLoginEnabled: false,
    })
    mocks.sendEmailCode.mockResolvedValue(undefined)
  })

  it('开放邮箱注册时展示邮箱表单并调用邮箱验证码接口', async () => {
    const w = await mountPage(RegisterPage)
    expect(w.text()).toContain('Email code')
    expect(w.text()).not.toContain('SMS code')
    w.vm.form.email = 'alice@example.com'
    await w.vm.sendCode()
    await flushPromises()
    expect(mocks.sendEmailCode).toHaveBeenCalledWith({ email: 'alice@example.com', scene: 'register' })
    w.unmount()
  })

  it('未开放注册时跳回登录页', async () => {
    mocks.publicConfig.mockResolvedValue({
      registerEnabled: false,
      emailRegisterEnabled: false,
      smsLoginEnabled: false,
    })
    const w = await mountPage(RegisterPage)
    expect(mocks.replace).toHaveBeenCalledWith('/login')
    w.unmount()
  })
})
