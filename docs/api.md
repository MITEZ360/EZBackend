# API 约定与接口清单

所有接口以 `/api/v1` 为前缀，请求与响应均为 `application/json; charset=utf-8`（文件下载除外）。

---

## 1. 统一响应

```json
{
  "code": 0,
  "message": "success",
  "data": {},
  "traceId": "0f3a1c9e-6d0f-4a58-bf0e-7a1f2a1c9e11"
}
```

| 字段 | 说明 |
| --- | --- |
| `code` | 0 表示成功；非 0 为业务错误码 |
| `message` | 可直接展示给用户的文案（中文） |
| `data` | 业务数据；分页时包含 `list / total / page / pageSize` |
| `traceId` | 本次请求的链路标识，与日志中的 `trace_id` 一致，排障时提供给后端即可定位 |

- 成功统一返回 200/201，失败按语义返回 4xx/5xx，**同时**给出业务码。
- 业务码规则：`HTTP 状态码 × 100 + 序号`。

### 错误响应的 RFC 7807 兼容字段

错误响应（4xx/5xx）的 `Content-Type` 为 `application/problem+json`，在自有字段之外
额外带 RFC 7807 的四段，供按标准解析的客户端使用：

```json
{
  "code": 40900,
  "message": "用户名已存在",
  "traceId": "0f3a1c9e-...",
  "type": "/errors/40900",
  "title": "用户名已存在",
  "status": 409,
  "instance": "/api/v1/users"
}
```

| 字段 | RFC 7807 语义 | 本项目取值 |
| --- | --- | --- |
| `type` | 问题类型的 URI 引用 | `/errors/<业务码>`，相对引用，稳定可枚举 |
| `title` | 问题类型的简短摘要，可直接展示 | 与 `message` 相同 |
| `status` | 本次响应的 HTTP 状态码 | 同 HTTP 状态 |
| `instance` | 本次问题发生的具体 URI | 请求路径 |

`code` / `message` 保留：既有前端与国内数字业务码习惯不变；两套字段并存，
标准客户端读 `type/status`，自家前端读 `code/message`，不冲突。成功响应不带
这四个字段，`Content-Type` 仍是 `application/json`。

分页参数 `page_size` 与 `pageSize` 都接受（下划线优先），响应统一返回 `pageSize`。

### 列表响应的两种形状

**分页列表**：`{ list, total, page, pageSize, pages }`。可额外带汇总字段，例如接口
清单的 `groups` / `fixed` / `override` / `stale`；分页字段是契约，附加字段不得同名
覆盖。

```json
{ "code": 0, "data": { "list": [], "total": 137, "page": 1, "pageSize": 20, "pages": 7 } }
```

**全量小列表**：只有 `{ list }`，用于下拉枚举、统计项、内存快照。这类接口没有
分页语义，**不应**带 `total`：`total: len(list)` 形状像分页但缺 `page/pageSize/pages`，
按分页解析会拿到 `undefined`。

判断规则：数据量随业务增长且前端有翻页控件 → 分页；固定枚举或一次性快照 → 全量。

### 错误码

| 业务码 | HTTP | 含义 |
| --- | --- | --- |
| `0` | 200 | 成功 |
| `40000` | 400 | 请求参数错误 |
| `40001` | 400 | 参数校验失败（`data` 为字段级明细） |
| `40100` | 401 | 未登录 |
| `40101` | 401 | 令牌过期（前端应触发刷新） |
| `40102` | 401 | 令牌无效 / 会话已失效 |
| `40103` | 401 | 账号被锁定 |
| `40104` | 401 | 账号已开启两步验证，需要补充动态码 |
| `40105` | 401 | 动态验证码错误 |
| `40106` | 401 | 恢复码无效或已被使用 |
| `40107` | 401 | API 密钥缺失、无效、已停用或已过期 |
| `40300` | 403 | 无权限 |
| `40400` | 404 | 资源不存在 |
| `40500` | 405 | 方法不允许 |
| `40900` | 409 | 资源冲突（如用户名已存在） |
| `41300` | 413 | 请求体超过 `server.max_body_size` |
| `42900` | 429 | 触发限流 |
| `50000` | 500 | 服务器内部错误 |
| `50100` | 501 | 未实现 |
| `50300` | 503 | 服务不可用（依赖故障 / 网关后端全挂） |

校验失败的 `data` 形如：

```json
{ "username": "用户名需以字母开头，仅含字母、数字、下划线，长度 3-32", "password": "密码长度至少 8 位" }
```

---

## 2. 认证

```http
POST /api/v1/auth/login
Content-Type: application/json

{ "username": "admin", "password": "Admin@123456", "captchaId": "", "captchaCode": "", "totpCode": "" }
```

```json
{
  "code": 0,
  "data": {
    "token": {
      "accessToken": "eyJhbGciOi...",
      "refreshToken": "F83-3kxNLnzo2...",
      "tokenType": "Bearer",
      "expiresIn": 7199
    },
    "user": { "id": "…", "username": "admin", "nickname": "系统管理员", "roles": ["super"], "perms": ["*"] }
  }
}
```

- 后续请求携带 `Authorization: Bearer <accessToken>`（也支持 `?token=` 与 `tenon_token` Cookie，便于下载/预览场景）。
- `POST /auth/refresh` 请求体 `{"refreshToken": "..."}`，返回同上（`refreshToken` 每次轮换）。
- 验证码流程：`GET /auth/captcha` 返回 `{captchaId, imageBase64}`，登录时带上 `captchaId/captchaCode`。
- 两步验证流程：账号开启 TOTP 后，首次提交不携带第二因子会返回 `401 + code 40104`，
  前端据此进入第二步，再带 `totpCode`（6 位动态码）或 `recoveryCode`（10 位恢复码）重新提交。
  两次提交可复用同一个图形验证码（有效期 5 分钟），失败一次即作废。

### 机器身份（API 密钥）

`/api/v1/*` 面向后台用户，用登录令牌；`/api/open/v1/*` 面向程序调用方，用 API 密钥。
两套凭证互不通用——拿着用户令牌无法调用开放接口，反之亦然。

```http
GET /api/open/v1/whoami
X-API-Key: ak_s_8fQ2mN...
```

- 密钥仅在签发与轮换时返回一次，库中只存 SHA-256 哈希与前 12 位前缀。
- 失败统一返回 `401 + code 40107`，不区分「不存在」与「已停用」，避免被用来枚举凭证。
- 每次调用按凭证独立的速率与日配额限流；缓存故障时放行，不把缓存问题放大成业务不可用。
- `kind=service` 的服务端密钥可当作秘密保管；`kind=client` 随安装包分发，只能视为来源标识。
- 可配置 IP / CIDR 白名单，命中失败的请求返回 `403`。

### 鉴权分级与权限点归属

每条路由在代码里注册时就必须声明鉴权方式（`internal/platform/routekit`），没有默认值：

每个接口五种档位，代码里声明默认值，后台可以在允许的范围内改：

| 档位 | 匿名 | 用户令牌 | API 密钥 | 后台可改 |
| --- | --- | --- | --- | --- |
| `anon` 强制匿名 | 可访问 | 可访问 | 可访问 | 否（登录、验证码、注册、找回密码、支付回调、实例自注册） |
| `public` 公开 | 可访问 | 可访问 | 可访问 | 是（内容类公开接口，示例默认值） |
| `self` 登录即可 | 拒绝 | 可访问 | 可访问（有效密钥） | 是（本人消息与订单、表单下拉） |
| `perm` 权限点 | 拒绝 | 需权限点 | 需 scope 含该权限点 | 是（管理端读写接口） |
| `api_key` 仅密钥 | 拒绝 | 拒绝 | 需 scope | 是（爬虫推送，示例默认值） |

