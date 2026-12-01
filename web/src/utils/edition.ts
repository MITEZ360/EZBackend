/**
 * 发行版标识：构建时由 VITE_EDITION 注入。
 *
 * - `base`   ：后台管理基础能力（make dist-base）
 * - `gov`    ：Base + 服务治理三件套（make dist-gov）
 * - `content`：Base + 内容资讯（数据推送与查询，make dist-content）
 * - 未注入 / `default`：完整版，可选模块全在
 *
 * 各发行版的模块清单由 Makefile 里的 *MODULES 决定，后端在编译期裁剪，
 * 前端把未列模块替换成空模块——两边用同一份清单，不会出现
 * "页面在、接口 404" 的错位。
 */
const EDITION = import.meta.env.VITE_EDITION ?? 'default'

/** 治理面发行版：Base + 注册发现 + 动态路由 + 配置中心。 */
export const IS_GOV = EDITION === 'gov'

/** 内容资讯发行版：Base + 资讯写入与查询 + 开放密钥。 */
export const IS_CONTENT = EDITION === 'content'

/**
 * 精简版：不含会员与注册入口。
 *
 * 只有这两个能力需要在这里判断——会员徽章要查会员表、注册入口要探 cnauth，
 * 模块被裁掉后前端继续请求只会拿到 404。其余模块（资讯、开放密钥、
 * 服务治理）都是自包含的，菜单跟着模块清单走，不需要额外开关。
 */
export const IS_BASE = EDITION === 'base' || IS_GOV || IS_CONTENT
