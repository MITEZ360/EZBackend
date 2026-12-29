# 前端模块约定

前端页面按业务模块自包含，与后端 `internal/modules/<name>` 一一对应。
新增、删除、裁剪模块都只动模块目录，不改中心路由表。

## 1. 目录布局

```
web/src/modules/<name>/
  index.ts            模块入口（必须）
  pages/              页面组件（必须，除非模块只有公开页面）
    index.vue         主页面
    <sub>.vue         次要页面（同一模块的多个页面）
    <sub>/            页面带局部组件时用同名目录
      index.vue
      converter.ts
  api.ts              仅该模块使用的接口封装（可选）
  i18n.ts             仅该模块使用的英文词条（可选）
```

`<name>` 必须与后端 `modulekit.Spec.Name` 完全一致。
不一致的后果：按产品裁剪时前端裁错页面，菜单点进去 404。

后端模块名以 `make modules` 为准，不要凭目录名猜。
例如 `internal/modules/system/` 里注册的是 `dict`、`config`、`notice` 与 `environment`
四个模块，前端对应 `modules/dict/`、`modules/config/`、`modules/notice/`、
`modules/environment/`，没有 `modules/system/`。

## 2. 模块入口

`index.ts` 默认导出一个 `WebModule`：

```ts
import { defineWebModule } from '../types'

export default defineWebModule({
  name: 'news',
  routes: [
    {
      path: 'content/news',           // 相对 BasicLayout，不带前导斜杠
      name: 'content-news',           // 全局唯一
      component: () => import('./pages/index.vue'),
      meta: { title: '资讯列表' },     // 中文原文即翻译 key
    },
  ],
})
```

字段说明：

| 字段 | 必填 | 用途 |
| --- | --- | --- |
| `name` | 是 | 与后端模块名一致，裁剪依据 |
| `backendDeps` | 否 | 页面会调用**其它**模块的接口，缺了就不完整。构建期强校验 |
| `optionalBackendDeps` | 否 | 同上，但缺了能降级。页面必须用 `hasModule()` 守卫 |
| `routes` | 否 | 挂在 `BasicLayout` 下的页面，`path` 不带前导斜杠 |
| `publicRoutes` | 否 | 布局之外的页面（免登录），`path` 带前导斜杠，`meta.public = true` |
| `i18n` | 否 | 该模块的英文词条，中文包以原文为 key，不必登记中文侧 |

`meta.title` 必须是**中文原文**：它同时是页面标题的翻译 key，英文由 `i18n` 提供。

### backendDeps 与 optionalBackendDeps 的区别

模块能被裁掉，页面却能调用任意后端接口——这是"页面在、接口 404"的唯一来源。

- **`backendDeps`**：页面缺了它就有功能不可用（选不了部门、打不开角色树）。
  装配时若清单里没有这个模块，`make web` 直接失败。
- **`optionalBackendDeps`**：页面只是"有则增强"。必须配 `hasModule('xxx')`
  守卫，缺失时隐藏入口或不发请求。

两者都不写，而页面又 import 了别的模块接口，校验同样失败——宁可逼着做一次
判断，也不要让残缺的组合悄悄出厂。

```ts
// 硬依赖：消息发送要选接收人与角色
export default defineWebModule({
  name: 'message',
  backendDeps: ['role', 'user'],
  // ...
})

// 软依赖：配置中心能给集群下发重启，没有集群模块就只提示不询问
export default defineWebModule({
  name: 'configcenter',
  optionalBackendDeps: ['cluster'],
  // ...
})
```

## 3. 装配与裁剪

```
web/src/modules/*/index.ts
        │ import.meta.glob（自动发现，按 name 排序保证顺序稳定）
        ▼
web/src/modules/registry.ts  ──▶  router（MODULE_ROUTES / MODULE_PUBLIC_ROUTES）
                             ──▶  i18n（MODULE_I18N 合并进英文包）
```

