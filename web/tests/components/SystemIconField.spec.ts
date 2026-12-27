import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n, setLocale } from '@/i18n'
import SystemIconField from '@/components/SystemIconField.vue'

const mocks = vi.hoisted(() => ({ upload: vi.fn() }))
vi.mock('@/api/file', () => ({ fileApi: { upload: mocks.upload } }))

async function mountField(props: Record<string, unknown> = {}) {
  const w = mount(SystemIconField, {
    props: { modelValue: '', fallback: '消息平台', ...props },
    global: { plugins: [i18n, ElementPlus] },
    attachTo: document.body,
  })
  await flushPromises()
  return w
}

describe('SystemIconField', () => {
  beforeEach(() => {
    setLocale('zh-CN')
    mocks.upload.mockReset()
    document.body.innerHTML = ''
  })

  it('空图标展示名称首字；输入地址时向上抛出 update:modelValue', async () => {
    const w = await mountField()
    expect(w.find('.initial').text()).toBe('消')
    await w.find('.el-input__inner').setValue('https://cdn.example.com/icon.png')
    expect(w.emitted('update:modelValue')?.at(-1)).toEqual(['https://cdn.example.com/icon.png'])
    w.unmount()
  })

  it('有图标时展示预览图，点击移除清空地址', async () => {
    const w = await mountField({ modelValue: '/uploads/brand/icon.png' })
    expect(w.find('.preview img').attributes('src')).toBe('/uploads/brand/icon.png')
    const clearBtn = w.findAll('button').find((b) => b.text().includes('移除'))
    expect(clearBtn).toBeTruthy()
    await clearBtn!.trigger('click')
    expect(w.emitted('update:modelValue')?.at(-1)).toEqual([''])
    w.unmount()
  })

  it('禁用时上传与输入都不可操作', async () => {
    const w = await mountField({ modelValue: '', disabled: true })
    expect(w.find('.el-input__inner').attributes('disabled')).toBeDefined()
    expect(w.find('.el-upload input[type="file"]').attributes('disabled')).toBeDefined()
    w.unmount()
  })
})