- 权限点与角色通过菜单树关联：权限点就是 `sys_menu.perm`，角色授权就是 `sys_role_menu`，两者不是两套体系。
- 开放接口的 scope 与权限点同名同义（如 `news:read`），因此同一段业务代码既能被人调用也能被程序调用。
- 装配末尾会把 gin 实际挂载的路由与声明做差集，`/api/` 下出现未声明的路由直接阻断启动——新增接口忘记声明不会静默上线。
- **三类接口的鉴权方式写死**，后台不可改：匿名白名单（改了登不进来）、认证与凭据维护（改了改不了密码、退不出去）、授权管理自身（`system:role:*`、`system:user:*`、`system:menu:*`、`system:apikey:*`、`ops:route:update`，改了等于公开提权入口）。
- 其余接口的档位可以随时在路由管理页改：写 `sys_route_policy` 一行覆盖，本实例立即生效，其他实例 15 秒内收敛。覆盖只存与代码默认不同的部分，因此表丢失或模块被裁掉时退回默认值，而不是退回"全部放开"。
- 路由管理页面（`GET /api/v1/routes`）逐行展示当前档位、来源（`default` / `override`）、代码默认值、是否写死，并支持直接改档位与"恢复默认"。
- 页面会核对"权限点有没有对应菜单项"：接口声明了权限点但菜单树里没有这一项时，`grantable` 为 `false`，页面标红「无授权入口」——这种接口除超级管理员外无人可用，属于必须补菜单的漏配。

---

## 3. 列表查询通用参数

| 参数 | 说明 |
| --- | --- |
| `page` | 页码，从 1 开始，默认 1 |
| `page_size` | 每页条数，默认 20，上限 500 |
| `keyword` / `q` | 关键字，作用于接口预设的若干列（`LIKE`，通配符已转义） |
| `sort` | 排序，`-` 前缀表示倒序，逗号分隔多列，如 `sort=-created_at,username` |
| 业务字段 | 等值过滤，如 `status=1&deptId=d_tech` |

字段后缀可表达更复杂的比较（均需在接口白名单内）：

| 后缀 | 含义 | 示例 |
| --- | --- | --- |
| 无 | 等值 | `status=1` |
| `_ne` | 不等于 | `status_ne=0` |
| `_like` | 模糊 | `username_like=li` |
| `_prefix` | 前缀 | `phone_prefix=138` |
| `_in` / `_nin` | 集合内 / 不在集合 | `status_in=0,1` |
| `_gt` / `_gte` | 大于 / 大于等于 | `createdAt_gte=2026-01-01` |
| `_lt` / `_lte` | 小于 / 小于等于 | `createdAt_lt=2026-12-31` |

**排序与过滤字段一律走白名单**，未登记的参数被忽略，避免注入与全表扫描。

过滤参数同时接受 `camelCase` 与 `snake_case`：`deptId=d_tech` 与 `dept_id=d_tech` 等价，后端统一归一化为列名后匹配白名单。排序字段仍以白名单中登记的列名为准。

分页响应：

```json
{ "code": 0, "data": { "list": [], "total": 42, "page": 1, "pageSize": 20 } }
```

---

## 4. 接口清单

> 标注「权限点」的接口在未授权时返回 403；超级管理员 `*` 全部放行。

### 4.1 认证与个人中心

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/auth/captcha` | 获取图形验证码 | 公开 |
| POST | `/auth/login` | 登录 | 公开 |
| POST | `/auth/signup` | 通用账号自助注册（需 `security.self_register_enabled=true`）；`username`/`password`/`nickname`/`email`，开启图形验证码时附 `captchaId`+`captchaCode`；创建用户并关联 `r_user`，成功返回 `token` 与 `user` | 公开 |
| POST | `/auth/refresh` | 刷新令牌 | 公开 |
| POST | `/auth/logout` | 登出（撤销当前会话） | 登录 |
| GET | `/auth/profile` | 个人资料 + 菜单树 + 权限点 + `editable`（各项资料是否允许自助修改） | 登录 |
| PUT | `/auth/profile` | 修改个人资料（仅提交需变更字段）；受 `profile.*` 系统参数逐项控制，关闭项禁止修改（403） | 登录 |
| POST | `/auth/profile/avatar` | 上传并更换头像（multipart `file`，JPG/PNG/GIF/WebP/BMP，≤2MB；需 `profile.avatar_editable=true`），返回 `url` | 登录 |
| PUT | `/auth/preferences` | 展示偏好：`locale` / `timezone` / `theme`（外观 JSON，≤512 字符，按键名白名单收敛）。`theme` 传空串表示清除个人偏好、回落到系统默认 | 登录 |
| PUT | `/auth/password` | 修改密码（其他设备下线） | 登录 |
| POST | `/auth/totp/setup` | 生成 TOTP 密钥、`otpauth` 链接与二维码（PNG data URI） | 登录 |
| POST | `/auth/totp/enable` | 校验动态码并启用，返回 10 个一次性恢复码 | 登录 |
| POST | `/auth/totp/disable` | 关闭（接受动态码或恢复码） | 登录 |
| POST | `/auth/totp/recovery` | 重新生成恢复码（旧码立即失效） | 登录 |
| GET | `/auth/sessions` | 我的登录设备 | 登录 |
| DELETE | `/auth/sessions/:id` | 下线指定设备 | 登录 |

### 4.2 工作台

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/dashboard/overview` | 统计卡片 + 7 日趋势 + 最近登录 + 公告 + 部门分布 | `dashboard:view` |

### 4.3 用户

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/users` | 列表（手机号脱敏、数据权限过滤） | `system:user:list` |
| POST | `/users` | 新增 | `system:user:create` |
| GET | `/users/:id` | 详情 | `system:user:list` |
| PUT | `/users/:id` | 修改 | `system:user:update` |
| DELETE | `/users/:id` | 删除（软删） | `system:user:delete` |
| PUT | `/users/:id/status` | 启用/禁用 | `system:user:update` |
| PUT | `/users/:id/password` | 重置密码（强制下线） | `system:user:reset` |
| DELETE | `/users/:id/totp` | 重置两步验证（清密钥与恢复码，强制下线） | `system:user:reset-totp` |
| PUT | `/users/:id/roles` | 分配角色 | `system:user:update` |
| GET | `/options/users` | 下拉选项 | `system:user:list` |
| GET | `/exports/users` | 导出 Excel（xlsx，遵循当前筛选条件） | `system:user:export` |
| POST | `/users/batch-delete` | 批量删除，返回 `deleted` 与被跳过的 `skipped` | `system:user:delete` |
| GET | `/imports/users/template` | 下载导入模板（含填写说明工作表） | `system:user:create` |
| POST | `/imports/users` | Excel 导入，逐行校验并返回失败明细 | `system:user:create` |

导入接口为 `multipart/form-data`，字段名 `file`，单次上限 1000 行、10MB。返回结构：

```json
{
  "total": 120,
  "success": 117,
  "failed": 3,
  "truncated": false,
  "errors": [{ "row": 8, "username": "zhang3", "message": "部门不存在：研发部" }]
}
```

- `row` 为 Excel 中的真实行号，便于定位修改。
- 单行失败不影响其余行；`errors` 最多返回 100 条，超出时 `truncated=true`。
- 用户名、手机号、密码策略与普通创建接口一致，重复用户名直接判为失败而非覆盖。

两步验证相关字段约定：

```json
// POST /auth/totp/setup
{ "secret": "JBSWY3DPEHPK3PXP", "url": "otpauth://totp/...", "qrCode": "data:image/png;base64,..." }

