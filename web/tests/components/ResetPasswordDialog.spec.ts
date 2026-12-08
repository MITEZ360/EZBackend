import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n, setLocale } from '@/i18n'
import ResetPasswordDialog from '@/modules/user/components/ResetPasswordDialog.vue'

// 只挡住接口层：组件里「点了按钮到底有没有发请求」正是要验的东西，
// 不能连 userApi 一起 stub 掉，否则测的是 stub 自己。
const mocks = vi.hoisted(() => ({ resetPassword: vi.fn() }))
vi.mock('@/api/user', () => ({ userApi: { resetPassword: mocks.resetPassword } }))

const TARGET = { id: 'u_1', nickname: '张三' }

/** 弹窗是 append-to-body（teleport 到 body），只能从 document 上找元素 */
function q(selector: string): DOMWrapper<Element> {
  const el = document.querySelector(selector)
  if (!el) throw new Error(`弹窗里找不到元素：${selector}`)
  return new DOMWrapper(el)
}

async function mountDialog(modelValue = true) {
  const wrapper = mount(ResetPasswordDialog, {
    props: { modelValue, target: TARGET },
    global: { plugins: [i18n, ElementPlus] },
    attachTo: document.body,
  })
  await flushPromises()
  return wrapper
}

async function fill(password: string, confirm: string) {
  await q('[data-test="pwd-new"]').setValue(password)
  await q('[data-test="pwd-confirm"]').setValue(confirm)
  await flushPromises()
}

async function clickSubmit() {
  await q('[data-test="pwd-submit"]').trigger('click')
  await flushPromises()
}

/** el-form 的校验是异步的（async-validator），失败提示要多等一轮 */
async function flushValidation() {
  await flushPromises()
  await new Promise((r) => setTimeout(r, 0))
  await flushPromises()
}

beforeEach(() => {
  // 断言里出现中文提示，先把界面语言钉死（el-input 会把 data-test 透传到内层 input，
  // 所以选择器直接打到带属性的元素上）
  setLocale('zh-CN')
  mocks.resetPassword.mockReset()
  mocks.resetPassword.mockResolvedValue(undefined)
  document.body.innerHTML = ''
})

describe('重置密码弹窗：确认键必须真的发请求', () => {
  it('两遍一致且合规 -> 调接口一次，参数是被重置的用户与新口令', async () => {
    const wrapper = await mountDialog()
    await fill('Zz9testpw8', 'Zz9testpw8')
    await clickSubmit()
    await flushValidation()

    expect(mocks.resetPassword).toHaveBeenCalledTimes(1)
    expect(mocks.resetPassword).toHaveBeenCalledWith('u_1', 'Zz9testpw8')
    // 成功后关窗并通知调用方
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([false])
    expect(wrapper.emitted('done')).toHaveLength(1)
  })

  it('两次不一致 -> 不发请求，并在确认字段上报错', async () => {
    await mountDialog()
    await fill('Zz9testpw8', 'Zz9testpw9')
    await clickSubmit()
    await flushValidation()

    expect(mocks.resetPassword).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('两次输入的密码不一致')
  })

  it('弱口令 -> 不发请求，提示强度要求', async () => {
    await mountDialog()
    await fill('abcd1234', 'abcd1234')
    await clickSubmit()
    await flushValidation()

    expect(mocks.resetPassword).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('8-64 位')
  })

  it('空表单点确认 -> 不发请求，且有可见提示（不能静默没反应）', async () => {
    await mountDialog()
    await clickSubmit()
    await flushValidation()

    expect(mocks.resetPassword).not.toHaveBeenCalled()
    // 浏览器里 el-form 会同时把两个字段标红；单测环境只断言「确实给了反馈」，
    // 具体是红字还是提示语属于展示层，不锁死。
    expect(document.body.textContent).toContain('8-64 位')
  })
})

describe('失败路径：弹窗要留着，口令不能丢', () => {
  it('接口拒绝 -> 不关窗、不清空输入、按钮恢复可点', async () => {
    mocks.resetPassword.mockRejectedValueOnce(new Error('weak password'))
    const wrapper = await mountDialog()
    await fill('Zz9testpw8', 'Zz9testpw8')
    await clickSubmit()
    await flushValidation()

    expect(mocks.resetPassword).toHaveBeenCalledTimes(1)
    // 没有关窗（只允许出现「取消」这种主动关闭）
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('done')).toBeUndefined()
    expect((q('[data-test="pwd-new"]').element as HTMLInputElement).value).toBe('Zz9testpw8')
    expect(q('[data-test="pwd-submit"]').classes()).not.toContain('is-loading')
  })

  it('失败后原地改好再提交 -> 能成功（不用重开弹窗重输两遍）', async () => {
    mocks.resetPassword.mockRejectedValueOnce(new Error('weak'))
    const wrapper = await mountDialog()
    await fill('Zz9testpw8', 'Zz9testpw8')
    await clickSubmit()
    await flushValidation()

    await clickSubmit()
    await flushValidation()
    expect(mocks.resetPassword).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('done')).toHaveLength(1)
  })

  it('提交中重复点击只发一次请求', async () => {
    let release: () => void = () => {}
    mocks.resetPassword.mockImplementationOnce(
      () => new Promise<void>((resolve) => (release = resolve)),
    )
    await mountDialog()
    await fill('Zz9testpw8', 'Zz9testpw8')

    await clickSubmit()
    await clickSubmit()
    await clickSubmit()
    expect(mocks.resetPassword).toHaveBeenCalledTimes(1)

    release()
    await flushPromises()
  })
})

describe('表单状态', () => {
  it('重新打开时清空上一次的输入', async () => {
    const wrapper = await mountDialog()
    await fill('Zz9testpw8', 'Zz9testpw8')

    await wrapper.setProps({ modelValue: false })
    await flushPromises()
    await wrapper.setProps({ modelValue: true })
    await flushPromises()

    expect((q('[data-test="pwd-new"]').element as HTMLInputElement).value).toBe('')
    expect((q('[data-test="pwd-confirm"]').element as HTMLInputElement).value).toBe('')
  })

  it('提示里带上被重置的用户名，避免点错人', async () => {
    await mountDialog()
    expect(document.body.textContent).toContain('张三')
  })

  it('没选中用户时点确认不发请求', async () => {
    const wrapper = await mountDialog()
    await wrapper.setProps({ target: null })
    await fill('Zz9testpw8', 'Zz9testpw8')
    await clickSubmit()
    await flushValidation()

    expect(mocks.resetPassword).not.toHaveBeenCalled()
  })
})
