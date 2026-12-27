# 架构说明

## 1. 设计目标与取舍

| 目标 | 具体取舍 |
| --- | --- |
| 成熟优先 | 一律使用社区成熟组件（Gin/GORM/Viper/Zap/…），框架只写装配、约定与领域逻辑 |
| 开箱即用 | 默认 SQLite + 进程内缓存，不装 MySQL/Redis 也能完整跑通 |
| 可演进 | 同一份代码支持单体、网关、领域服务三种形态，无需改业务代码 |
| 可观测 | 结构化日志 + 审计轨迹 + Prometheus 指标 + 健康探针，四件套内置 |
| 低认知成本 | 每个业务模块只有 `service.go` + `handler.go`，没有多余抽象层；规模涨上来后按**用例**拆成同包多文件（`login.go` / `session.go` / `totp.go`），不引入新层 |

框架**刻意不做**的事：不做 ORM 之外的查询 DSL、不做代码生成器、不把外部注册中心/配置中心
当必需依赖。服务治理（注册发现、动态路由、配置中心、集群协同）以可选模块自己实现，
不引入 Nacos / Consul / Apollo 等中间件；业务服务不接入治理面时，只用本地配置文件与
运行参数即可独立运行。治理面的设计与取舍见 [governance.md](governance.md)。

### 文件规模的上限

「一个模块一个 service.go」在早期是优点，超过约 800 行就变成缺点：一个 `Service`
结构体挂四十个方法，找人要全文搜索，改一处要读整屏。此时的处理方式不是加一层，
而是**按用例拆文件**：

| 模块 | 拆分后 |
| --- | --- |
| `internal/modules/auth` | `service.go`（构造与共用辅助）、`login.go`（登录与失败阶梯）、`signup.go`（通用自助注册）、`session.go`（会话与令牌）、`profile.go`（资料与改密）、`totp.go`（动态口令与恢复码） |
| `internal/modules/news` | `service.go`（构造与工具）、`ingest.go`（采集入库）、`article.go`（文章增删改查）、`premium.go`（高级内容会员控制）、`stats.go`（统计与清理）、`source.go`、`category.go` |

约束：**同包多文件，不新建包、不新建接口**。类型定义留在原文件即可，Go 允许同包
文件互相引用。这样拆分对调用方零影响，`pkg` 签名快照也不会变。

判断标准：单文件超过 800 行、或 `Service` 方法超过 25 个，就该按用例切了。

---

## 2. 分层

```
cmd/tenon                进程入口：解析参数 → bootstrap.New → Run
                          另有 tenon-base / tenon-gov / tenon-msg 三个裁剪入口
  └─ internal/bootstrap 装配与生命周期（唯一的"上帝对象"，集中管理依赖顺序）
       ├─ internal/router        引擎与中间件；路由由各模块自行声明，本包不认识具体模块
       │    ├─ internal/middleware   通用中间件（AuthGate 为唯一鉴权入口）
       │    └─ internal/modules/*    业务：handler（协议层）+ service（领域层）
       ├─ internal/distribution/<产品>  产品清单：tenon（默认）/ base / gov / msg 的空白导入
       ├─ internal/platform/*    基础设施：config logger database cache authn authz crypto idgen httpx routekit modulekit
       │                         可选模块专用库：sms（短信网关）pay（微信/支付宝）mailer backup
       └─ pkg/*                  可复用通用库：errs response query utils event client discovery gov version
```

依赖方向严格单向：`modules → platform → pkg`，`pkg` 不反向依赖任何内部包。
业务模块之间**不互相 import，零例外**。跨模块能力一律走契约层
`internal/platform/modulekit/contracts.go`：类型化令牌（`TokenXxx` 常量）+ 消费方接口
（`MenuProvider`/`Signer`/`ConfigRuntime`/`ConfigClient`/`Notifier`/`Grantor`/`MembershipReader`
等）+ 传输结构。提供方 `Provide` 一个收窄的适配器，消费方 `Need`（硬）或 `Optional`
（可选）取用，并在自己的 `DependsOn` 里声明提供方——装配末尾 `AuditDeps` 交叉校验，
漏写即拒绝启动。

**什么情况不该走契约层。** 契约调用是同步的请求-响应：调用方知道对方存在，并在
`DependsOn` 里认账。若一件事是"发生了，可能有好几个模块关心，但不关心结果"，那它
是事件，不是契约——用契约会把调用方绑到每个消费者的依赖闭包里。

事件的使用规则（当前只有 `audit.operation` 一条活跃链路，所以只定规则、不做机制）：