// POST /auth/totp/enable
{ "message": "两步验证已开启", "recoveryCodes": ["7K3M9-QP2XR", "..."] }
```

- `qrCode` 由服务端生成，可直接作为 `<img src>`，不依赖外网二维码服务。
- 参数固定 30 秒 / 6 位 / SHA1，兼容 Google Authenticator、Microsoft Authenticator、
  Duo Mobile、Bitwarden、1Password、Authy 等。
- 恢复码仅在启用时明文返回一次，服务端只保存 HMAC 哈希；每个恢复码只能成功使用一次。
- 管理员重置不能作用于自己与超级管理员：前者应走个人中心，后者是兜底通道。

### 4.3.1 会员体系

角色决定"能进哪些后台页面"，会员等级决定"能享受哪些业务权益"，两者互不替代。

- **非会员**：`membershipLevelId` 为空。新用户默认即非会员。
- **有效会员**：等级启用、且未到期（`expireAt` 为空表示长期有效）。
- **到期/停用**：到期不清理数据，读取时按当前时间判定，状态变为 `expired`；
  等级被停用后，该等级用户状态为 `disabled`。两种情况均按非会员处理，权益立即失效。
- **续费**：同等级且未到期时，在原到期日上顺延；切换等级则从当前时间重新计算。
- **权益**：等级上的 `benefits` 是 `{key, label, value}` 数组。业务侧按 `key` 判断，
  值为空、`false`、`0`、`off`、`no` 时视为未开通。框架提供
  `membership.Service.RequireBenefit("report.export")` 中间件用于保护衍生业务接口。
- **内置示例**：首次启动（`db.seed=true`）会补齐白银/黄金/铂金三个示例等级，
  已存在或已删除的等级不会被重建。

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/membership/levels` | 等级分页列表，附各等级当前有效会员数 | `system:membership:list` |
| POST | `/membership/levels` | 新增等级 | `system:membership:create` |
| PUT | `/membership/levels/:id` | 修改等级（编码可改，需保持唯一） | `system:membership:update` |
| DELETE | `/membership/levels/:id` | 删除等级；仍有用户引用时返回 409，请改用停用 | `system:membership:delete` |
| GET | `/membership/catalog` | 启用中的等级目录（登录即可读） | - |
| GET | `/membership/me` | 当前用户的会员状态、权益与等级目录（登录即可读） | - |
| PUT | `/users/:id/membership` | 开通 / 续费会员 | `system:user:grant-membership` |
| DELETE | `/users/:id/membership` | 取消会员（幂等） | `system:user:grant-membership` |

开通入参的优先级为 `expireAt` > `days` > `permanent` > 等级 `defaultDays`：

```json
// PUT /users/:id/membership
{ "levelId": "lv_gold", "days": 365 }
{ "levelId": "lv_gold", "expireAt": "2027-12-31" }   // 只给日期时按当天 23:59:59 截止
{ "levelId": "lv_gold", "permanent": true }
```

`GET /membership/me` 返回：

```json
{
  "member": true,
  "state": "active",
  "level": { "id": "lv_gold", "code": "gold", "name": "黄金会员", "rank": 20, "color": "#C08A2E", "benefits": [] },
  "levelId": "lv_gold",
  "startAt": "2026-11-03T10:00:00+08:00",
  "expireAt": "2027-11-03T10:00:00+08:00",
  "daysLeft": 365,
  "benefits": { "report.export": "true", "project.max": "50" },
  "levels": [{ "code": "platinum", "name": "铂金会员" }]
}
```

- `state` 取值：`none` / `active` / `expired` / `disabled`。
- `daysLeft` 为 `-1` 表示长期有效。
- 列表接口 `/users` 额外支持 `membershipState=member|none|expired|disabled` 与
  `membershipLevelId`，其中 `member + none` 覆盖全量用户。

### 4.4 角色

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/roles` | 列表（含成员数） | `system:role:list` |
| POST | `/roles` | 新增 | `system:role:create` |
| GET | `/roles/:id` | 详情 | `system:role:list` |
| PUT | `/roles/:id` | 修改 | `system:role:update` |
| DELETE | `/roles/:id` | 删除（内置 `super` 受保护） | `system:role:delete` |
| GET | `/roles/:id/menus` | 已授权菜单 ID | `system:role:list` |
| PUT | `/roles/:id/menus` | 保存菜单授权 | `system:role:assign` |
| GET | `/options/roles` | 全部角色（下拉用） | 登录 |

### 4.5 菜单

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/menus` | 扁平列表 | `system:menu:list` |
| GET | `/menus/tree` | 树形列表 | `system:menu:list` |
| POST | `/menus` | 新增 | `system:menu:create` |
| PUT | `/menus/:id` | 修改（防环） | `system:menu:update` |
| DELETE | `/menus/:id` | 删除（有子节点拒绝） | `system:menu:delete` |

### 4.6 部门

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/depts/tree` | 部门树（含成员数） | `system:dept:list` |
| POST | `/depts` | 新增 | `system:dept:create` |
| PUT | `/depts/:id` | 修改（防环） | `system:dept:update` |
| DELETE | `/depts/:id` | 删除（有下级或成员拒绝） | `system:dept:delete` |
| GET | `/options/depts` | 部门树（下拉用） | 登录 |

### 4.7 字典

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/dicts/types` | 字典类型列表 | `system:dict:list` |
| POST | `/dicts/types` | 新增类型 | `system:dict:create` |
| PUT | `/dicts/types/:id` | 修改类型 | `system:dict:update` |
| DELETE | `/dicts/types/:id` | 删除类型（连带字典项） | `system:dict:delete` |
| GET | `/dicts/types/:code/items` | 字典项列表 | `system:dict:list` |
| POST | `/dicts/items` | 新增字典项 | `system:dict:create` |
| PUT | `/dicts/items/:id` | 修改字典项 | `system:dict:update` |
| DELETE | `/dicts/items/:id` | 删除字典项 | `system:dict:delete` |

### 4.8 参数

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/configs` | 列表（敏感值展示 `******`；返回 `type` / `options` / `builtin` / `min` / `max`） | `system:config:list` |
| POST | `/configs` | 新增自定义参数（可带 `type` / `options`，按类型校验值；内置键冲突返回 409） | `system:config:update` |
| PUT | `/configs/:id` | 修改参数：内置参数只能改 `value`，改名/分组/属性返回 403；值按类型校验 | `system:config:update` |
| DELETE | `/configs/:id` | 删除自定义参数（内置参数返回 403） | `system:config:update` |
| GET | `/theme/default` | 当前系统默认外观（`theme` 为空串表示未配置） | `system:config:list` |
| PUT | `/theme/default` | 保存系统默认外观：`{theme: "<JSON>"}`，落 `sys_config.ui.theme.default` 并标记公开 | `system:config:update` |
| DELETE | `/theme/default` | 清除系统默认外观，全体未自定义的用户回落到出厂配色 | `system:config:update` |

### 4.9 环境设置

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/public/environment` | 本环境标识：名称、`env`、主题色、站点名（参数配置 `site.name`，空值回落 `app.name`）、图标、版本（无需登录） | — |
| GET | `/environments` | 环境清单分页（设置页） | `system:env:list` |
| GET | `/environments/switchable` | 可跳转环境（启用且有地址），页头下拉用；登录即可，无需额外权限 | — |
| GET | `/environments/local-ips` | 本机候选 IPv4，填本环境地址时给下拉用 | `system:env:update` |
| POST | `/environments` | 新增 | `system:env:create` |
| PUT | `/environments/:id` | 修改 | `system:env:update` |
| DELETE | `/environments/:id` | 删除（本环境不可删；其余软删除，按同标识新增可恢复） | `system:env:delete` |

```json
{
  "name": "生产环境", "env": "prod", "scheme": "https",
  "host": "admin.example.com", "port": 9020, "color": "#f04438",
  "sort": 10, "status": 1, "source": "config"
}
```

语义与边界：

- **清单只存在数据库。** 配置里不再声明"有哪些环境、地址是什么"；成员、名称、配色、
  排序、启停全部在「环境设置」页维护，页头切换直接读这张表。
- **身份来自配置文件，不来自这张表。** `current` 由服务端按 `app.env` 判定并维护：
  启动时按该标识找记录，找不到就按标识补一条（`dev`/`test`/`prod`/`staging`
  自带默认名称与配色），随后把 `current` 收敛到这一条。换一份配置就是换一套
  环境，不需要在页面上勾选"我是谁"——那一定会有人勾错。
