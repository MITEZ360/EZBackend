import { api } from './client'

/* ------------------------------------------------------------ 公开配置 */
/** 登录页与全局静态配置：匿名可读，外观默认值也走这条 */
export const publicConfigApi = {
  all: () => api.get<Record<string, string>>('/public/configs', undefined, { silent: true }),
}

/* -------------------------------------------------------- 运行期模块清单 */
/**
 * 本进程实际启用的模块：匿名可读，前端挂载前取一次。
 * Product 为空表示全量产物；Modules 已含常驻模块与依赖补齐。
 */
export const publicModulesApi = {
  list: () =>
    api.get<{ product: string; modules: string[] }>('/public/modules', undefined, {
      silent: true,
    }),
}

/* -------------------------------------------------------- 系统默认外观 */
/**
 * 系统默认外观：管理员统一配置，用户可各自覆盖。
 * 未配置时 theme 为空串，前端回落到环境色/出厂色。
 */
export const themeApi = {
  get: () => api.get<{ theme: string }>('/theme/default'),
  save: (theme: string) => api.put<{ theme: string }>('/theme/default', { theme }),
  reset: () => api.del<void>('/theme/default'),
}