1. 主题名写成常量放进 `modulekit/contracts.go`（`TopicXxx`），不在调用点写字面量；
2. 事件只传"已经发生的事实"，不做请求-响应——需要等结果就别用事件，那是隐式 RPC；
3. 不用裸 `go func(){ ... }()` 跨模块异步调用，它绕过了 `AuditDeps`，出问题查不到依赖；
4. 等到第二个真实消费者出现时，再把主题、载荷类型与订阅关系做成可静态校验的契约，
   现在就做会是一层空转的抽象。

> **机器把关**：`make check-arch` 已把上述边界固化为自动检查（P1-1 已落地）：
> ① `internal/platform/**` 与 `pkg/**` 不得 import `internal/modules/**`；
> ② 方言/驱动字面量判断只允许出现在白名单文件（驱动选择层与备份模块）；
> ③ `pkg/**` 公开导出签名变更必须先更新快照 `pkg/.api-snapshot.json`（`python3 scripts/check_architecture.py --update`）；
> ④ 业务模块之间不得实体导入（`MODULE_EDGE_EXEMPT` 当前为空，必须保持为空）。
> `make verify` 已包含该检查。方案来源见 [工程实践借鉴与改进路线](engineering-practices.md) P1-1。

### 各层职责

| 层 | 职责 | 不该做的事 |
| --- | --- | --- |
| `handler` | 解析参数、调用 service、写响应、标记审计动作 | 写 SQL、写业务规则 |
| `service` | 业务规则、事务、数据权限、缓存 | 直接读写 `gin.Context` |
| `platform` | 与框架无关的基础能力，可在任意项目复用 | 依赖具体业务模型 |
| `pkg` | 零业务语义的工具 | 依赖 `internal` |

---

## 3. 请求生命周期

```
引擎级（e.Use，所有请求）
 ① Inflight        在途计数，停机时判断"活干完了没有"
 ② Recovery        捕获 panic，记录堆栈，返回 500 统一响应
 ③ i18n            语言协商
 ④ Trace           复用 X-Trace-Id / traceparent，否则生成 UUID；写入 context 与响应头
 ⑤ AccessLog       记录 method/path/route/status/cost/bytes/ip/ua；≥500ms 记 Warn
 ⑥ CORS            基于 gin-contrib/cors，白名单可配
 ⑦ SecurityHeaders X-Content-Type-Options / X-Frame-Options / Referrer-Policy ...
 ⑧ BodyLimit       超过 max_body_size 直接 413
 ⑨ Metrics         http_requests_total / duration / inflight

路由组（按接口分组挂载）
 /api/v1 公开组     ⑩ AuthGate（按声明档位鉴权；anon/public 可附带可选登录身份）
                    ⑪ SensitiveRateLimit（认证入口独立限流）
                    ⑫ RateLimitDynamic（IP + 设备指纹双桶）
 /api/v1 登录后组   ⑩ AuthGate（用户 RBAC / 密钥 scope / 超管放行，fail-closed）
                    ⑬ RequirePasswordChanged
                    ⑫ RateLimitDynamic（登录后按用户维度）
                    ⑭ Audit（非 GET 记录操作日志，异步批量落库；SkipAudit 可跳过）
 /api/open/v1       ⑩ AuthGate（开放接口，默认 API 密钥、可后台改公开）
                    ⑫ RateLimitDynamic（按密钥或 IP）
 ⑮ Handler → Service（数据权限过滤 / 事务 / 缓存）
```

`Timeout`、`NoCache`、`InternalOnly` 等中间件按需挂载。健康检查、`/metrics`、治理内部接口
`/internal/gov/*` 与普通接口分开注册；后端未显式配置外部前端目录时，`/` 直接托管内嵌控制台。

---

## 4. 认证与授权

### 4.1 令牌

- **双令牌**：`access`（默认 2h）+ `refresh`（默认 168h），HS256，载荷只放轻量身份（uid/username/roles/sid）。
- **会话表兜底**：每次签发都写入 `sys_session`，中间件用 `sid` 校验会话是否被撤销。
  这样"登出 / 踢下线 / 重置密码"能立即生效，而不必等令牌过期。
- **刷新轮换**：`/auth/refresh` 每次返回新的 refresh，旧的立即失效（防重放）。
- **单点登录开关**：`security.session_single=true` 时，新登录会撤销该用户其它会话。

### 4.2 权限模型

```
用户 ──< 用户角色 >── 角色 ──< 角色菜单 >── 菜单（目录/页面/按钮）
                                              └─ perm: system:user:create
```

- 权限点命名：`模块:资源:动作`，如 `system:user:list`、`ops:job:run`。
- **接口与权限点的绑定在注册期声明**（`internal/platform/routekit`）：`Perm(code)` / `Self()` /
  `Anon(reason)` / `Public(reason)` / `APIKey(scope)` 是每条路由的必填参数。
  装配末尾会把 gin 实际挂载的路由与声明做差集，`/api/` 下未声明的路由直接阻断启动。