- **本环境的地址是部署事实。** 协议与端口取自 `server.tls_*` 与 `server.port`；
  列表里 `addressLocked=true` 时 `PUT` 改它们返回 409，`addressLocked=false`
  （开了 `server.trust_proxy`，对外入口与监听端口不同）时允许覆盖，且启动不再打回。
  主机名始终可改（默认取探测到的本机 IP，`GET /api/v1/environments/local-ips`
  给出候选），手填一次后不再自动覆盖。
- **`source` 两种来源。** `auto`：启动时探测本机 IP 填入，换网段会自动跟进；
  `ui`：页面填的。历史值 `config`（早期版本的配置声明）启动时归一成 `ui`。
- **`env` 唯一。** 同一标识在清单里只能有一条记录，避免页头出现两个"生产环境"。
- **删除是软删除。** 删掉的条目不会被启动流程复活；按同标识再新增会复用原记录
  （软删除记录仍占着唯一索引，直接插入会失败）。
- **本环境不可删除。** 它是当前部署的自我描述，删掉页头就没名字了；换标识请改配置。
- **地址只收 host + port。** `scheme` 缺省 `http`，默认端口（80/443）拼 URL 时省略；
  表单里粘完整 URL 会被拆回三段（`https://10.1.2.3:9020` → scheme/host/port），
  不报错——这是最常见的误填方式。带路径的地址直接 400。
- **0 权重思路的延伸：停用即隐藏。** `status=0` 的环境不出现在页头切换列表里，
  但记录保留，方便下线环境留档。
- **跨环境是整站跳转。** 不同端口/域名就是不同源，`localStorage` 与登录态都不共享，
  所以前端只做"新标签打开"，不做无刷新切换；目标环境需要单独登录。

### 4.10 公告
| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/notices` | 列表 | `system:notice:list` |
| GET | `/notices/:id` | 详情 | `system:notice:list` |
| POST | `/notices` | 发布 | `system:notice:create` |
| PUT | `/notices/:id` | 修改 | `system:notice:update` |
| DELETE | `/notices/:id` | 删除 | `system:notice:delete` |

### 4.11 消息中心

收件箱相关接口对**所有登录用户**开放，不挂权限点；发送与撤回属于管理动作。

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/messages` | 我的消息分页（`status=unread/read`、`type`、`keyword`） | 登录即可 |
| GET | `/messages/unread-count` | 未读数量（铃铛轮询） | 登录即可 |
| GET | `/messages/recent` | 最近 N 条（`limit`，默认 5） | 登录即可 |
| GET | `/messages/:id` | 消息详情（`id` 为消息 ID，非收件记录 ID） | 登录即可 |
| PUT | `/messages/:id/read` | 标记单条已读（幂等） | 登录即可 |
| PUT | `/messages/read-all` | 全部已读，可带 `?type=notice` | 登录即可 |
| DELETE | `/messages/:id` | 删除自己的一条消息 | 登录即可 |
| POST | `/messages/batch-delete` | 批量删除，body `{"ids":["..."]}` | 登录即可 |
| DELETE | `/messages/read` | 清空已读 | 登录即可 |
| POST | `/messages/send` | 发送消息 | `system:message:send` |
| GET | `/messages/sent` | 发送记录（含送达/已读统计） | `system:message:list` |
| DELETE | `/messages/sent/:id` | 撤回消息 | `system:message:delete` |

发送请求体：

```json
{
  "title": "系统维护通知",
  "content": "今晚 22:00 起升级数据库，预计 30 分钟。",
  "type": "notice",
  "link": "/system/message",
  "audience": "all",
  "roleIds": [],
  "userIds": []
}
```

`audience` 取 `all` / `role` / `user`；`link` 只接受以单个 `/` 开头的站内路径，
用于防止消息被用作跳转外站的诱饵。禁用账号不会被投递，接收人为空时返回 400。

**公告联动**：公告发布（`status=1`）时自动同步一条全员站内信，编辑正文会更新同一条消息
而不重复打扰，转为草稿或删除公告会同步撤回；重新发布时原地恢复。

### 4.12 审计与在线用户

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/logs/login` | 登录日志 | `ops:loginlog:list` |
| DELETE | `/logs/login` | 清理 N 天前 | `ops:loginlog:list` |
| GET | `/logs/operation` | 操作日志 | `ops:oplog:list` |
| GET | `/logs/operation/:id` | 详情（含请求/响应快照） | `ops:oplog:list` |
| DELETE | `/logs/operation` | 清理 N 天前 | `ops:oplog:list` |
| GET | `/online/sessions` | 在线用户 | `ops:online:list` |
| DELETE | `/online/sessions/:id` | 强制下线 | `ops:online:list` |

### 4.13 定时任务

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/jobs` | 任务列表（含成功/失败次数、下次执行） | `ops:job:list` |
| GET | `/jobs/handlers` | 已注册的处理器（可选） | `ops:job:list` |
| POST | `/jobs` | 新增 | `ops:job:create` |
| PUT | `/jobs/:id` | 修改 | `ops:job:update` |
| DELETE | `/jobs/:id` | 删除 | `ops:job:delete` |
| PUT | `/jobs/:id/status` | 启用/停止 | `ops:job:update` |
| POST | `/jobs/:id/run` | 立即执行一次 | `ops:job:run` |
| GET | `/jobs/logs` | 执行日志 | `ops:job:list` |

### 4.14 文件

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| POST | `/files` | 上传（multipart，字段名 `file`） | `ops:file:upload` |
| GET | `/files` | 列表 | `ops:file:list` |
| GET | `/files/:id/download` | 下载（支持 `?inline=1` 预览） | `ops:file:list` |
| DELETE | `/files/:id` | 删除（同时删物理文件） | `ops:file:delete` |

### 4.15 监控与缓存管理

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/monitor/system` | 运行时/内存/GC/连接池/缓存/路由数（字段与 `go_*`/`process_*` 指标同源，单位入名：`heapAllocBytes`、`cpuSecondsTotal`…） | `ops:monitor:view` |
| POST | `/frontend/events`（公开组） | 前端埋点上报：错误 / 页面访问 / Web Vitals，匿名可调，恒返回 204 | 无（公开） |
| GET | `/monitor/overview` | 本实例累计的 API/数据库/出站调用 `count`/`successes`/`failures`/`successRate`/`p95Ms`，在途数 `activeRequests` | `ops:monitor:view` |
| GET | `/monitor/routes` | 全部注册路由 | `ops:monitor:view` |
| GET | `/routes` | 接口清单：运行时鉴权方式（含来源 `default`/`override`、是否写死）+ 作用/备注/请求示例，支持分页、关键字、方法与分级筛选 | `ops:route:list` |
| GET | `/routes/policies` | 鉴权配置全量视图：当前值、代码默认值、可改性、失效的覆盖行 | `ops:route:list` |
| PUT | `/routes/policies` | 调整某条接口的鉴权方式（写死或路由不存在时 400/404） | `ops:route:update`（写死） |
| DELETE | `/routes/policies` | 恢复某条接口的默认鉴权方式 | `ops:route:update`（写死） |
| POST | `/monitor/restart` | 触发服务原地重启（高危操作） | `ops:monitor:restart` |
| GET | `/cache/overview` | 缓存后端、键分布、内存与命中率 | `ops:cache:list` |
| GET | `/cache/keys` | 缓存键分页：前缀（支持 `*`）+ 命名空间筛选 | `ops:cache:list` |
| DELETE | `/cache/keys` | 删除指定键，请求体 `{"keys":["dict:notice_type"]}` | `ops:cache:delete` |
| POST | `/cache/flush` | 按命名空间清空，`namespace` 为空表示当前应用前缀下全部；需 `confirm: true` | `ops:cache:flush` |
| GET | `/ops/config/items` | 配置中心：分组配置项、当前值/来源、热生效与需重启标记、只读部署参数 | `ops:config:view` |
| PUT | `/ops/config/items` | 保存配置，热项立即生效，需重启项在 `needRestart` 中返回 | `ops:config:update` |
| POST | `/ops/config/reload` | 从覆盖表重新加载并应用，用于多节点手工拉齐 | `ops:config:reload` |
| GET | `/ops/cluster/nodes` | 节点列表：在线状态、版本、配置版本、最后心跳 | `ops:cluster:view` |
| POST | `/ops/cluster/dispatch` | 下发 `restart` / `reload-config`，`scope=all` 表示全部在线节点 | `ops:cluster:operate` |
| GET | `/ops/cluster/commands` | 最近运维指令及各节点执行明细 | `ops:cluster:view` |

### 4.16 公开接口（无需登录）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/public/config` | 站点名称（`site.name`）、站点图标（`icon`）、版本、环境、验证码开关、通用自助注册开关（`selfRegisterEnabled`）等 |
| GET | `/public/configs` | 所有 `public=true` 的参数；`ui.theme.default` 为系统默认外观（管理员配置，登录页也读它） |
| GET | `/public/dicts/:code` | 指定字典的字典项 |
| GET | `/public/environment` | 本环境标识：名称、`env`、主题色、站点名、图标（`icon`）、版本（不含其他环境，避免暴露内网地址） |
| GET | `/public/modules` | 本次启动实际启用的模块集合（含常驻与依赖补齐）与发行版标识，前端挂载前据此裁剪页面与软调用 |
| GET | `/public/notices` | 最新公告 |

