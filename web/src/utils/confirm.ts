import { ElMessageBox } from 'element-plus'
import { translate } from '@/i18n'

export interface DangerConfirmOptions {
  /** 弹窗标题，已翻译 */
  title: string
  /** 风险说明，已翻译 */
  message: string
  /** 需要手动输入的确认词，默认 yes；不区分大小写、忽略首尾空白 */
  phrase?: string
  /** 确认按钮文案，已翻译；默认「确定」 */
  confirmButtonText?: string
  /** 取消按钮文案，已翻译；默认「取消」 */
  cancelButtonText?: string
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

/**
 * 高危操作二次确认：除了风险说明，还要求手动输入确认词才放行。
 *
 * 单纯的「确定/取消」弹窗在连续点击或惯性回车下很容易误触，而回滚数据库版本、
 * 重启服务、恢复备份、清空缓存这类操作不可撤销或会中断线上请求，因此要求用户
 * 把确认词完整敲一遍。用户取消或输入不匹配时返回 false。
 */
export async function confirmDanger(options: DangerConfirmOptions): Promise<boolean> {
  const phrase = options.phrase ?? 'yes'
  const hint = translate('请输入 {phrase} 确认。', { phrase })
  try {
    await ElMessageBox.prompt(`${options.message} ${hint}`, options.title, {
      type: 'error',
      confirmButtonText: options.confirmButtonText ?? translate('确定'),
      cancelButtonText: options.cancelButtonText ?? translate('取消'),
      inputPlaceholder: phrase,
      inputPattern: new RegExp(`^\\s*${escapeRegExp(phrase)}\\s*$`, 'i'),
      inputErrorMessage: translate('确认词不匹配，请输入 {phrase}', { phrase }),
    })
    return true
  } catch {
    return false
  }
}
