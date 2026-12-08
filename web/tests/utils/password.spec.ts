import { describe, expect, it } from 'vitest'
import {
  PASSWORD_PATTERN,
  confirmFieldRules,
  isStrongPassword,
  passwordFieldRules,
  type PasswordMessages,
} from '@/utils/password'

const MSG: PasswordMessages = {
  required: 'required!',
  weak: 'weak!',
  confirmRequired: 'confirm-required!',
  confirmMismatch: 'mismatch!',
}

/** 取确认字段的 validator，单测直接调用它（不必挂载表单） */
function confirmValidator(read: () => string) {
  const rules = confirmFieldRules('confirm', read, MSG)
  const list = rules.confirm as { validator: Function }[]
  return list[1].validator as (
    rule: unknown,
    value: string,
    cb: (err?: Error) => void,
  ) => void
}

describe('口令强度：与后端 security.password_strength=2 对齐', () => {
  it('接受：大小写 + 数字，长度 8~64', () => {
    for (const ok of ['Abcd1234', 'Zz9testpw8', 'A1' + 'a'.repeat(62)]) {
      expect(isStrongPassword(ok)).toBe(true)
    }
  })

  it('拒绝：缺任一字符类别、太短、太长、含换行', () => {
    const bad = [
      'abcd1234', // 无大写
      'ABCD1234', // 无小写
      'Abcdefgh', // 无数字
      'Abc123', // 太短
      'A1' + 'a'.repeat(63), // 65 位
      'Abcd123\n', // 句点不匹配换行
      '',
    ]
    for (const v of bad) expect(isStrongPassword(v)).toBe(false)
  })

  it('长度上限是真的上限：65 位即使字符类别齐全也不收', () => {
    expect(PASSWORD_PATTERN.test('Abcd1234' + 'x'.repeat(56))).toBe(true) // 64 位
    expect(PASSWORD_PATTERN.test('Abcd1234' + 'x'.repeat(57))).toBe(false) // 65 位
  })
})

describe('passwordFieldRules：字段名可换，规则不变', () => {
  it('按传入的字段名生成规则（新增用户用 password，重置用 password）', () => {
    const rules = passwordFieldRules(MSG, 'password')
    const list = rules.password as { required?: boolean; pattern?: RegExp; message: string }[]
    expect(list[0]).toMatchObject({ required: true, message: MSG.required })
    expect(list[1].pattern).toBe(PASSWORD_PATTERN)
    expect(list[1].message).toBe(MSG.weak)
  })
})

describe('confirmFieldRules：一致性只能跨字段判断', () => {
  it('空值先报「请再次输入」而不是「不一致」', () => {
    const errors: string[] = []
    confirmValidator(() => 'Abcd1234')(undefined, '', (e) => e && errors.push(e.message))
    expect(errors).toEqual([MSG.confirmRequired])
  })

  it('与当前口令不同则报不一致', () => {
    const errors: string[] = []
    confirmValidator(() => 'Abcd1234')(undefined, 'Abcd12345', (e) => e && errors.push(e.message))
    expect(errors).toEqual([MSG.confirmMismatch])
  })

  it('相同时不报错', () => {
    const errors: string[] = []
    confirmValidator(() => 'Abcd1234')(undefined, 'Abcd1234', (e) => e && errors.push(e.message))
    expect(errors).toEqual([])
  })

  it('读的是取值函数而不是快照：改了原口令，确认字段的结论要跟着变', () => {
    // 这一条正是「先填确认再回头改密码」会踩的坑
    let current = 'Abcd1234'
    const validate = confirmValidator(() => current)
    const first: string[] = []
    validate(undefined, 'Abcd1234', (e) => e && first.push(e.message))
    expect(first).toEqual([])

    current = 'Zz9testpw8'
    const second: string[] = []
    validate(undefined, 'Abcd1234', (e) => e && second.push(e.message))
    expect(second).toEqual([MSG.confirmMismatch])
  })
})