- **鉴权判定在单一入口**（`middleware.AuthGate`）：逐请求按 `覆盖 ?? 代码默认` 解析档位，
  再决定要不要身份、身份来自用户令牌还是 API 密钥、要哪个权限点；两者都查不到则 403。
  档位可以由后台热改（`sys_route_policy`），写死的三类接口（匿名白名单、凭据维护、
  授权管理自身）在写入与读取两侧都会被过滤。
  匿名/公开档位也会尝试解析令牌并写入身份：公开接口因此能拿到"可选登录态"（登录态展示、
  资讯会员内容判定等），解析失败不拦截请求。分档与取舍见 [decisions.md #34](decisions.md)、[#35](decisions.md)、[#63](decisions.md)。
- 超级管理员（`role.code = super` 或 `user.is_super`）拥有 `*`，跳过所有权限点校验。
- 权限点在登录后随 `GET /auth/profile` 一次性下发给前端，前端用 `can('system:user:create')` 控制按钮显隐；
  **后端仍然逐接口校验**，前端隐藏只是体验优化。

### 4.3 权限缓存与失效

```
key = authz:user:<uid>:v<authz:version>   ttl = 5min
```

任何角色/菜单/用户角色变更都会 `INCR authz:version`，使**全量**用户权限缓存失效。
这比逐个删除 key 简单可靠，代价是变更后短暂回源（可接受）。

### 4.4 数据权限

角色上的 `data_scope` 决定可见数据范围，用户取所有角色中**最宽**的一档：

| 值 | 含义 | SQL 形态 |
| --- | --- | --- |
| 1 | 全部数据 | 无附加条件 |
| 2 | 本部门 | `dept_id = ?` |
| 3 | 本部门及以下 | `dept_id IN (递归子树)` |
| 4 | 仅本人 | `id = ?` |

实现见 `internal/modules/user/service.go` 的 `ResolveScope` / `deptSubtree`：先取部门全表在内存里递归，
避免递归 CTE 对 SQLite/MySQL 的方言依赖（部门规模通常在千级以内）。

### 4.5 自助注册

- **通用注册（`auth` 模块）**：`security.self_register_enabled` 默认关闭，可在管理端运行参数热开启。
  `POST /api/v1/auth/signup` 校验用户名格式、口令策略与用户名/邮箱唯一性（按 `LOWER(...)`），
  在事务内创建用户并绑定默认角色 `r_user`，成功直接签发会话与刷新 Cookie；
  开启 `security.captcha_enabled` 时要求图形验证码，入口纳入 `authEntryPaths` 独立限流。
- **邮箱/手机号注册（可选模块 `cnauth`）**：邮箱验证码走 `cn.email_register_enabled` 与
  `cn.email_domains` / `cn.email_allowlist` 白名单，`mail.provider=mock` 只把验证码写日志便于联调；
  短信注册与短信登录共用 `sms` 网关。是否提供注册页由 `/public/cn-config` 下发的开关决定。
- 两套注册互不依赖：不需要验证码依赖的产品可以只开通用注册；`tenon-msg` 两套都编入，
  纯内容中台场景把注册开关关掉即可。

---

## 5. 缓存体系

`cache.Cache` 是统一接口（Get/Set/Delete/Exists/Incr/Expire/TTL/Kind），三种实现：

| 实现 | 触发条件 | 特点 |
| --- | --- | --- |
| `redisCache` | `cache.type=redis` 或自动模式下 `redis.addr` 非空（或 `enabled: true`） | 多实例共享，分布式锁用 `SET NX` + Lua 释放 |
| `kvCache`（Cloudflare Workers KV） | `cache.type=cloudflare_kv` 或自动模式下 `cache.kv` 三项必填齐全 | REST API 跨实例共享；最终一致、TTL 最小 60s；无原子 Incr / 分布式锁 / 限流 |
| `localCache` | 未配置 Redis / KV 或 `cache.type=local` | 进程内 LRU（10 万条）+ 惰性过期，零依赖 |

上层不关心实现差异：`GetJSON/SetJSON/Remember/Lock` 对两者行为一致。
配置了地址却连不上时启动直接失败（`redis.optional: true` 才降级），避免"以为共享、
其实各存各的"。

限流与定时任务复用同一份缓存判断，不再单独配置：

| 能力 | local | redis |
| --- | --- | --- |
| 限流 | `x/time/rate` 进程内令牌桶 | Lua 原子令牌桶，多实例共享配额 |
| 定时任务 | 进程内互斥 + `running` 表 | `SET NX` 分布式锁，多实例只执行一份 |
| 验证码 / 登录失败计数 | 本实例有效 | 全实例共享 |

**注意**：多实例部署（K8s 多副本、微服务拆分）必须启用 Redis，否则验证码、登录失败
计数、权限缓存、限流配额、任务锁都不共享，表现为"有时登录状态丢失""验证码总提示
已过期""任务被执行 N 次"。

典型缓存键：

| 键 | TTL | 失效方式 |
| --- | --- | --- |
| `sess:<sid>` | 会话剩余时长 | 登出/踢人时删除 |
| `authz:user:<uid>:v<n>` | 5min | 版本号递增 |
| `dict:data` | 10min | 字典变更时删除 |
| `config:public` | 5min | 参数变更时删除 |
| `login:fail:<username>` | 锁定窗口 | 登录成功清零 |

---

## 6. 错误与响应

```json
{ "code": 0, "message": "success", "data": {}, "traceId": "..." }
```

- 业务码 = HTTP 状态码 × 100 + 序号：`40001` 参数校验、`40101` 令牌过期、`40900` 冲突、`50000` 内部错误。
- 全链路只抛 `*errs.Error`，`response.Fail` 统一渲染；未知错误降级为 500 且不泄露内部细节（详情写日志）。
- 参数校验错误额外带 `data` 字段的字段级明细，前端可直接标红。

---

## 7. 数据模型

| 表 | 说明 |
| --- | --- |
| `sys_user` | 用户（含部门、状态、TOTP 密钥、最后登录信息） |
| `sys_user_recovery_code` | 两步验证恢复码（HMAC 哈希、使用时间；不设软删除） |
| `sys_role` | 角色（编码、数据范围、内置标记） |
| `sys_user_role` | 用户-角色关联 |
| `sys_menu` | 菜单/按钮（类型、路由、权限点、排序、可见性） |
| `sys_role_menu` | 角色-菜单关联 |
| `sys_dept` | 部门树 |
| `sys_session` | 登录会话（设备、IP、过期、撤销） |
| `sys_dict_type` / `sys_dict_item` | 数据字典 |
| `sys_config` | 参数配置（`config_key` / `group_name` 避开 SQL 保留字） |
| `sys_notice` | 通知公告 |
| `sys_login_log` | 登录日志 |
| `sys_operation_log` | 操作日志（含请求/响应快照） |
| `sys_job` / `sys_job_log` | 定时任务与执行日志 |
| `sys_file` | 文件元数据（SHA256、大小、扩展名、路径） |
| `sys_message` | 站内信主体（标题、正文、类型、投递范围、来源引用） |
| `sys_message_recipient` | 收件记录（消息 × 用户，含已读时间；物理删除，不参与软删） |
| `sys_route_policy` | 接口鉴权档位的后台覆盖（热调整路由档位） |

可选模块与治理面按需建表，未编入对应模块时不会创建：

| 范围 | 表 |
| --- | --- |
| 系统与环境 | `sys_environment`、`sys_runtime_config`、`sys_user_oauth_binding`、`sys_api_key` |
| 会员与充值 | `sys_membership_level`（权益列表以 JSON 列存储）、`sys_user` 上的会员等级与起止时间字段（实时计算快照，不另建快照表）、`cn_recharge_order`、`cn_sms_code`、`cn_email_code`、`cn_payment_config` |
| 资讯内容 | `news_source`、`news_category`、`news_article`（含 `premium` 标记） |
| 流程引擎 | `wf_flow`、`wf_instance`、`wf_task`、`wf_record`、`wf_delegate` |
| 治理与集群 | `gov_revision`、`gov_service`、`gov_instance`、`gov_route`、`gov_release`、`gov_config_namespace`、`gov_config_item`（唯一索引 `namespace + env + key`）、`gov_command`、`gov_command_target`、`sys_cluster_node`、`sys_cluster_command`、`sys_cluster_command_target` |

所有业务表主键为 20 位雪花 ID（`Base.ID` 字符串），统一带 `created_at / updated_at / deleted_at`，
软删除由 GORM 自动处理，索引建在高频查询列（username/phone/status/dept_id 等）。

`sys_message_recipient` 是唯一的例外：它不嵌 `Base`、不做软删除。收件记录是"消息副本"而非业务实体，
用户删除即物理移除，既避免 `(message_id,user_id)` 唯一索引与软删标记冲突，也让收件箱查询只扫一张表。
撤回消息只改 `sys_message.status`，收件记录保留，因此发送记录里的送达/已读统计不会因撤回而归零。

---

## 8. 异步与后台

| 组件 | 实现 | 说明 |
| --- | --- | --- |
| 审计落库 | 内存 channel（容量 1024）+ worker 批量 100 条 / 1s | 队列满时丢弃并告警，绝不阻塞请求 |
| 定时任务 | robfig/cron v3 + `SkipIfStillRunning` | 手动执行与定时执行互斥，防重入 |
| 会话清理 | 内置任务 `session.cleanup`（每小时） | 回收已过期的登录会话 |
| 日志清理 | 内置任务 `log.cleanup`（每日 03:00） | 保留天数可配 |
| 事件总线 | `pkg/event`：进程内发布订阅，异步 worker + panic 隔离 + 队列满丢弃计数 | 解耦"业务写完"之后的副作用 |
| 停机 | HTTP → Jobs → Audit → 事件总线 → Cache → DB | 依次关闭，等待在途请求 |

---

### 事件总线

`event.Bus` 提供最小的发布订阅能力（`Subscribe` / `SubscribeSync` / `Publish` / `PublishSync`），
支持 `*` 通配订阅、异步 worker 池、panic 隔离、队列满丢弃计数。

当前内置订阅：`audit.operation` → `business_operations_total` 指标。扩展方式：

```go
bus.Subscribe("audit.operation", func(ctx context.Context, e event.Event) {
    op := e.Data.(middleware.OperationEvent)
    if op.Module == "用户管理" && op.Action == "新增用户" {
        // 发通知、同步到外部系统、刷新缓存……
    }
})
```

它只解决单进程解耦；跨进程、需要可靠投递请用 Kafka/RabbitMQ，不要把它当消息队列用。

## 9. 可观测

| 维度 | 手段 |
| --- | --- |
| 日志 | Zap JSON（stdout + 可选文件），RFC3339 时间、OTel Logs 字段名、Error 不采样、进程内脱敏；按大小/天数轮转压缩 |
| 审计 | 登录日志、操作日志、在线用户；管理台可查、可清理、可踢人 |
| 指标 | `http_requests_total`、`http_request_duration_seconds`、`http_inflight_requests`、`business_operations_total` |
| 探针 | `/healthz`（自身+DB+缓存）、`/readyz`（仅就绪依赖） |
| 运行时 | `GET /api/v1/monitor/system`：内存、GC、协程、连接池、缓存类型、路由数 |

---

## 10. 前端架构

控制台是独立的 Vue 3 单页应用，但**交付形态与后端强绑定**：

```
web/src  ──vite build──▶  web/dist  ──go:embed──▶  bin/tenon  ──▶  浏览器
   ↑                                                        ↑
 开发期（Node）                                        运行期（无 Node）
```

| 关注点 | 做法 | 原因 |
| --- | --- | --- |
| 交付 | 产物嵌进二进制 | 单文件部署，不用 nginx、不用担心静态资源版本错配 |
| 认证 | accessToken 放 localStorage，401 时单飞刷新 | 并发 401 只发一次 refresh，其余请求排队重放，避免刷新风暴 |
| 路由 | 模块自注册 + 后端菜单驱动导航 | 页面组件与权限解耦：菜单决定"能看到什么"，`v-perm` 决定"能点什么" |
| 模块 | `web/src/modules/<name>/` 自包含页面、路由、i18n | 与后端模块同名，删目录即删页面；路由表不再手写 |
| 裁剪 | `VITE_MODULES` 来自 `go run ./cmd/<产品> -print-modules` | 前后端同一份事实，未选模块的页面 chunk 不进产物 |
| 权限 | 后端下发 `perms`，前端缓存为 Set | 超管（`*`）短路判断，O(1) 查询 |
| 主题 | CSS 变量（`--brand-*` / `--ink-*`） | 换肤只改变量，不需要重建样式 |
| 子路径 | `VITE_BASE_PATH` → `base` / `import.meta.env.BASE_URL` | `server.web_dir` 启用外部用户端时，内置控制台挂 `/admin/`，需以 `VITE_BASE_PATH=/admin/` 构建 |
| 站点品牌 | 运行参数 `app.icon` + `/public/environment`、`/public/config` 下发 | 侧栏/登录页图标与 favicon 热切换，空值回退名称首字与内置 `/favicon.svg` |
| 分包 | vendor / element / 按页面懒加载 | 首屏只加载登录或仪表盘所需 chunk |

模块的目录布局、入口契约、增删步骤与已知边界见 [frontend-modules.md](frontend-modules.md)。
要点：模块名必须等于后端 `modulekit.Spec.Name`；路由守卫与菜单校验留在
`router/index.ts`，不下放到模块。

前端**不做**服务端渲染，也不需要：控制台在内网、无 SEO 需求，
SSR 只会把 Node 重新塞回运行时。

## 11. 三种形态的关系

| 形态 | 加载内容 | 典型用途 |
| --- | --- | --- |
| `mono` | 默认发行版的全部模块 + DB + 缓存 + 定时任务 | 中小项目、单机部署、私有化交付 |
| `gateway` | 无 DB、无业务模块，仅转发 + 静态资源 + 指标 | 统一入口、灰度、鉴权前置（可选） |
| `service` | 全部基础设施，仅暴露 `micro.modules` 指定的模块 | 拆分热点模块独立扩容 |

三者共用同一套中间件、错误模型与前端，业务代码零改动。详见 [microservices.md](microservices.md)。
服务注册、实例健康、动态路由与配置中心的设计见 [governance.md](governance.md)。

### 11.1 内置发行版

编译期裁剪由 `internal/distribution/<产品>` 的空白导入清单决定，`cmd/<产品>/main.go`
只调用 `bootstrap.Main`；前端通过 `-print-modules` 取同一份模块清单裁剪。共四个产品：

| 产品 | 产物 | 模块数 | 定位 |
| --- | --- | --- | --- |
| `tenon` | `bin/tenon` | 28 | 默认版：后台 + 运维 + 会员/资讯/服务治理/工作流 |
| `base` | `bin/tenon-base` | 20 | 基础版：只有后台管理与运维 |
| `gov` | `bin/tenon-gov` | 23 | 治理面：独立部署的控制面 |
| `msg` | `bin/tenon-msg` | 25 | 消息管理：内容中台 + 邮箱注册 + 会员/充值 |

模块与依赖闭包由 `make check-dist` / `make verify` 校验；产品配置、端口与库分别见
`configs/config*.yaml` 与 [config.md](config.md) 12.1 节。

### 11.2 配置分层

运行期配置按优先级叠加，前低后高：

1. 内置默认值；
2. 配置文件（`-config` 指定的 yaml）；
3. 环境变量（`TENON_*` 映射；未显式设置 `TENON_SERVER_PORT` 时标准 `PORT` 作为 `server.port` 兜底并覆盖配置文件）；
4. 本机管理端保存的运行参数（`sys_runtime_config`）；
5. 治理面配置中心下发的运行参数（`<service>.runtime` > 共享 `runtime`，按 `app.env` 叠加环境覆盖）。

运行参数按 1–5 的顺序叠加（低 → 高）；业务模块经 `configclient` 读取的配置中心配置
是另一条独立通道，按命名空间订阅快照（基础层 `config:<ns>` + 环境层 `config:<ns>@<env>`），
不与运行参数混用写入入口。运行参数覆盖只接受白名单内的强类型键，校验失败与白名单外的键
会被忽略并记警告，不会把服务改到不可启动；删除下发项后自动回落本机覆盖、再回落文件/环境变量。

---

## 12. 依赖装配与无状态

### 装配顺序

```
配置加载 → 日志 → 数据库（迁移/种子）→ 缓存 → 限流器 → 文件存储 → 邮件
        → 事件总线 → 业务服务 → 路由 → 无状态校验 → 启动
```

每个组件只在自己被配置时创建实例：未配 `mail.host` 就没有 Mailer，未配 `redis.addr`
就用进程内缓存。装配结果写入启动日志：

```json
{"msg":"依赖组件已装配","mode":"mono","instance":"tenon-1","db":"sqlite",
 "cache":"local","ratelimit":"local","storage":"local","mailer":"disabled"}
```

`/healthz` 返回 `database` / `cache` / `storage` 的实时状态，`/readyz` 在任一依赖不可用时
返回 503，可直接作为 K8s readiness 探针。

### 无状态判定

多实例形态下（`runtime.instances > 1` 或 `micro.mode=service`），启动时检查仍留在单机上的状态：

| 检查项 | 影响 | 解决 |
| --- | --- | --- |
| `cache=local` | 验证码、失败计数、限流、任务锁不共享 | 配置 `redis.addr` 或 `cache.kv`；分布式锁/限流仍要求 Redis |
| `ratelimit=local` | 每个实例各放行一份配额 | 同上 |
| `storage=local` | 其它实例读不到上传文件 | 配置 `storage.s3` 或 `storage.r2` |
| `db=sqlite` | 多实例并发写锁库 | 换 MySQL / PostgreSQL |

`runtime.stateless=auto` 仅打印 Warn，`strict` 直接拒绝启动（适合部署流水线做门禁），
`off` 跳过检查。单实例 `mono` 不触发，保持零依赖开箱即用。

### 无状态的前提

- 会话与令牌状态在数据库（`sys_session`），任何实例都能校验；JWT 本身自包含。
- 进程内只保存可丢失的派生数据（权限缓存、字典缓存），且都有 TTL 或版本号失效。
- 定时任务通过 Redis 锁抢占，实例数量变化不影响执行次数。
- 上传文件写对象存储，下载走 API（带权限校验），不依赖本地路径。

> `db.auto_migrate` 在多实例下会并发执行。生产建议关闭它，在发布流程中用单独一步
> 执行迁移，再滚动更新实例。

---

## 13. 设计与架构的教训

> 与 [decisions.md](decisions.md) 的分工：那里记**单个取舍**（这件事为什么这样选），这里记
> **横向的判断错误**（下次设计时该注意什么）。与 [development.md 11.1](development.md#111-反复出现的六类错误)
> 的分工：那里是**实现层**的六类错误，这里是**结构与边界**上的教训。
>
> 每条都附本项目的现场证据，不是通用建议。

### 13.1　公用能力存在，不等于会被使用

`pkg/utils` 早就有 `MaskPhone` / `MaskEmail` / `MaskSecret`，而 user、system、recharge 三个模块
各自写了一份脱敏。库放在"对的位置"没有用——**发现成本高于重写成本时，人一定选择重写**。

做法：公用能力要有索引（[development.md 8.3](development.md) 那张「需求 → 用哪个 → 之前重复过什么」），
判据写成"两处出现超过 3 行相同逻辑就是公用能力"。索引比规范有效，因为它出现在"我正在写这个"
的那一刻。

### 13.2　同一事实有两个来源，必然漂移

公开写入口既挂在路由上，又要在中间件的 `publicWritePaths` 里登记一行；漏登记不报错，只静默
降级。同类：分页形状同时由 `response.PageOK` 与页面手拼 `gin.H` 定义；指标标签同时由服务端
白名单和调用方传的 `name` 决定。

做法：信息放在它产生的地方（路由声明处标记 `PublicWrite`），消费方去读。判断方法很简单——
**改一个东西要改两个文件，这两个文件就是同一事实的两个来源**。

### 13.3　复用不是"能塞就塞"

第三方调用（短信、支付、OAuth）需要超时与链路，`pkg/client` 已经有。但它同时假设服务发现、
熔断与统一响应体——硬塞进去，外部调用就要被迫承受内部服务的假设（响应必须是 JSON、失败要
换实例重试）。

做法：抽**更小的公共件**让两边各自组合。`telemetry.InjectTrace` 只做链路注入，`pkg/client`
（内部服务）与 `pkg/httpc`（外部厂商）各自调用它。**复用的正确粒度是"一件事"，不是"一类事"。**

### 13.4　按模块切目录不等于分层

`internal/modules/*` 的边界是干净的（30 个模块之间零直接 import，由 `make check-arch` 强制），但每个模块内部曾是
一个 1200 行的 `service.go`，挂 40 多个方法。目录结构会给人"已经分层"的错觉。

做法：分层看的是**变化原因**——登录失败策略变、会话机制变、TOTP 机制变是三种不同的原因，
就该是 `login.go` / `session.go` / `totp.go`。反向约束同样重要：`migrations.go` 488 行是线性
DDL 序列、`seed.go` 204 行是数据清单，拆开反而看不出顺序。**规模大不等于该拆，变化原因多才该拆。**

### 13.5　横切关注点必须挂在入口

日志、指标、限流、审计、埋点、链路如果要求"每个模块自己调"，一定会漏。现在的做法是在
`e.Use` 与路由组上统一挂载，模块只声明 `Authed` / `Public`；业务指标从 `audit.operation`
事件派生——模块不需要知道指标存在，指标也有数据。

做法：横切的东西放在"所有请求必经之路"，不放在"每个调用点"。验证标准：**新增一个模块，
什么都不做，`/metrics` 里就应该有它的流量**。

### 13.6　降级路径是设计的一部分，不是异常处理

`localStorage` 在无痕模式下抛异常 → "登录成功但下一次请求没令牌"；`navigator.clipboard`
在 HTTP 下是 `undefined` → 点复制没反应；限流器故障时若拒绝所有请求，一次缓存抖动会放大成
全站不可用。

做法：每个跨边界调用都要回答"它挂了怎么办"，并把答案写进代码——存储退内存、复制退
`execCommand`、限流器故障放行、随机源故障退时间戳。**没有回答这个问题的调用，是没设计完的调用。**

### 13.7　迁移要么一次切完，要么别开始

指标名从 `tenon_http_*` 换到 semconv 时没有保留旧名。保留会让两套事实长期并存：看板两套、
告警两套，排查时先要判断哪套可信，最终没人知道哪套是对的。

例外同样重要：RFC 7807 那次**保留**了 `code` / `message`。因为那不是同一事实的两份，是
**两个消费方**（自家前端读数字码，标准客户端读 `type` / `status`）。

做法：区分标准——**同一事实的两份 → 删一份；不同消费方的两份 → 可以并存，但必须在文档里
写清谁读哪个。**

### 13.8　能自动化的约束不要写成规范

`pkg` 签名快照拦住了本不该导出的 `IsTraceID`；路由策略快照在接口改分页后立刻变红（快照只剩
第一页）；`check-docs` 保证 README 的数字与代码一致。这些如果只写在 CONTRIBUTING 里"请注意"，
一条都不会生效。

做法：约束的强度等于"违反时能不能自动发现"。能写成脚本的写脚本（`make check-arch` 四条规则、
四处快照），不能的才写规范，并说明为什么不能。

### 13.9　抽象的成本按回归面算，不按干净程度算

`response.OK(c, gin.H{...})` 106 处，改成具名 DTO 能让字段名有编译期约束，但要同时改 106 处
后端、对应前端类型与接口测试。`usePagedList` 抽出来了，但只接一个页面——改 19 个页面的回归面
远大于收益。

做法：收益是"以后少犯错"，成本是"现在要改 N 处且测试网薄"，两者不在一个时间尺度上，决定时
看后者。**增量迁移（动到哪个改哪个）通常比一次性重写正确**，前提是有范式、有测试、有文档。

### 13.10　共享的可变全局状态是装配复杂度的源头

Prometheus 注册表是进程级全局的，`RegisterDBPool` 每次启动都 `MustRegister`，测试里第二个
实例直接 panic。同类：路由注册表、`zap.ReplaceGlobals`、`config.OnChange` 的回调列表。

做法：凡是"全局只能有一次"的东西，都按"可能被调用多次"写（`sync.Once` + 可替换引用）。
判据是"重复构造会不会炸"，不是"生产会不会重复"。

### 13.11　测试优先级按错误传播距离排，不按模块重要性排

`middleware` 影响每个请求，长期只有 36.5% 覆盖；20 个列表页零页面测试。它们都不是"核心
业务模块"，但都是**错误传播距离最长**的地方——一个 CORS 配错影响全站，一个分页竞态影响
所有列表。

做法：按"错了会影响多少地方"排序。补到 72.7% 之后，`/metrics` 鉴权、超时兜底、审计脱敏
这些原本没有任何断言的行为才第一次被验证。

### 13.12　构建期与运行期各有事实，不要在错误的阶段校验

模块集合有两个合法来源：编译期决定"哪些代码在二进制里"，运行期 `modules.enabled` 决定
"这次部署开哪些"。拿编译期清单去校验运行期启用集合，会把合法配置误判成故障；只校验编译期，
又会让运行期关掉的页面继续调用 404 接口。

做法：把两个阶段分开验证——`dist/modules.json` 对 `modulekit.All()`（编译期），
`/public/modules` 返回 `reg.Enabled`（运行期）。前端以运行期为准，构建期清单只用于减少产物
体积和请求失败时的降级。**校验对象选错阶段，比不校验更糟。**

---

## 14. 架构审视与演进优化路线

当前架构在「单机零依赖 / 小集群私有化交付」目标域内已具备完整闭环。但在沿着**单体 → 网关 → 多副本集群 → 领域服务**演进时，源码核验（基线 `1903ec5`）识别出三类亟待按优先级收敛的结构性问题：

| 优先级 | 关键方向 | 核心风险 / 收益 |
| --- | --- | --- |
| **P0（安全与并发缺陷）** | 网关剥离 `X-Internal-Token` 并隔离注册接口、治理快照按分区最小权限裁剪、配置热更改用 `atomic.Pointer[Config]`、修复 `localCache.Incr` 无界 Map/过期失真与 `localLimiter` 容量封顶 | 阻断公网经网关接管服务目录与明文密钥落盘，消除热更 Data Race 与单机 OOM |
| **P1（多副本与边界加固）** | 补齐 `server.trusted_proxies` 环境变量绑定并挂载网关边缘限流、`govserver.Build` 灰度桶共享缓存、收敛四套异构跨实例同步并支持控制面多副本、`migrate/seed` 互斥锁、治理跨模块 `model.*` 直查并明晰 `service` 分库边界 | 支撑真正的 K8s 多副本高可用、修复网关后单 IP 坍缩、消除裁剪后缺表静默报错 |
| **P2（性能与工程契约）** | 工作台缓存与按天分桶计数、恢复 `web/dist/.gitkeep` 跟踪与文档数字对齐、强合规审计丢弃指标与背压、渐进式具名响应 DTO 与聚合 API 例外收敛 | 降低十万级日志内存开销、保证新克隆即可编译测试、补齐 OpenAPI 真实响应 Schema |

完整的现场代码证据、攻击/触发链路、详细改造方案、涉及文件、验收标准与分期路线见 [架构审视与演进优化路线](architecture-roadmap.md)。