裁剪由 `VITE_MODULES` 驱动，取值来自后端：

```bash
make dist-base
  └─ scripts/build_product.py            # fcntl 文件锁：所有产品共用 web/dist，必须串行
       └─ make web PRODUCT=tenon-base
            ├─ FRONT_MODULES := go run ./cmd/tenon-base -print-modules
            └─ VITE_MODULES="$FRONT_MODULES" VITE_PRODUCT=tenon-base pnpm build
```

`-print-modules` 输出的是**该产品注册的全部模块**——因为清单就是编译进二进制的
那份导入，前端拿到的名单与后端物理上同一个来源，不可能出现"后端有菜单、前端没页面"。

裁剪在后端不可见的地方发生：`web/plugins/module-filter.ts` 在 `load` 阶段
把未启用模块的 `index.ts` 替换成空模块，其内部的动态 `import()` 不再展开，
对应页面 chunk 不进入 `dist`。这不是运行期开关，产物里真的没有这些文件。

同一插件在 `generateBundle` 阶段把 `{product, modules}` 写成 `dist/modules.json`。
`web/embed.go` 会把它和页面一起嵌进二进制，后端启动时由
`internal/bootstrap/webcheck.go` 与 `modulekit.Names()` 比对：

| 情况 | 结果 |
| --- | --- |
| 产品名不一致（A 产品嵌了 B 产品的页面） | 拒绝启动 |
| 模块集合不一致（全量前端嵌进精简二进制） | 拒绝启动 |
| 缺 `modules.json`，`app.env=prod` | 拒绝启动 |
| 缺 `modules.json`，开发环境 | 告警后继续（`pnpm dev` / 旧 dist） |

`make web` 全量构建也会显式注入**默认产品**（`cmd/tenon`）的模块清单，不再用空清单
表示全量：空清单在前端被解释成"什么都在"，一旦这份产物被嵌进精简发行版，就会
悄悄放出所有页面。用默认产品而不是全部可装配模块，是因为 `make run` / `make build`
跑的正是 `cmd/tenon`，两者清单必须相等才能通过启动自检。

**运行期还要再裁一次。** `modules.enabled` / `micro.modules` 可以在已编入的
模块里再关掉一部分。前端在挂载前请求 `GET /api/v1/public/modules`，由后端返回
实际启用集合（已含常驻模块与依赖补齐）；`hasModule()` 以它为准，构建期清单
只在请求失败时作为降级。路由守卫会按"路由名 → 模块名"的映射直接落 404，
避免用户从地址栏进入一个后端没启用的页面。

### 3.1 子路径部署与同域托管

默认构建的 `base` 是 `/`，内嵌控制台直接挂在根路径。后端配置 `server.web_dir` 指向
一个含 `index.html` 的外部目录（默认值 `"web"` 与目录不存在都视为未启用）时：
`/` 托管外部用户端（静态文件 + SPA 回退，`/assets/*` 缺失返回 404），内置控制台挂到
`/admin/`（`/admin` 301 到 `/admin/`，`/admin/assets/*` 长缓存）。

此时构建管理端要带子路径（环境变量会被 `make web` / `make dist-*` 子进程继承）：

```bash
VITE_BASE_PATH=/admin/ make web      # 默认产品：产物 index.html 引用 /admin/assets/...
VITE_BASE_PATH=/admin/ make dist-msg # 或指定发行版，产物与内嵌控制台一起带子路径
```

- `vite.config.ts` 把 `VITE_BASE_PATH` 作为 `base`，路由用
  `createWebHistory(import.meta.env.BASE_URL)`，默认 favicon 等资源同样跟随 base。
- 先 `VITE_BASE_PATH=/admin/ make web` 再 `make build-go` 也适用（复用已有 `web/dist`）。
- 外部用户端自己在 `web_dir` 里带完整 `index.html` 与 `assets/`，与本仓库前端互不依赖；
  同源下可用同一套 `/uploads` 与 `/api`。