### 4.17 运维端点（非 `/api` 前缀）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/healthz` | 存活检查：自身 + 数据库 + 缓存 |
| GET | `/readyz` | 就绪检查：数据库连通 |
| GET | `/metrics` | Prometheus 指标（可加 token 保护） |

### 4.18 API 密钥（后台管理）

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/api-keys` | 分页；支持 `keyword`、`kind`、`status`，返回时附当日用量 | `system:apikey:list` |
| GET | `/api-keys/scopes` | 可授予的权限点清单（取自菜单） | `system:apikey:list` |
| POST | `/api-keys` | 签发，返回 `{key, plain}`，`plain` 仅此一次 | `system:apikey:create` |
| PUT | `/api-keys/:id` | 编辑名称/范围/白名单/配额/有效期；类型不可改 | `system:apikey:update` |
| POST | `/api-keys/:id/rotate` | 轮换，旧密钥立即失效 | `system:apikey:rotate` |
| PATCH | `/api-keys/:id/status` | `{"status": 0\|1}` 启用或停用 | `system:apikey:update` |
| DELETE | `/api-keys/:id` | 软删除，保留审计轨迹 | `system:apikey:delete` |

签发入参：

```json
{
  "name": "资讯爬虫-生产",
  "kind": "service",
  "scopes": ["news:ingest"],
  "ipAllow": ["10.0.0.0/8", "203.0.113.7"],
  "rateRps": 50,
  "rateBurst": 100,
  "dailyQuota": 200000,
  "expireAt": "2027-01-01T00:00:00+08:00",
  "remark": "生产环境采集"
}
```

- `rateRps`/`rateBurst` 为 0 时取默认值（服务端 60 rps，客户端 10 rps）。
- `dailyQuota` 为 0 表示不限额；用量按自然日统计，跨实例共享。
- 非超管只能授予自己已拥有的权限点，`*` 仅超管可签发。

### 4.19 开放接口（`/api/open/v1`）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/whoami` | 返回凭证身份、scope、日配额与当日用量，用于接入自检 |

请求头二选一：`X-API-Key: <plain>` 或 `Authorization: ApiKey <plain>`。

### 4.20 资讯中心（后台管理）

> 资讯中心由 `news` 模块提供。默认发行版与 `make dist-msg`（消息管理版）都含它；
> Base 与治理面不含，那些构建下相关接口统一 404、侧边栏也不会出现资讯中心。

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/news` | 分页；`keyword`、`category`、`sourceId`、`from`、`to`、`status` | `content:news:list` |
| GET | `/news/stats` | 总量、今日、近 24 小时、分类与来源分布 | `content:news:list` |
| GET | `/news/:id` | 详情（含正文） | `content:news:view` |
| PUT | `/news/:id` | 编辑；只写提交了的字段，未提交的保持原值；可改 `contentFormat` | `content:news:edit` |
| PUT | `/news/:id/status` | 上架 `1` / 下架 `0`；下架后开放接口立刻不可见 | `content:news:edit` |
| DELETE | `/news/:id` | 删除单条 | `content:news:delete` |
| POST | `/news/cleanup` | 立即清理过期数据，返回 `{deleted}` | `content:news:cleanup` |
| GET | `/news-sources` | 数据源分页 | `content:news:list` |
| POST | `/news-sources` | 新增数据源；`icon`、`color`、`sort` 用于客户端展示 | `content:news:source` |
| PUT | `/news-sources/:id` | 编辑；编码不可改 | `content:news:source` |
| DELETE | `/news-sources/:id` | 删除；仍有资讯引用时返回 `409` | `content:news:delete` |
| GET | `/news-categories` | 分类全量列表（含 `articleCount`） | `content:news:list` |
| POST | `/news-categories` | 新增分类 | `content:news:category` |
| PUT | `/news-categories/:id` | 编辑；编码不可改 | `content:news:category` |
| DELETE | `/news-categories/:id` | 删除；仍有资讯引用时返回 `409` | `content:news:delete` |

列表接口不返回 `content`，正文只在详情里给，避免单页响应过大。

编辑接口的字段都是可选的：只提交改过的项，未提交的保持原值——只改标题不会把正文清空。
但提交了就必须合法：标题非空且 ≤300 字、正文 ≤200KB、分类必须是已启用项、
`contentFormat` 必须是 `plain` / `markdown` / `html` 之一（编辑路径不接受空值）、
发布时间不得超过当前 24 小时，越界直接 `400` 而不是静默截断（推送路径才做截断兜底）。

管理端编辑器按格式切换：纯文本用文本域，Markdown 用 md-editor-v3（实时预览），
富文本用 tiptap（所见即所得）。**切换格式不转换正文**——md→html 有损、html→md 不可逆，
自动转一把等于悄悄改稿子；只改解释方式，内容由运营决定要不要重写。
改格式后后端会按新格式重算字数与内容指纹。

来源与分类都是**运营预置的白名单**，不是爬虫自由填写的字段：未配置或已停用的编码会在推送时被拒。
两者的 `icon` 存可公开访问的图片 URL（本地上传为 `/uploads/...`，对象存储为外链），
`color` 作为图标缺失时的兜底主色，客户端不需要各自维护图标映射表。

### 4.21 资讯开放接口（`/api/open/v1`）

| 方法 | 路径 | 默认鉴权 | scope（收紧为 api_key 时） | 说明 |
| --- | --- | --- | --- | --- |
| POST | `/news/batch` | `api_key` | `news:ingest` | 批量推送，单次最多 200 条；条目可带 `premium: true` |
| GET | `/news` | `public` | `news:read` | 游标分页，`limit` 最大 100；开启 `news.premium` 后非会员受 `news.free_window_days` 限制 |
| GET | `/news/:id` | `public` | `news:read` | 详情，异步累加阅读量；已下架返回 `404`；`premium` 条目需登录且拥有 `news.premium` 会员权益 |
| GET | `/news/meta` | `public` | `news:read` | 全量下发来源与分类（含图标、颜色、排序）、保留天数、`premium` 开关与非会员历史窗口 |

> 写入口强制 API 密钥；读接口默认公开（`routekit.Public`），可在后台「路由管理」收紧为
> `api_key`，此时读接口需要 `news:read` scope。开启 `news.premium` 后，`premium` 条目
> 对未登录/非会员返回 `403`，列表仍可看到标题与摘要；机器身份（API 密钥）始终放行。

推送：

```http
POST /api/open/v1/news/batch
X-API-Key: ak_s_...
Content-Type: application/json

