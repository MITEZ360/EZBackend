import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '@/i18n'

/**
 * 页面级测试共用挂载：真实 i18n + Element Plus + 全新 pinia，挂载后等首屏请求落定。
 * （文件名不以 .spec.ts 结尾，不会被 vitest 当成用例文件。）
 */
export async function mountPage(component: unknown): Promise<VueWrapper> {
  setActivePinia(createPinia())
  const w = mount(component as never, {
    global: {
      plugins: [i18n, ElementPlus],
      // 页面里的 v-perm 指令在测试中不需要鉴权语义，给个空实现避免告警
      directives: { perm: { mounted() {}, updated() {} } },
    },
    attachTo: document.body,
  })
  await flushPromises()
  return w
}

/** 取某个 mock 最后一次调用的首个参数（即请求查询对象）。 */
export function lastParam(fn: { mock: { calls: unknown[][] } }): Record<string, unknown> {
  const calls = fn.mock.calls
  if (calls.length === 0) throw new Error('mock 尚未被调用')
  return calls[calls.length - 1][0] as Record<string, unknown>
}