相关配置与路由实现见 `docs/config.md` §2 `web_dir`、`internal/router/router.go` 的
`mountAdminSPA` / `serveExternalWeb`。

## 4. 什么该放进模块，什么不该

| 内容 | 位置 | 理由 |
| --- | --- | --- |
| 模块自己的页面 | `modules/<name>/pages/` | 自包含，删模块即删页面 |
| 模块自己的路由 | `modules/<name>/index.ts` | 同上 |
| 只在模块内使用的接口封装 | `modules/<name>/api.ts` | 同上（`flow` 已按此迁入，页面用 `../api` 引用） |
| 模块特有的英文词条 | `modules/<name>/i18n.ts` | 同上 |
| 跨模块共享的接口封装 | `web/src/api/*.ts` | 见下方"已知边界" |
| 通用组件（表格、上传、表单） | `web/src/components/` | 与业务无关 |
| 布局、登录、个人中心、错误页 | `web/src/pages/` | 应用壳，任何发行版都有 |
| 通用词条（确定/取消/共 {n} 条） | `web/src/i18n/locales/` | 全局共享 key 空间 |
| 路由守卫、菜单校验、首页兜底 | `web/src/router/index.ts` | 全局策略，下放会导致每个模块重写一遍 |

**不要**在模块之间互相 import 页面。可以引用共享组件与共享 API。

## 5. 新增一个模块

1. 后端建 `internal/modules/<name>/`，实现 `modulekit.Spec` 并自注册。
2. 前端建 `web/src/modules/<name>/index.ts` 与 `pages/`。
3. 在需要它的产品包里加一行空白导入（不需要就什么都不加）。
4. 分别验证：

```bash
make modules                     # 确认模块名与依赖
make check-dist                  # 依赖闭包是否完整
go run ./cmd/<产品> -config configs/config.yaml
```

不需要改 `router/index.ts`、`i18n/index.ts`、`vite.config.ts`。改了就说明约定没跟上。

## 6. 删除一个模块

```bash
rm -rf internal/modules/<name> web/src/modules/<name>
# 若登记过可选清单，从 internal/distribution/catalog/catalog.go 移除
# 若有共享 API 仍在被别处引用（如 api/membership.ts），一并清理调用点
```

## 7. 已知边界

**共享 API 不随模块裁剪**。`web/src/api/membership.ts`（390 字节）被
`BasicLayout`（会员徽标）、`pages/profile`、`modules/user` 三处引用，
即使 Base 版不含 membership 模块，这个文件仍会打进产物。

处理原则：接口封装本身不含页面与业务逻辑，体积可忽略，调用点由
`hasModule('membership')` 关闭——按模块在不在判断，而不是按"是不是 Base"判断，
后者在 Gov、Content 这类同样是精简版的发行版上会判错。

`hasModule()` 先看运行期 `/api/v1/public/modules`，拿不到时才回退到构建注入的
`VITE_MODULES`。只看构建期清单不够：全量二进制可以用 `modules.enabled` 裁模块，
构建期清单里"有"不代表这台服务器"开着"。
若某天需要彻底消除共享接口文件，得先把这些横切引用改成按模块提供的可选能力，
成本远高于收益。

**模块间 i18n 冲突**。同一句中文只能对应一个英文翻译。若两个模块都要用
「共 {n} 条」，写在全局；若某个模块对同一句话有不同译法，那是文案问题，
应当改写中文而不是争夺同一个 key。

**孤儿 chunk**。删除模块后，如果 `web/dist` 没有重新构建，旧的
`assets/*.js` 仍可能残留。`vite build` 默认 `emptyOutDir`，正常构建不会有。

## 8. 接口文档也要跟着模块走