{
  "source": "tech-daily",
  "items": [
    {
      "externalId": "a1b2c3",
      "title": "标题",
      "summary": "摘要，可省略，缺省时截取正文前 120 字",
      "content": "## 小标题\n\n正文",
      "format": "markdown",
      "url": "https://example.com/a1b2c3",
      "author": "作者",
      "category": "tech",
      "tags": ["AI", "芯片"],
      "coverUrl": "https://example.com/cover.jpg",
      "publishedAt": "2026-11-03T10:00:00+08:00"
    }
  ]
}
```

```json
{
  "code": 0,
  "data": {
    "source": "tech-daily",
    "received": 200,
    "accepted": 197,
    "updated": 1,
    "duplicate": 2,
    "invalid": 1,
    "expired": 0,
    "errors": [{ "index": 12, "reason": "分类未配置或已停用：gossip" }]
  }
}
```

`accepted`（新增）、`updated`（订正覆盖）、`duplicate`（内容未变）、`invalid`（条目级拒绝）、
`expired`（早于保留窗口）互不重叠，五者相加不一定等于 `received`——批内重复会计入
`duplicate`，被截断的标题则是 `accepted`。

元数据：

```http
GET /api/open/v1/news/meta
X-API-Key: ak_c_...
```

```json
{
  "code": 0,
  "data": {
    "sources": [
      { "code": "tech-daily", "name": "科技日报", "kind": "crawler",
        "icon": "https://cdn.example.com/icons/tech.png", "color": "#1E6FFF", "sort": 10 }
    ],
    "categories": [
      { "code": "tech", "name": "科技", "icon": "/uploads/2026/11/04/tech.png",
        "color": "#1E6FFF", "sort": 10 }
    ],
    "retentionDays": 7,
    "formats": ["plain", "markdown", "html"],
    "total": 1280
  }
}
```

`meta` 只返回启用项，按 `sort` 升序。来源和分类数量是运营配置级别（几十条），
一次全量下发 + 客户端缓存即可，不再返回「按名称分组的 Top 12 计数」——
那种结构既不能直接用于筛选，还会因截断漏项。

- **正文格式**：`format` 取 `plain`（默认） / `markdown` / `html`，缺省按 `plain` 处理，
  老爬虫不传这个字段仍能入库。格式决定消费端怎么解释 `content` 这串字节：
  `plain` 原样显示（换行即分段），`markdown` 按 Markdown 渲染，`html` 按富文本渲染。
  服务端不做格式转换——转换有损，存原文 + 标记，由渲染方处理。
  字数统计与自动摘要都基于**剥离标记后的文字**：`##`、`**`、`<p>` 不计入字数，
  摘要也不会以 `#` 开头。未知格式（如 `md`、`richtext`）计入 `invalid`，
  错误明细会列出可选取值。
- **格式变更算内容变更**：内容指纹包含标题、格式与正文三者。上游只把 `format`
  从 `plain` 改成 `markdown` 而文本不动，也会计一次 `updated` 并覆盖格式——
  否则消费端永远拿不到新的解释方式。
- **幂等与订正**：唯一键是 `(source, externalId)`；未传 `externalId` 时用「标题+正文」的内容指纹兜底。
  同一个键再次推送时比内容指纹：一样计 `duplicate`、不写库；不一样则覆盖标题、摘要、正文、
  格式、分类、标签、封面、链接、作者与发布时间，计 `updated`。所以爬虫既能放心重试整批，
  也能靠重推来订正已发布的内容。
- **下架不会被重推复活**：`status` 不在覆盖范围内。运营下架一条后，上游再推同一
  `externalId` 只会更新内容，状态保持下架——下架是运营的决定，不是数据的属性。
- **过期丢弃**：`publishedAt` 早于保留窗口的条目计入 `expired` 且不入库，
  避免刚写入就被清理、同时让爬虫知道这批数据没有存档价值。
- **来源白名单**：`source` 必须是后台已创建且启用的数据源，否则整批 `403`、不写入任何一条。
  来源是请求级属性，配置错了应该让爬虫立刻感知，而不是写一半。
- **分类白名单**：`category` 必填且必须命中已启用分类，否则该条计入 `invalid`，其余正常入库。
  分类是条目级属性，一条脏数据不该拖垮整批。缺失分类不再兜底到 `general`。
- **校验**：单条正文上限 200KB；标题为空、正文超限、分类非法均计入 `invalid`，`errors` 最多返回 20 条明细。
- **游标分页**：`GET /news?limit=20&cursor=...`，按 `published_at DESC, id DESC` 排序，
  深翻页不会变慢；`hasMore=false` 时结束。响应中的列表不含正文。

```json
{ "code": 0, "data": { "list": [], "nextCursor": "MTc5...", "hasMore": true } }
```

---

### 4.22 第三方登录（配置化 OAuth2 / OIDC）

新增渠道只需在 `oauth.providers` 里加一段配置，代码无需改动；完整示例见
`configs/config.oauth.example.yaml`。凭据建议用环境变量
`TENON_OAUTH_<NAME>_CLIENT_ID` / `_CLIENT_SECRET` 注入。

| 方法 | 路径 | 鉴权 | 说明 |
| --- | --- | --- | --- |
| GET | `/oauth/providers` | 公开 | 返回启用渠道 `[{name,label,icon}]`，不含凭据 |
| GET | `/oauth/authorize/:name` | 公开 | 返回 `{url, state}`；`?redirect=1` 直接 302 |
| GET | `/oauth/callback/:name` | 公开 | 回调，成功后 302 到 `oauth.frontend_path#access_token=...` |
| POST | `/oauth/bind/:name` | Bearer | 已登录用户发起绑定，返回 `{url, state}` |
| GET | `/oauth/bindings` | Bearer | 我的绑定列表 |
| DELETE | `/oauth/bindings/:name` | Bearer | 解绑 |

回调地址固定为 `{callback_base 或请求 Host}/api/v1/oauth/callback/{name}`，
需在身份提供商后台登记一致。令牌放在 URL **fragment**，不会进入服务端日志与 Referer。

账号落库顺序：已绑定关系 → 按已验证邮箱/用户名关联已有账号（`link_existing`）
→ 自动注册（`auto_register`）→ 拒绝。自动注册的账号密码为随机串，需管理员重置。
`state` 一次性、默认 10 分钟有效，重放会被拒绝并跳回登录页。

- `field_map`：外部用户信息字段 → 系统字段，支持点路径、数组下标和逗号分隔的多候选路径。
  不配置时使用内置候选表，已覆盖 `sub/id`、`preferred_username/login`、`name`、
  `email`、`picture/avatar_url`、`email_verified`。
- `email_url`：GitHub 一类把邮箱放在独立接口时使用，支持数组（优先 primary + verified）与对象。
- `auto_register` + `default_roles`：控制是否自动建号及分配的角色编码。
- `auth_style`：`auto` / `in_header` / `in_params`，对应 `oauth2.AuthStyle`。

### 4.23 备份与迁移（运维中心）

| 方法 | 路径 | 权限点 | 说明 |
| --- | --- | --- | --- |
| GET | `/maintenance/backups` | `ops:backup:list` | 备份文件列表 |
| POST | `/maintenance/backups` | `ops:backup:create` | 立即备份，返回元信息 |
| GET | `/maintenance/backups/:name/meta` | `ops:backup:list` | 备份元信息 |
| GET | `/maintenance/backups/:name/download` | `ops:backup:list` | 下载备份文件 |
| POST | `/maintenance/backups/:name/verify` | `ops:backup:list` | 校验和 + 完整性 + 表清单 + 文件资产哈希 |
| POST | `/maintenance/backups/:name/restore` | `ops:backup:restore` | 恢复；带 `?dry_run=true` 时只返回计划不改文件 |
| GET | `/maintenance/prune-plan` | `ops:backup:list` | GFS 保留策略演练（保留/删除集合、各档槽位数） |
| DELETE | `/maintenance/backups/:name` | `ops:backup:delete` | 删除备份及元信息 |
| GET | `/maintenance/migrations` | `ops:backup:list` | 版本状态（驱动、当前/最新版本、清单） |
| POST | `/maintenance/migrations/up` | `ops:backup:restore` | 升级到最新 |
| POST | `/maintenance/migrations/down` | `ops:backup:restore` | 回滚最近一个版本 |

