import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage } from './_mount'

const mocks = vi.hoisted(() => ({
  profile: vi.fn(),
  updateProfile: vi.fn(),
  uploadAvatar: vi.fn(),
}))

vi.mock('@/api/auth', () => ({
  authApi: {
    profile: mocks.profile,
    updateProfile: mocks.updateProfile,
    uploadAvatar: mocks.uploadAvatar,
    updatePreferences: vi.fn(),
    changePassword: vi.fn(),
  },
  oauthApi: {
    providers: vi.fn().mockResolvedValue({ providers: [] }),
    bindings: vi.fn().mockResolvedValue([]),
    bind: vi.fn(),
    unbind: vi.fn(),
  },
  totpApi: {
    setup: vi.fn(),
    enable: vi.fn(),
    disable: vi.fn(),
    regenerate: vi.fn(),
  },
}))

vi.mock('@/api/membership', () => ({
  membershipApi: { me: vi.fn().mockResolvedValue({ levels: [] }) },
}))

vi.mock('@/utils/modules', () => ({ hasModule: () => false }))

import ProfilePage from '@/pages/profile/index.vue'

function profileResult(editable: Record<string, boolean> = {}) {
  return {
    user: {
      id: 'u1',
      username: 'alice',
      nickname: 'Alice',
      realName: '爱丽丝',
      email: 'alice@example.com',
      phone: '13800001111',
      gender: 0,
      isSuper: false,
      roles: [],
      perms: [],
    },
    menus: [],
    editable: {
      avatar: true,
      nickname: true,
      realName: false,
      email: false,
      phone: false,
      gender: false,
      ...editable,
    },
  }
}

describe('个人中心资料编辑', () => {
  beforeEach(() => {
    mocks.profile.mockReset()
    mocks.updateProfile.mockReset()
    mocks.uploadAvatar.mockReset()
    mocks.profile.mockResolvedValue(profileResult())
    mocks.updateProfile.mockResolvedValue(undefined)
    mocks.uploadAvatar.mockResolvedValue({ url: '/uploads/avatars/u1/a.png' })
  })

  it('只提交被允许且真正改动的字段', async () => {
    const w = await mountPage(ProfilePage)
    expect(w.text()).toContain('Basic information')
    // 未开放的字段仍展示但禁用；开放字段可编辑。
    const items = w.findAll('.profile-form .el-form-item')
    expect(items.length).toBe(5)
    expect(items[0].find('input').attributes('disabled')).toBeUndefined()
    expect(items[1].find('input').attributes('disabled')).toBeDefined()

    w.vm.profileForm.nickname = 'Alice New'
    await w.vm.saveProfile()
    await flushPromises()
    expect(mocks.updateProfile).toHaveBeenCalledWith({ nickname: 'Alice New' })
    w.unmount()
  })

  it('所有资料项都关闭时不展示编辑卡片', async () => {
    mocks.profile.mockResolvedValue(
      profileResult({
        avatar: false,
        nickname: false,
        realName: false,
        email: false,
        phone: false,
        gender: false,
      }),
    )
    const w = await mountPage(ProfilePage)
    expect(w.text()).not.toContain('Basic information')
    w.unmount()
  })
})