`scripts/gen_swagger_annotations.py` 不只扫 `internal/router`，还会扫
`internal/modules/*/module.go` 里的 `c.Authed` / `c.Public` / `c.Open` 分组，
把注解写到对应的 handler 函数上方：

- handler 类型按同文件里的 `h := NewXxxHandler(...)` 推断，不写死 `*Handler`
- `c.Open` 的路由落 `/api/open/v1` 且标 `@Tags 开放接口`、`@Security ApiKeyAuth`
- 注解区间带 `KE:SWAGGER-BEGIN/END` 标记，重复执行幂等

所以模块的路由换名、增删接口后跑一次 `make docs`（需 `make swag-install`），
swagger 与真实路由就重新对齐，不需要手写注解。同名方法命中多个 Handler 时
脚本会报「未找到」，按提示手工补，不要靠猜。

## 9. 改完必须跑的校验

```bash
cd web && pnpm typecheck           # 路由与模块契约的类型错误
make check-web-deps                # 六道检查：模块名 / 菜单路径 / 权限点 / 接口依赖
make backend-model                 # 单独导出后端模块结构，是上面第 5、6 道的数据源
make build                         # 全量：前端 + 二进制
make dist-base                     # 裁剪：确认未选模块的页面 chunk 不存在
```

`make check-web-deps` 跑的是 `web/scripts/check-module-deps.mjs`，四道检查：

1. 页面 import 的接口对象必须能在 `API_MODULES` 里查到归属模块（新增接口要登记，
   漏登记即失败，防止悄悄绕过）；
2. 模块 `index.ts` 声明的 `backendDeps` 必须与页面实际用到的完全一致——少了是
   漏声明，多了是过期声明，两者都报错；
3. 设置了 `MODULES` 环境变量时，清单里每个模块的硬依赖必须也在清单内；
4. 每个前端模块的 `name` 必须在后端可装配模块里（`MODULE_NAMES`，由
   `go run ./cmd/modlist -names` 导出）。查不到就是幽灵模块：目录会被
   `module-filter` 永久裁掉，页面写好了、路由永不生效、构建却成功——这类问题
   以前只能靠"为什么这个页面打不开"发现。
5. 后端每个 `Type: model.MenuPage` 的菜单路径，必须被前端某个模块的 `path`
   覆盖（`BACKEND_MODEL`，由 `make backend-model` 生成）。漏了就是点开菜单
   一片空白，而构建完全正常。
6. 前端写死的 `v-perm="'x:y:z'"` 必须是后端声明过的权限点（菜单 `Perm` 或路由
   `.Perm(...)`）。写错一个字母，按钮永远不显示，也不会报任何错。动态拼接的
   `v-perm` 脚本无法判定，会打一条警告指出盲区，不假装校验过了。

`make web` 会把这六道检查串在 `vite build` 之前，`make verify` 也包含它。
反向的"后端有模块、前端没页面"不报错（`auth` 就没有前端模块，登录页属应用壳），
"前端页面不是菜单入口"也不报错（如工作流设计页、自助注册），只打提示。

裁剪是否真的生效，看产物而不是看页面：

```bash
ls web/dist/assets | grep -iE "news|recharge|apikey|cluster|workflow"
```

有输出说明模块过滤没起作用，检查 `VITE_MODULES` 是否传到了 vite 进程。

## 10. 管理端布局与密度

管理端是天天看的界面，横向空间是稀缺资源：一列多余空白，换来的就是正文截断
或横向滚动。规则只有一句——**不拥挤、不浪费**：该收紧的收紧到一处，该撑开的
撑满。

### 10.1 操作列

- 按钮一律 `link`（`text` 会自带 11px 水平内边距，比 link 松一倍）；字号跟随表格，
  需要更小时用 `size="small"`，不要用 `text` 顶。
- 间距只有一处来源：`web/src/styles/element.scss` 里对表格单元格按钮的规则
  （相邻 8px、水平内边距归零）与 `.row-actions` 容器（flex + `gap: 8px`）。
  页面里再写 `margin-left` / `padding` 就是第二处配置，必然对不齐。