备份产物是 **tar 容器**（`tenon-<驱动>-<时间>.tar[.gz]`），内含 `database.db`（或 `database.sql`）、
`manifest.json` 与 `files/` 本地文件资产目录；下载一份即拿到数据库 + 图标/附件。旧格式
`*.db[.gz]` / `*.sql[.gz]` 仍可正常校验与恢复。对象存储模式下跳过文件资产并在元信息标注 `storageMode: s3`。

`VerifyResult.fileCheck` 报告文件资产哈希比对结论；`RestoreResult` 在演练时返回 `plan`，
真实恢复后返回 `postCheck`（逐表行数比对）与 `filesRestored`。

备份定时执行器 `db.backup` 默认每天 02:00 运行，保留策略默认 GFS 分档
（`retain_hourly=24` / `retain_daily=14` / `retain_weekly=8` / `retain_monthly=12`），
四档全为 0 时退回 `retain` 保留最近 N 份，**最新一份永不删除**。
SQLite 恢复需停机执行 `tenon -config ... restore [--dry-run] <文件>`；MySQL / PostgreSQL
可在开启 `backup.allow_restore` 后在线导入。CLI 子命令见 `docs/deploy.md` 7.1 / 7.2。

### 4.24 流程引擎

轻量审批流：以单线为主，支持或签/会签、条件跳过、加减签、回退与委托。
接口都在 `/api/v1` 下，需登录；模块未装配时整组路由不存在（404），
不是权限问题。发起与审批的完整流程见 `internal/modules/flow/docs/design.md`。

#### 流程定义

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/flows` | 定义列表 | `flow:def:list` |
| GET | `/flows/:id` | 定义详情（含节点数组） | `flow:def:list` |
| POST | `/flows` | 新建定义（草稿态） | `flow:def:create` |
| PUT | `/flows/:id` | 保存节点与节点属性 | `flow:def:update` |
| PUT | `/flows/:id/status` | 发布 / 退回草稿 | `flow:def:update` |
| DELETE | `/flows/:id` | 删除定义 | `flow:def:delete` |

#### 流程实例

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| POST | `/flow-instances` | 发起流程（仅已发布定义） | `flow:instance:create` |
| GET | `/flow-instances` | 实例列表（`mine=1` 只看自己发起的） | `flow:instance:list` |
| GET | `/flow-instances/:id` | 实例详情 + 审批轨迹 | `flow:instance:list` |
| POST | `/flow-instances/:id/cancel` | 撤销（仅发起人、运行中） | `flow:instance:list` |
| POST | `/flow-instances/:id/rollback` | 回退到指定节点 | `flow:instance:list` |

#### 审批任务

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/flow-tasks` | 待办 / 已办（`status=todo\|done`） | `flow:task:list` |
| GET | `/flow-tasks/:id` | 任务详情 | `flow:task:list` |
| POST | `/flow-tasks/:id/approve` | 同意 | `flow:task:approve` |
| POST | `/flow-tasks/:id/reject` | 驳回（按节点策略回发起人/上一节点/结束） | `flow:task:approve` |
| POST | `/flow-tasks/:id/transfer` | 转交 | `flow:task:approve` |
| POST | `/flow-tasks/:id/addsign` | 加签 | `flow:task:approve` |
| POST | `/flow-tasks/:id/removesign` | 减签 | `flow:task:approve` |
| POST | `/flow-tasks/timeout-scan` | 立即执行一次超时扫描 | `flow:task:approve` |

#### 审批委托

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/flow-delegates` | 我的委托 | `flow:delegate:list` |
| POST | `/flow-delegates` | 新建委托 | `flow:delegate:create` |
| PUT | `/flow-delegates/:id` | 修改有效期 | `flow:delegate:update` |
| DELETE | `/flow-delegates/:id` | 删除委托 | `flow:delegate:delete` |

**状态取值**

| 对象 | 取值 |
| --- | --- |
| 定义 `status` | `0` 草稿（不可发起）、`1` 已发布 |
| 实例 `status` | `running`、`approved`、`rejected`、`cancelled` |
| 任务 `status` | `pending`、`approved`、`rejected`、`transferred`、`cancelled` |
| 节点聚合 `mode` | `any` 或签（任一同意即通过）、`all` 会签（全部同意才通过） |
| 驳回策略 `rejectAction` | `backToInitiator`、`prevNode`、`end` |
| 超时动作 `timeoutAction` | `notify` 提醒、`approve` 自动同意、`reject` 自动驳回 |
| 审批人 `type` | `user`、`role`、`deptLeader`、`initiatorLeader`、`initiatorSelf`、`initiatorInput` |

**超时处理**：内置任务 `flow.timeout` 按 `*/5 * * * *` 每 5 分钟扫一次
（可在「运维中心 → 定时任务」改 cron 或停用），超过节点 `timeoutHours` 的
待办按 `timeoutAction` 处理；提醒写入站内信，`message` 模块未装配时只记日志。

发起审批：

```bash
curl -s -X POST http://localhost:9000/api/v1/flow-instances \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"flowKey":"leave","title":"请假 3 天","businessType":"leave","businessId":"L20261125-001",
       "variables":{"days":3,"reason":"回家"}}'
```

`flowKey` 是流程定义的业务键，`variables` 供条件跳过与表单回填使用。

### 4.25 服务治理（服务目录 / 动态路由 / 配置中心）

自研治理面，不依赖 Nacos/Consul。三个模块共用同一个全局版本号 `revision`：
每次发布自增一次，数据面按这个号决定是否重新拉快照。设计与不变量见
`docs/governance.md`。

#### 服务目录（`registry` 模块）

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/gov/services` | 服务列表（含实例数/在线数/版本数） | `registry:service:list` |
| POST | `/gov/services` | 新建服务 | `registry:service:create` |
| PUT | `/gov/services/:id` | 编辑服务与健康检查策略 | `registry:service:update` |
| DELETE | `/gov/services/:id` | 删除服务（连同实例登记，物理删除） | `registry:service:delete` |
| GET | `/gov/instances` | 实例列表，`service` / `status` 可过滤 | `registry:service:list` |
| PUT | `/gov/instances/:id/status` | 摘流 / 恢复 / 下线（`online` `draining` `offline`） | `registry:instance:update` |
| GET | `/gov/versions` | 在线实例的版本分布 | `registry:service:list` |

实例注册、心跳、摘流与注销属于进程间内部接口，已移出 `/api/v1` 公开前缀，挂在
`/internal/gov/instances/*`（`X-Internal-Token` 鉴权，见下方「数据面内部接口」）；
网关强制剥离请求中的 `X-Internal-Token` 且不转发 `/internal/*`。

```bash
curl -X POST http://127.0.0.1:9000/internal/gov/instances/register \
  -H 'X-Internal-Token: <security.internal_token>' -H 'Content-Type: application/json' \
  -d '{"service":"order-svc","host":"10.0.0.7","port":8080,"version":"1.4.2","configVersion":7}'
```

`instanceId` 留空时服务端取 `host:port`；它是跨重启的稳定标识，数据面做失败
摘除与灰度定位都靠它，不要随进程重启变化。

实例有三种状态，区别在**能不能被心跳改回来**：

| 状态 | 含义 | 进快照 | 心跳能否改回 online |
| --- | --- | --- | --- |
| `online` | 正常参与负载均衡 | 是 | — |
| `draining` | 摘流：不再接新请求，在途请求继续跑完 | 否 | 否，只能显式恢复或重新注册 |
| `offline` | 已下线（主动注销、健康检查连续失败、心跳超时被回收） | 否 | 是（进程还活着就说明可用） |

`draining` 是**停机与切流用的状态**，不是"下线"的别名：进程还活着，只是不再
领新活。它不会被心跳覆盖，否则蓝绿切换里"老实例先摘流、观察一会儿再杀"
就完全不成立——30 秒后它又回到负载均衡名单里了。

进程停机时推荐流程（框架已内置，见 `docs/governance.md` §6.3）：

