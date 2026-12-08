/**
 * 口令规则：一处定义，多处复用。
 *
 * 新增用户（初始密码）与重置密码（新密码）用的是同一条策略，以前在页面里
 * 各写一份正则 —— 改后端策略时漏改一处就会出现「这边放行、那边拦下」。
 * 这里只放「什么是合规口令」和「两遍为什么必须一致」，文案由调用方传入，
 * 免得工具层反向依赖 i18n。
 */
import type { FormRules } from 'element-plus'

/** 与后端默认策略（security.password_strength=2）对齐：8-64 位，含大小写与数字 */
export const PASSWORD_PATTERN = /^(?=.*[a-z])(?=.*[A-Z])(?=.*\d).{8,64}$/

export function isStrongPassword(value: string): boolean {
  return PASSWORD_PATTERN.test(value)
}

export interface PasswordMessages {
  /** 新密码为空 */
  required: string
  /** 不符合强度规则 */
  weak: string
  /** 确认框为空 */
  confirmRequired: string
  /** 两次不一致 */
  confirmMismatch: string
}

/** 口令字段本身的规则：必填 + 强度 */
export function passwordFieldRules(msg: PasswordMessages, field = 'password'): FormRules {
  return {
    [field]: [
      { required: true, message: msg.required, trigger: 'blur' },
      { pattern: PASSWORD_PATTERN, message: msg.weak, trigger: 'blur' },
    ],
  }
}

/**
 * 确认字段的规则。
 *
 * 一致性只能跨字段判断：`pattern` 拿不到另一个输入框的值，用正则表达
 * 「两次相同」本身就不成立。`read` 是取值函数而不是值，否则规则一旦生成
 * 就固化在打开弹窗那一刻的口令上。
 */
export function confirmFieldRules(
  field: string,
  read: () => string,
  msg: PasswordMessages,
): FormRules {
  return {
    [field]: [
      { required: true, message: msg.confirmRequired, trigger: 'blur' },
      {
        validator: (_rule, value: string, callback: (error?: Error) => void) => {
          if (!value) return callback(new Error(msg.confirmRequired))
          if (value !== read()) return callback(new Error(msg.confirmMismatch))
          callback()
        },
        trigger: 'blur',
      },
    ],
  }
}