- 挂 `el-tooltip` 的禁用按钮必须包一层 `span`（组件只认单元素触发器），此时
  `.el-button + .el-button` 断链、同一列出现两套间距，所以整列外面套
  `<div class="row-actions">`。

### 10.2 列宽

- 浪费主要不在列宽，而在按钮间距：`text`/`link` 自带的内边距叠加
  `.el-button + .el-button` 的 12px，一列 4 个按钮的光空隙就是 100~136px。
  **先把间距收到 10.1 的规则，再看列宽**；间距没统一就调宽度，只会把按钮挤在一起。
- 只给真正定宽的短列（状态、标签、序号、操作）。正文列用 `min-width`，让剩余
  空间归它，不要写死 `width`——写死之后窗口一宽，右侧全是空白。
- 操作列宽度按内容算，不凭感觉：

  ```
  宽 = 单元格水平内边距 28 + Σ按钮宽度 + (按钮数 - 1) × 8 + 8 缓冲
  中文按钮宽 ≈ 字数 × 12（12px 字号）；带图标再加 18
  ```

  4 个两字按钮 ≈ 28 + 96 + 24 + 8 = 156。现有页面不少宽度是在 34px 间距时代
  估的，间距收紧后同一宽度会多出 30~90px 空白，可按上式重算一轮。
- 中英双语界面按**最长的那个译文**算（`Delete` 比「删除」宽约 12px），所以缓冲
  留 8~16px，不要留 60px。

### 10.3 其它

- 列表页表格宽度是容器的 100%，不要套固定宽度容器；筛选区一行放不下才换行。
- 单元格水平内边距固定 14px（全局），页面不要再加内层 padding，否则一列多出
  16px 空白，乘上七八列就是半个屏。
- 页面级留白 16~20px 一档，够用即可；大屏下把空间让给表格，不要靠加大留白填。

### 10.4 口令类对话框

设口令（重置密码、修改密码、初始密码）一律满足三条：

- **输两遍**：新口令 + 确认新口令，两次不一致当场拦下。口令没有回显，输错一次
  等于又得重来一遍重置流程，靠"事后发现登不上"来发现错字成本太高。
- **不用 `ElMessageBox.prompt`**：它只能塞一个输入框，装不下第二个字段，也装不下
  策略说明与提交态；校验失败只在输入框下挤一行小字，看起来极像"按钮点不动"。
  用 `el-dialog` + `el-form`，把规则挂在 `rules` 上，字段级红字留在原位。
- **失败不关窗**：后端策略（`security.password_strength`）比前端规则严时，提交会
  被拒。此时必须保持弹窗打开——关掉就等于把刚输的两遍口令丢掉，得从头再来。
  成功才关窗并 `ElMessage.success`。

参考实现：`web/src/modules/user/pages/index.vue` 的「重置密码」弹窗。

### 10.5 响应式（手机 / 平板 / 桌面）

断点只有一处定义：`mobile ≤ 767px`、`tablet 768–1023px`、`desktop ≥ 1024px`。
JS 侧见 `web/src/composables/useViewport.ts`（`BP_MOBILE` / `BP_TABLET`），
CSS 侧见 `web/src/styles/responsive.scss`，两者由 `tests/composables/useViewport.spec.ts`
与 `tests/styles/responsive.spec.ts` 校验一致，改动必须同步两边。

- **布局外壳**（`BasicLayout.vue`）：桌面为可折叠固定侧栏（偏好存本地）；平板默认折叠为
  图标栏，允许临时展开；手机改为左侧抽屉（宽度 `min(84vw, 300px)`），点顶栏菜单按钮开合，
  点遮罩、按 Esc 或切换路由自动关闭。手机顶栏隐藏面包屑前缀（只留当前页名）、语言按钮、
  用户文字信息与环境名称，语言切换收进用户下拉菜单。