```bash
# 1) 自我摘流：立刻从快照里消失，在途请求不受影响
curl -X POST http://127.0.0.1:9000/internal/gov/instances/drain \
  -H 'X-Internal-Token: <security.internal_token>' -H 'Content-Type: application/json' \
  -d '{"service":"order-svc","instanceId":"10.0.0.7:8080"}'
# 2) 等一个快照周期（gov.drain_delay，默认 5s）
# 3) 关闭监听，等在途请求跑完（server.shutdown_timeout，默认 15s）
```

#### 动态路由（`route` 模块）

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/gov/routes` | 规则列表 | `route:rule:list` |
| POST | `/gov/routes` | 新建规则（草稿） | `route:rule:create` |
| PUT | `/gov/routes/:id` | 编辑规则（已发布的规则改后回到草稿） | `route:rule:update` |
| DELETE | `/gov/routes/:id` | 删除规则（需重新发布才从数据面下线） | `route:rule:delete` |
| POST | `/gov/routes/compile` | 只校验并返回编译后的匹配顺序 | `route:rule:list` |
| POST | `/gov/routes/publish` | 发布；`targets` 非空即灰度 | `route:rule:publish` |
| GET | `/gov/releases` | 发布历史（默认 `domain=route`） | `route:release:list` |
| POST | `/gov/releases/:id/promote` | 灰度批次转全量 | `route:rule:publish` |
| POST | `/gov/releases/:id/rollback` | 按旧内容生成新版本 | `route:release:rollback` |

`status` 的含义是"是否包含在上一次发布里"：`draft` 未发布、`published` 已发布、
`archived` 已下线。回滚不会复用旧版本号，而是产生一个更大的新版本——数据面只
接受更新的版本，复用会让它拒绝应用。

**按版本分流（灰度 / 蓝绿）**：规则可以带 `splits`，按实例自报的 `version`
（即 `app.version`，默认跟随构建注入的版本）分配流量；留空则不分流（全部实例按实例权重轮询）。

```json
{
  "name": "订单入口", "prefix": "/api/v1/order", "service": "order-svc",
  "splits": [{ "version": "v1", "weight": 90 }, { "version": "v2", "weight": 10 }]
}
```

- 权重只表达比例，不要求和为 100：`90:10` 与 `900:100` 等价。单条 100 的
  分流等价于 `version: "v2"`，后者保留兼容但**不能与 `splits` 同时使用**：
  分流表非空时 `version` 会被服务端清空，避免"页面写 v1、实际走 v2"。
- 权重可以是 0，表示"这个版本已登记但一点流量都不给"，用于先发实例、验证
  健康再放量。**但总和不能为 0**，那等于把流量丢进黑洞，保存时直接 400。
- 分流在网关侧用平滑加权轮询实现（不是随机抽样），任意 100 个请求严格按
  比例分发，放量过程可预测。
- 选中版本此轮没有在线实例时，权重在"有实例的版本"里重新归一后再选：
  灰度批次还没起来时，它的份额退回稳定版本，而不是给用户 503。
- 改完必须**重新发布**才生效，发布记录与回滚按 revision 走，和普通规则一致。

#### 配置中心（`govconfig` 模块）

| 方法 | 路径 | 说明 | 权限点 |
| --- | --- | --- | --- |
| GET | `/gov/config/envs` | 已使用过的环境列表（含治理面自身 `app.env`） | `configcenter:config:list` |
| GET | `/gov/config/namespaces` | 命名空间列表 | `configcenter:config:list` |
| POST | `/gov/config/namespaces` | 新建命名空间 | `configcenter:config:update` |
| DELETE | `/gov/config/namespaces/:id` | 删除命名空间及其全部环境的配置项 | `configcenter:config:update` |
| GET | `/gov/config/items?namespace=&env=` | 配置项（`env` 空为基础层；加密项回显掩码） | `configcenter:config:list` |
| POST | `/gov/config/items` | 批量 upsert（body 带 `namespace`、`env`、`items`） | `configcenter:config:update` |
| DELETE | `/gov/config/items/:id` | 删除配置项 | `configcenter:config:update` |
| POST | `/gov/config/publish` | 发布命名空间（body 带 `namespace`、`env`、`note`） | `configcenter:config:publish` |
| GET | `/gov/config/releases?namespace=&env=` | 发布历史（按环境隔离） | `configcenter:config:list` |
| POST | `/gov/config/releases/:id/rollback` | 回滚并回写该环境的配置项 | `configcenter:config:rollback` |

加密项需要服务端配置 `TENON_MASTER_KEY`（AES-256-GCM，密钥经 SHA-256 派生）。
未配置时明文配置照常工作，保存加密项会返回明确错误。回传 `******` 表示"保持原值"。
`env` 为空是基础层（所有环境共享），非空为环境覆盖（如 `dev` / `test` / `prod`）；
客户端按自身 `app.env` 在基础层之上叠加同环境的键，未覆盖的键继承基础层。

#### 数据面内部接口（`/internal/gov`，`X-Internal-Token`）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/snapshot` | 拉取快照；带 `fp`（内容指纹）且内容未变时返回 304；可带 `parts=route,registry` 按需裁剪分区 |
| GET | `/watch` | SSE 变更通知，只推 `{"globalRev":N}`，不推载荷 |
| POST | `/ack` | 上报已应用版本（可选，数据面通常用心跳回报） |
| POST | `/reload` | 触发数据面强制重拉全量 |
| POST | `/instances/register` | 实例注册（服务不存在自动建档） |
| POST | `/instances/heartbeat` | 心跳续约并上报已应用版本 |
| POST | `/instances/drain` | 实例自我摘流（停机前调用） |
| DELETE | `/instances/:id` | 进程退出时注销 |

网关形态（`micro.mode=gateway`）不连数据库，只订阅这几个接口；`gov.announce=true`
时它会把自己登记为 `gov.service_name`（默认 `tenon-gateway`）的实例，并把已应用
版本随心跳回报，因此服务目录里能直接看出哪个网关还没跟上。

### 4.26 自动接口文档

`docs.enabled` 未配置时，开发环境自动开启、生产环境自动关闭，路径由 `docs.path`
指定（默认 `/docs`）。

| 路径 | 说明 |
| --- | --- |
| `GET /docs/` | 跳转 Swagger UI |
| `GET /docs/index.html` | Swagger UI |
| `GET /docs/doc.json` | OpenAPI 2.0 描述（随二进制嵌入） |

文档由 `swaggo/swag` 从代码注解生成，注解由 `scripts/gen_swagger_annotations.py`
按路由表自动生成，保证与真实路由一致。重新生成：`make docs`（需先 `make swag-install`）。
两种鉴权在文档里分别定义为 `BearerAuth` 与 `ApiKeyAuth`。

---

## 5. 调用示例

```bash
# 登录并保存令牌
TOKEN=$(curl -s -X POST http://localhost:9000/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"Admin@123456"}' | jq -r '.data.token.accessToken')

# 查询用户（关键字 + 状态过滤 + 倒序）
curl -s "http://localhost:9000/api/v1/users?page=1&page_size=10&keyword=zhang&status=1&sort=-createdAt" \
  -H "Authorization: Bearer $TOKEN" | jq

# 新增用户
curl -s -X POST http://localhost:9000/api/v1/users \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"username":"lisi","nickname":"李四","password":"Lisi@123456","deptId":"d_tech","roleIds":["r_user"],"status":1}'

# 上传文件
curl -s -X POST http://localhost:9000/api/v1/files \
  -H "Authorization: Bearer $TOKEN" -F "file=@./report.pdf"
```

---

## 6. 前端接入要点

1. `401` + `code=40101` → 用 `refreshToken` 调 `/auth/refresh`，成功后重放原请求；`40102` → 跳登录页。
2. 每个响应都带 `traceId`，前端可在错误提示中展示后 8 位，方便对日志。
3. 按钮级权限：`profile` 返回的 `perms` 数组，`perms.includes('*')` 或有对应权限点才渲染按钮。
4. 下载/预览二进制接口同样支持 `?token=`，方便 `<a>`、`<img>` 直接引用。