- **全局窄屏规则**（`responsive.scss`）：`.page` / 卡片 / `.toolbar` 收紧留白并纵向排布，
  筛选输入铺满一行（覆盖内联固定宽度）；弹窗宽度改 `calc(100vw - 20px)`、右侧抽屉全屏；
  表单项 label 换到控件上方；分页与提示框自适应宽度；表格固定列在手机改为普通列，
  保留表格内部横向滚动；触摸设备上按钮/输入框最小高度 40px（小号控件 34px）。
- **页面内规则**：多列栅格与固定像素尺寸（画布、图表卡、分栏）由页面自己的
  `@media (max-width: 767px)` 处理；grid 轨道写 `minmax(0, 1fr)`，不要写 `1fr`，
  否则长内容会撑出视口。
- **新页面检查清单**：① 筛选控件放在 `.toolbar-left` / `.toolbar-right` 内，避免另起
  固定像素宽度容器；② 用 `el-dialog` / `el-drawer` 默认尺寸即可，全局规则已兜底，
  但内部自定义 grid 要补单列断点；③ 在 375px、768px、1280px 三个宽度检查无横向溢出；
  ④ 新增微交互（抽屉开合、断点切换）配测试。

## 11. 主题与配色

外观是用户级偏好，不是每个页面自己的事。规矩只有一条：**颜色只出现在
`web/src/styles/tokens.scss` 与 `web/src/utils/theme.ts`，组件与页面一律引用变量。**

外观分两层：**系统默认**（管理员配的全站配色，存 `sys_config.ui.theme.default`，
公开下发，登录页也用它）与**个人偏好**（`sys_user.theme`）。个人没设置时跟随
系统默认，这一层关系由 `stores/theme.ts` 的 `prefs = mine ?? systemDefault ?? DEFAULT`
表达——「没设置」用 `null` 而不是存一份等于默认值的对象，否则管理员之后调了
默认值，老用户会被钉在旧配色上。

### 11.1 令牌分层

| 层 | 位置 | 谁改 |
|---|---|---|
| 品牌色阶 `--brand-50…700` | `tokens.scss` 给默认值，运行时由 `theme.ts` 按基色派生 | 用户在主题抽屉选色 |
| `--on-brand`（品牌实底上的字） | `tokens.scss` 默认白字，`theme.ts` 按基色亮度改写成深字 | 跟随主题色，不手改 |
| 中性色 `--ink-*`、`--bg-*`、`--line*` | `tokens.scss`，深色块整体翻转 | 深色模式开关 |
| 外壳 `--side-*` `--menu-*` `--top-*` | `tokens.scss` 默认 = 跟随表面 | 侧栏/顶栏风格 |
| 语义色 `--ok/--warn/--danger` | 同上，深色块给深底浅字一套 | 无需用户操作 |
| Element Plus `--el-*` | `element.scss` 里映射到上面各层 | 不直接改 |

写页面时只用 `var(--ink-600)` 这类语义变量。**不要**写 `#fff`、`rgba(79,70,229,.12)`
这类字面值——它们不会跟随主题与深色模式；派生透明度用
`color-mix(in srgb, var(--brand-600) 14%, transparent)`。

### 11.2 主题面板

入口是页头齿轮按钮（`components/ThemeDrawer.vue`），可调项：

- **主题色**：11 个预设 + 取色器 + 「跟随环境」。只选一个基色，色阶自动派生；
  换色不需要改任何样式文件。
- **侧栏与菜单 / 顶栏**：跟随界面、深色、主题色、自定义底色。
  文字、悬停、选中、描边由底色亮度派生，亮基色自动配深字。
  「跟随界面」= **外壳不额外上色**：亮色下与卡片同白、深色下自动转深，
  只靠一条 1px 描边与页面分界。它不是「和页面底色一模一样」。
- **圆角**：紧凑 / 标准 / 大，改的是 `--r-xs…--r-xl` 五档。
- **深色 / 灰色 / 色弱**：深色走令牌翻转，灰色与色弱是 `body` 上的 `filter`
  （挂 `#app` 会漏掉 teleport 到 body 的弹窗）。
- **系统默认**（`system:config:update` 才有）：把当前外观存为全站默认，或清除。
  没自定义过的账号与登录页都按它显示。

改动即时生效、无「保存」按钮；600ms 内的连续调整合并成一次
`PUT /api/v1/auth/preferences`，服务端存进 `sys_user.theme` 的 JSON，
换设备登录时对齐。优先级：**个人偏好 > 系统默认 > 环境色 > 出厂色**，
环境色始终保留给页头徽标与顶部色带。

「恢复系统默认」不是写一份默认值，而是**清空**个人偏好（`theme: ""`）并删掉
本机缓存，让下一层接管；因此后端 `PUT /auth/preferences` 的 `theme` 是 `*string`，
空串必须能真的发出去。

外壳的四个缩略图是**示意图，不是像素级截图**：页面区底色比真实页面再沉一档
（亮 `#e6eaf0` / 暗 `#0b0f15`），外壳块额外描一条按亮度选色的细线
（`surfaceEdge`）。不这么做，「跟随界面」的白色侧栏与白色卡片在 42px 高的
缩略图里连成一片，用户会以为选它就没有侧栏——图上看不见的结构，等于没画。

按钮字色只有两条规矩：**品牌实底上的字一律用 `var(--on-brand)`**（实心主按钮、
浅色主按钮悬停/按下后的底），**浅底上的品牌字用 `var(--brand-700)`**。
`--on-brand` 由主题色亮度算出（琥珀配深字、靛蓝配白字），不要写死 `#fff`：
浅品牌色配白字只有 2.9:1，悬停一换底色就糊。曾经把 `is-plain` 的悬停字色也写成
`brand-700`，悬停底色恰好是同色系的 `brand-600`，结果「设为系统默认」四个字
浮起来就没了。

### 11.3 加新页面时

1. 颜色全部走令牌，先看 `tokens.scss` 有没有现成的语义变量，没有就加一个
   （并同步深色块），不要在页面里凑一个近似色。
2. 需要半透明时用 `color-mix`，不要写死 `rgba`。
3. 折叠侧栏的子菜单弹层是 teleport 的，颜色要用外壳令牌而不是 `.side` 内的
   scoped 规则，否则换深色侧栏后会出现白底白字。
4. 深色模式验证一次：列表页、表单弹窗、下拉与分页都要看，浅色底块在深色下
   会变成"亮 chip"，能读但扎眼，新增页面尽量别再引入。

### 11.4 站点品牌（图标与标题）

- 站点图标由运行参数 `app.icon` 配置（「运行参数 → 基础」，热生效），不是前端常量：
  后端通过 `/api/v1/public/environment` 与 `/api/v1/public/config` 下发 `icon`，前端
  `environment` store 暴露 `siteIcon`。侧栏、登录页、OAuth 回调页在非空时渲染图片，
  否则回退站点名首字；`App.vue` 监听 `siteIcon` 调 `utils/branding.applyFavicon` 同步
  `<link rel="icon">`（自定义图标去掉 `type` 属性交给浏览器嗅探，清空后回落
  `${BASE_URL}favicon.svg`）。
- 修改图标的输入控件是 `components/SystemIconField.vue`：上传走文件模块
  （`fileApi.upload`，≤512KB，仅位图 png/jpg/jpeg/webp/gif/bmp，不接受 SVG 避免同源
  存储型 XSS），也可直接填 URL 或移除；无图时预览站点名首字。保存后刷新公开环境信息
  即可生效，无需整页重载。
- 侧栏不再显示 `Admin Console` 副标题，品牌区只保留站点名（或图标）。
