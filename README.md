# Tenon · 企业服务端基础框架

面向中小企业的 Go 服务端底座：**一套代码，三种形态**（单体 / 网关 / 领域服务）。
内置 RBAC 权限、数据权限、审计日志、定时任务、文件、字典、参数、公告、在线用户、系统监控，
自带管理控制台，编译即得单二进制，开箱可用。

```
┌──────────────────────────────────────────────────────────────┐
│  管理控制台（Vue 3 + Element Plus，构建后 //go:embed）         │
├──────────────────────────────────────────────────────────────┤
│  中间件  Inflight → Recovery → Trace → AccessLog → CORS →    │
│          安全头 → BodyLimit → Metrics → AuthGate → 限流 →审计│
├──────────────────────────────────────────────────────────────┤
│  30 个可装配模块：auth  user  role  menu  dept  dict  config │
│  notice  audit  job  file  dashboard  monitor  membership    │
│  news  apikey  cnauth  recharge  registry  route  govconfig …│
│  发行版：tenon（默认28）/ tenon-base / tenon-gov / tenon-msg │
├──────────────────────────────────────────────────────────────┤
│  platform  config · logger · database · cache · authn · authz│
│            crypto · idgen · httpx · routekit · modulekit     │
└──────────────────────────────────────────────────────────────┘
    Gin · GORM · Viper · Zap · go-redis · cron · excelize / Vue 3 · Vite · Element Plus
```

![管理控制台](docs/images/dashboard.png)

---

## 1. 为什么是它

| 维度 | 做法 | 收益 |
| --- | --- | --- |
| 资源占用 | 单二进制、纯 Go SQLite 驱动（零 CGO）、静态资源内嵌 | 空闲进程约 **26MB** 内存、**18** 个 goroutine |
| 请求速度 | 权限点/字典/参数短时缓存、批量填充避免 N+1、预编译语句 | 列表接口约 **0.45ms**（SQLite，单核） |
| 日志记录全 | Zap JSON 结构化日志 + 访问日志 + 慢请求 + 操作审计 + 登录日志 | 可落到 ELK/Loki，按 traceId 串联 |
| 业务覆盖 | 30 个可装配模块、234 条 REST 接口、39 个控制台页面、6 个内置任务执行器 | 覆盖中小企业通用后台需求 |
| 上线保障 | 版本化迁移与回滚、定时备份与校验恢复、Swagger 自动接口文档 | 发布流程可控，不靠手写脚本 |
| 部署弹性 | `mono` / `gateway` / `service` 三种形态同一份代码 | 从 1 台机器平滑演进到微服务 |
| 升级切换 | 控制面按版本加权分流 + 进程两阶段终止排空 | 灰度放量、秒级回滚，在途请求不中断 |

**所有能力都基于成熟组件**：HTTP 用 Gin、ORM 用 GORM、配置用 Viper、日志用 Zap + lumberjack、
缓存用 go-redis、任务用 robfig/cron、JWT 用 golang-jwt、校验用 validator、Excel 用 excelize、
熔断用 sony/gobreaker、指标用 Prometheus client、**迁移用 goose、OAuth2 用 golang.org/x/oauth2、
接口文档用 swaggo/swag**。框架只做**装配与约定**，不重复造轮子。

### 事实基线

<!-- stats:begin -->
| 指标 | 数值 |
| --- | --- |
| 可装配模块 | 30 |
| 默认发行版模块 | 28 |
| Base 发行版模块 | 20 |
| 治理面发行版模块 | 23 |
| 消息发行版模块 | 25 |
| REST 接口 | 234 |
| 控制台页面 | 39 |
<!-- stats:end -->

这七行不靠手写维护：`scripts/check_docs.py` 从模块注册表、产品装配结果、
接口鉴权快照与前端页面目录重新计算后逐行比对，不一致时 `make verify` 直接失败。
改代码的人同步这七行即可，不需要在正文里到处找数字。

---

## 2. 30 秒跑起来

```bash
# 依赖：Go 1.26+，以及 pnpm（仅构建前端时用，运行时不需要 Node）
make build            # 先 pnpm build 产出 web/dist，再编译；产物 bin/tenon 约 64MB（含内嵌前端）
./bin/tenon            # 默认读取 configs/config.yaml
```

打开 <http://localhost:9000>，默认账号 **admin / Admin@123456**（首次启动自动建表并写入演示数据）。

> 这组账号只在 `dev` / `test` 生效。`prod` 下 seed 不写固定口令：优先用
> `TENON_ADMIN_PASSWORD`，未配置则生成 24 位随机口令写到 `0600` 文件
> （`TENON_ADMIN_PASSWORD_FILE` 可指定路径），并**不创建 demo 账号**。

```bash
# 或直接运行（需先 make web 产出 dist，否则界面 404）
go run ./cmd/tenon -config configs/config.yaml

# 三种形态
./bin/tenon -mode mono       # 单体（默认）：一个进程装下全部
./bin/tenon -mode gateway    # 网关：只转发，不连数据库
./bin/tenon -mode service    # 领域服务：按 modules 裁剪接口
```

另有三个内置裁剪发行版（各自独立配置与库）：`tenon-base`（后台基础）、
`tenon-gov`（独立治理面）、`tenon-msg`（内容 + 用户运营）。用法见下方「常用命令」。

运维与扩展能力开箱可用：

```bash
# 版本化迁移（默认启动自动执行；生产可设为 migration.mode: off 后由流水线执行）
./bin/tenon -config configs/config.yaml migrate status
./bin/tenon -config configs/config.yaml migrate up
./bin/tenon -config configs/config.yaml migrate down      # 回滚一个版本

# 备份与恢复（另有定时任务 db.backup 与「运维中心 → 备份与迁移」页面）
./bin/tenon -config configs/config.yaml backup                        # tar 容器：数据库 + files/ 文件资产
./bin/tenon -config configs/config.yaml restore --dry-run <备份文件>  # 只看计划，不改文件
./bin/tenon -config configs/config.yaml restore <备份文件>            # SQLite 需先停服
./bin/tenon -config configs/config.yaml backup-prune --dry-run        # GFS 保留策略演练

# 自动接口文档：dev 环境默认开启，打开 http://localhost:9000/docs/
make swag-install && make docs                              # 重新生成 OpenAPI 描述

# 配置化第三方登录：复制 configs/config.oauth.example.yaml 中的 oauth 段即可新增渠道
```

> 生产环境务必替换 `jwt.secret`（≥32 位）与 `security.internal_token`；
> `app.env=prod` 时框架会拒绝使用内置默认密钥启动。

---

## 3. 功能清单

| 分类 | 能力 |
| --- | --- |
| 认证 | 账号密码登录、图形验证码、JWT 双令牌（access 2h / refresh 7d）、令牌轮换、单点登录开关、登录失败锁定、两步验证（TOTP 扫码绑定、10 个一次性恢复码、管理员重置）、会话管理（踢下线）；通用账号自助注册（`POST /api/v1/auth/signup`，默认关闭，可热开启，支持图形验证码） |
| 授权 | RBAC（用户-角色-菜单）、按钮级权限点（`system:user:create`）、通配符超级管理员、权限缓存 + 版本号整体失效 |
| 接口鉴权 | 路由注册时声明鉴权档位（强制匿名 / 公开 / 登录即可 / 权限点 / 仅密钥），装配末尾做差集校验，`/api/` 下未声明的路由阻断启动；后台可按接口热调档位并恢复默认，匿名白名单、凭据维护、授权管理三类写死 |
| 数据权限 | 全部 / 本部门 / 本部门及以下 / 仅本人，按角色取最大范围 |
| 组织 | 无限级部门树、负责人、成员数统计、防环校验 |
| 用户 | 增删改查、状态启停、重置密码、分配角色、手机号脱敏、Excel 导入 / 导出（含失败明细）、批量删除 |
| 会员 | 多等级配置（名称/权重/标识色/默认时长）、等级权益键值对、开通/续费/取消、永久或指定到期日、到期自动降级、用户侧权益展示、按会员状态筛选、权益中间件 |
| 对外接入 | API 密钥（服务端 / 客户端两类）、scope 与 RBAC 同构、IP 网段白名单、独立速率与日配额、一键轮换、签发时仅回显一次明文 |
| 资讯（内容中台） | 爬虫批量推送、来源与分类白名单校验、外部 ID 与内容指纹双去重、7 天滚动清理、游标分页、按分类/来源/时间/关键词检索、开放读接口、分类与来源图标随元数据下发、正文格式标记（plain / markdown / html）、高级内容按会员权益 `news.premium` 控制（附带免费历史窗口）。命中产品：`tenon`、`tenon-msg` |
| 自助注册与短信登录（可选模块 `cnauth`） | 邮箱注册（验证码 + 域名/白名单，`mail.provider` 支持 smtp / mock）、手机号注册、短信验证码登录、找回密码，复用统一会话与登录日志；短信网关支持 mock / aliyun / tencent。默认发行版不含，`tenon-msg` 已收录；通用自助注册（用户名/邮箱 + 口令）在 `auth` 模块，由 `security.self_register_enabled` 控制 |
| 会员充值（可选模块 `recharge`） | 会员等级售价、充值下单、微信支付 V2 Native 扫码与支付宝电脑网站支付、回调验签幂等、订单查询与关闭、管理端支付配置（密钥加密入库）。默认发行版不含，`tenon-msg` 已收录 |
| 服务治理（可选模块） | 服务目录与实例心跳、动态路由（Host / 前缀 / Header / Query 条件，支持整站反代与按版本平滑加权分流）、配置中心（命名空间 × 环境发布与回滚，支持运行参数下发）、集群节点批量重启 / 配置重载；独立发行版 `tenon-gov` 可单独运营 |
| 角色 | 数据范围、菜单授权、内置角色保护 |
| 菜单 | 目录/菜单/按钮三级、导航树、权限点自动收集、拖拽排序字段 |
| 字典 | 字典类型 + 字典项、前端 `PublicData` 一次性拉取、10 分钟缓存 |
| 参数 | 分组键值配置、公开参数（登录页可读）、敏感值加密展示 |
| 配置中心（可选接入） | 治理面按命名空间管理业务配置并发布（支持按环境覆盖、运行参数下发），服务通过可选 `configclient` 模块/SDK 接入，按 global/service 作用域过滤并热更新；不接入时服务使用本地配置文件与运行参数独立运行 |
| 公告 | 通知/公告/预警、置顶、发布状态 |
| 环境标识 | 本环境名称与主题色（顶部色带 + 强调色）、可跳转环境清单（名称/IP/端口/配色）、页头一键切换；清单只存在数据库（`sys_environment`），在「环境设置」页维护；身份由 `app.env` 决定，本环境的端口与协议取自 `server` 配置，跨环境整站跳转 |
| 外观 | 主题色（选一个基色，七级色阶与 Element Plus 主色阶运行时派生）、侧栏与顶栏四种风格（随界面/深色/主题色/自定义底色，文字与选中态按亮度自动配色）、圆角三档、深色/灰色/色弱；站点图标（运行参数 `app.icon`，可上传或填 URL，侧栏/登录页/favicon 热生效，空值回退名称首字与内置图标）；两层配置：管理员可把一套外观设为**系统默认**（登录页也生效），个人可各自覆盖，优先级 个人 > 系统默认 > 环境色 > 出厂色；环境色仍保留在徽标与顶部色带 |
| 消息 | 站内信收件箱、未读数轮询、已读回执、全员/角色/指定用户投递、撤回、公告发布自动同步 |
| 审计 | 登录日志、操作日志（请求/响应体脱敏截断）、在线用户、批量异步落库、自动清理 |
| 任务 | cron 表达式、跳过并发执行、启用停用、手动触发、执行日志、防重入、Redis 分布式锁（多实例只跑一份） |
| 文件 | 上传（扩展名白名单 + 大小限制 + SHA256 + 按日期分目录）、下载、列表、删除；本地磁盘与 MinIO/OSS/S3/COS 自动切换 |
| 监控 | 运行时/内存/GC/协程、数据库连接池、缓存与存储类型、路由清单、`/healthz` `/readyz` `/metrics` |
| 依赖装配 | 数据库 SQLite→MySQL/PostgreSQL、缓存本地→Redis、存储本地→对象存储、邮件 SMTP、限流与任务锁随缓存自动切换，全部按配置自动激活 |
| 无状态 | 多实例校验（`runtime.stateless`）、共享会话、分布式限流与任务锁、对象存储，可直接横向扩容 |
| 框架 | 统一响应、统一错误码、参数校验中文化、分页/排序/过滤白名单、限流、CORS、安全响应头、优雅停机、配置热更新、进程内事件总线 |

---

## 4. 目录结构

```
.
├── cmd/                     # 入口：tenon（默认）/ tenon-base / tenon-gov / tenon-msg
├── configs/                 # 各产品与形态配置样例（含 base / gov / msg / gateway / service / cn）
├── internal/
│   ├── bootstrap/           # 装配：配置 → 日志 → 数据库 → 缓存 → 模块 → 路由 → 生命周期
│   ├── distribution/        # 产品清单：tenon / base / gov / msg（空白导入决定编入哪些模块）
│   ├── router/              # 路由注册，按模块拆分，支持模块裁剪与外部前端托管
│   ├── middleware/          # trace/日志/恢复/CORS/限流/审计/指标/AuthGate 鉴权
│   ├── micro/               # 网关：前缀与 Host 路由 + 服务发现 + 按版本分流 + 重试 + 熔断
│   ├── model/               # GORM 模型（用户/角色/菜单/部门/字典/参数/日志/任务/文件/消息/会员/资讯/治理）
│   ├── modules/             # 30 个可装配模块，统一 service.go + handler.go（大模块按用例拆同包文件）
│   └── platform/            # 基础设施：config logger database cache authn authz crypto idgen httpx routekit modulekit…
├── pkg/                     # 通用库：errs response query utils event client discovery gov version
├── web/                     # 管理控制台：Vue 3 + TS + Element Plus + Vite
│   ├── src/                 #   api / components / layouts / pages / router / stores / styles
│   ├── dist/                #   构建产物，由 //go:embed all:dist 打入二进制
│   └── embed.go
├── deploy/                  # Dockerfile 由根目录提供；compose 与 K8s 清单在 deploy/
├── docs/                    # 架构、配置、API、部署、微服务、治理、二次开发
└── test/                    # 端到端集成测试与基准测试
```

---

## 5. 一个请求的生命周期

```
Client
  → Inflight（在途计数，停机时据此判断"活干完了没有"）
  → Recovery（panic 兜底）
  → i18n（语言协商）
  → Trace（生成/复用 X-Trace-Id，写入日志与响应头）
  → AccessLog（方法/路径/状态/耗时/字节/IP/UA，慢请求 Warn）
  → CORS / SecurityHeaders / BodyLimit / Metrics
  → 路由组分流：
      /api/v1 公开组      AuthGate（匿名/公开档位可附带可选登录身份）→ 认证入口限流 → 动态限流
      /api/v1 登录后组    AuthGate（用户 RBAC / 密钥 scope / 超管放行）→ 强制改密 →
                          动态限流 → Audit（SkipAudit 可跳过）→ Handler
      /api/open/v1        AuthGate → 动态限流 → Handler
  → Handler → Service（数据权限过滤 / 事务 / 缓存）
  → response.OK/PageOK（{code,message,data,traceId}）
```

---

## 6. 常用命令

```bash
make build      # 编译当前平台
make build-all  # 交叉编译 linux/darwin/windows
make verify     # 提交前：lint + vet + 架构约束 + 文档数字 + 单测 + 集成 + 前端测试
make verify-full # 发版前：全量测试（含 -race）+ 覆盖率棘轮
make test       # 全量测试（含 -race）
make bench      # 基准测试
make dev        # debug 模式运行
make docker     # 构建镜像
make compose    # MySQL + Redis + Tenon 一键编排
make modules               # 列出可组装的模块与依赖（+ 表示默认产品不含）
make check-dist            # 校验每个产品的模块依赖闭包
make build-products        # 编译全部产品
make dist-base             # Base 发行版：只要后台管理基础功能，产物 bin/tenon-base
make dist-gov              # 治理面发行版：Base + 注册发现/动态路由/配置中心/集群协同，产物 bin/tenon-gov
make dist-msg              # 消息管理发行版：内容中台（资讯推送/查询 + 开放密钥）+ 邮箱注册 + 会员/充值，产物 bin/tenon-msg
make dist                  # 全部产品构建（每个各自裁剪前端后回到全量）
make help       # 查看全部目标
```

### Base 发行版

`make dist-base` 产出 `bin/tenon-base`，只含后台管理基础能力：

| 范围 | 模块 |
| --- | --- |
| 人员与权限 | `auth` `user` `role` `dept` `menu` |
| 字典与参数 | `dict` `config` `configcenter` `configclient` |
| 消息 | `message` `notice` |
| 基础运维 | `audit` `monitor` `job` `file` `maintenance` `cacheadmin` `routemanage` |
| 工作台 | `dashboard` |

共 20 个模块（默认发行版 28 个模块）。不进 Base 二进制的模块：
`news`（资讯）、`membership`（会员）、`recharge`（充值）、`cnauth`（自助注册与短信登录）、
`apikey`（开放密钥）、`cluster`（集群协同）、`flow`（工作流）、
`registry`/`route`/`govconfig`（服务治理）。

前端同步裁剪：`make dist-base` 把该产品实际装配的模块名（`-print-modules` 的输出）
传给前端，未列模块的页面不会生成 chunk，直接访问这些路径落到 404。页面判断"某个
可选能力在不在"统一用 `hasModule('<模块名>')`，与后端起于同一份清单，没有第二套
发行版开关。构建结束后脚本会把 `web/dist` 恢复成完整版前端，避免与 `bin/tenon` 不一致。

运行 Base 用独立配置与独立库，避免和默认发行版互相改写菜单状态：

```bash
./bin/tenon-base -config configs/config.base.yaml   # 端口 9010，库 data/base.db
./bin/tenon-base -version                           # Tenon Base 1.0.0 (dev ...)
```

### 治理面发行版

`make dist-gov` 产出 `bin/tenon-gov`，是一台可以独立部署、独立运营的治理控制台：
Base 的全部后台能力（登录、用户、角色、菜单、审计、任务、备份、文件）都在，
再加上服务治理与集群协同模块。

| 范围 | 模块 |
| --- | --- |
| 后台基础 | 与 Base 相同，但**不含 `routemanage`**（静态路由清单，已被动态路由取代） |
| 注册发现 | `registry` |
| 动态路由 | `route` |
| 配置中心 | `govconfig`（集中配置：按命名空间与服务下发）、`configclient`（服务侧可选接入 SDK）、`configcenter`（本进程运行参数） |
| 集群协同 | `cluster`（节点心跳、批量重启与配置重载） |

共 23 个模块。相比 Base 多出 `cluster`、`govconfig`、`registry`、`route`，少掉 `routemanage`。
业务模块（资讯、会员、充值、自助注册、开放密钥、工作流）一个都不进二进制，对应接口直接 404。

它自带一套独立的库与端口，与被治理的业务系统互不影响：

```bash
export TENON_MASTER_KEY='<32 位以上随机串>'          # 不配则配置中心无法保存加密项
./bin/tenon-gov -config configs/config.gov.yaml      # 端口 9020，库 data/tenon-gov.db
./bin/tenon-gov -version                             # Tenon Gov 1.0.0 (dev ...)
```

启动后打开 `http://127.0.0.1:9020`，「服务治理」下有服务目录、动态路由、发布记录、
配置中心四项。控制面会把自身登记为 `tenon-gov` 实例（`gov.self_service` 控制），
所以空库启动也能立刻在服务目录里看到自己，而不是一个不存在的 `tenon-core`。

数据面（网关 / 领域服务）按 `gov.control_url` 指向这台进程即可：

```yaml
gov:
  enabled: true
  control_url: "http://127.0.0.1:9020"
  service_name: "tenon-gateway"
```

服务实例接入后按 `gov.service_name` 归组；`configclient` 模块（已随各发行版编入）自动
从控制面快照读取本服务的业务配置，业务模块可通过 `modulekit.TokenConfigClient` 读取并订阅
变更。配置项按「命名空间 × 环境」发布（基础层 + 环境覆盖层），客户端按 `app.env` 叠加；
共享命名空间 `runtime` 与 `<service>.runtime` 还可下发运行参数覆盖，优先级为
专属命名空间 > 共享 `runtime` > 本机管理端覆盖 > 配置文件/环境变量 > 默认值。
不配置 `gov.control_url` 或 `modules.enabled` 去掉 `configclient` 时，服务不连接任何
配置中心，使用本地配置文件与运行参数独立运行。

动态路由支持 `Host`（含通配子域）、前缀、Header、Query 条件与按版本权重分流；
单机多项目场景可用一条 `host=项目域名, prefix=/` 规则把整站请求（页面、静态资源、
`/api/v1`）反代给对应项目，详见 [docs/deploy.md](docs/deploy.md) §2.2。

治理面本身是控制面，`gov.enabled` 保持 `false`——它不需要订阅自己。

### 消息管理发行版

`make dist-msg` 产出 `bin/tenon-msg`，是独立运行的消息管理系统，也是唯一的「内容 + 用户运营」发行版：
外部爬虫通过开放接口推送消息，端侧应用通过开放读接口拉取，用户支持邮箱注册、会员等级与充值，
并带后台管理基础能力。只做内容中台时用同一个二进制，把 `cn.register_enabled` 等注册开关关掉即可。

| 范围 | 模块 |
| --- | --- |
| 后台基础 | 与 Base 相同（含 `routemanage`） |
| 消息内容 | `news`（数据源、分类、文章/消息、推送、检索、上下架、清理）、`apikey` |
| 用户运营 | `cnauth`（邮箱注册，短信留待后续）、`membership`（会员等级/权益）、`recharge`（充值订单/支付） |

```bash
./bin/tenon-msg -config configs/config.msg.yaml   # 端口 9040，库 data/msg.db
```

配置默认打开 `cn.register_enabled` 与 `cn.email_register_enabled`，用 `cn.email_domains`
/ `cn.email_allowlist` 限定可注册的邮箱，`mail.provider: mock` 仅用于本地联调（验证码写日志）。
高级内容默认关闭，可在运行参数开启 `news.premium`，带 `premium` 标记的消息详情仅对拥有
`news.premium` 会员权益的用户开放（`news.free_window_days` 可限制非会员可见的历史窗口）。

#### 内容推送与拉取

内容能力全部在 `news` + `apikey` 模块里，`tenon-msg` 写入口走 API 密钥（`X-API-Key`），
读接口默认公开（`routekit.Public`），需要收紧时在后台「路由管理」改为 `api_key`
（此时读接口同样校验 `news:read` scope）：

```bash
# 推送：幂等，可订正。同一个 externalId 的内容指纹变了就覆盖，没变算重复。
curl -X POST http://127.0.0.1:9040/api/open/v1/news/batch \
  -H "X-API-Key: $KEY" -H 'Content-Type: application/json' \
  -d '{"source":"wire","items":[{"externalId":"a-1","title":"标题","content":"## 小标题\n\n正文","format":"markdown","category":"tech"}]}'
# → {"received":1,"accepted":1,"updated":0,"duplicate":0,...}

# 查询：游标分页，只返回已上架，强制保留窗口。默认公开，无需密钥；收紧为 api_key 后需带密钥。
curl "http://127.0.0.1:9040/api/open/v1/news?limit=20&category=tech&keyword=芯片"
```

正文格式由 `format` 标注，消费端据此渲染：

| 取值 | 含义 | 客户端处理 |
| --- | --- | --- |
| `plain`（缺省） | 纯文本 | 原样显示，换行即分段 |
| `markdown` | Markdown 源码 | 用 Markdown 渲染器输出 |
| `html` | 富文本 HTML 片段 | 净化后按 HTML 渲染 |

服务端不转换格式：转换有损（表格、脚注、代码语言标签都会丢），存原文 + 标记是唯一不丢信息的做法。
字数与自动摘要一律按**剥离标记后的文字**计算，所以 markdown 稿的摘要不会以 `#` 开头、字数也不会虚高。
老爬虫不传 `format` 时按 `plain` 收，升级不需要同步改上游。

管理端编辑器按格式切换：纯文本文本域、Markdown 编辑器（md-editor-v3，实时预览）、
富文本编辑器（tiptap，所见即所得）。切换格式**不自动转换正文**，只改解释方式。

三条容易踩的语义：

1. **下架不会被重推复活**。运营下架后上游再推同一 `externalId`，内容会更新、状态保持下架；
   下架条目的开放详情返回 404，不是"列表里看不到但能按 ID 读到全文"。
2. **订正单独计数**。`updated` 与 `accepted` 分开，上游能分辨自己推的是增量还是订正。
3. **保留窗口双向生效**。早于 `news.retention_days` 的条目推送时直接计入 `expired`
   不入库——补历史数据时会表现为"推了但没进去"，需要先调大窗口。

---

## 7. 蓝绿与灰度切换

升级服务不必停机，也不必一次全切：把新版本注册进来，按比例给流量，观察没问题再
把旧版本摘掉。整个过程只改一份规则、点一次发布，网关秒级生效，不用重启任何进程。

以 `order-svc` 从 `v1` 升到 `v2` 为例：

| 步骤 | 做什么 | 结果 |
| --- | --- | --- |
| ① 发实例 | 新进程注册时自报 `version: v2`，规则里给它 **0 权重** | v2 已在服务目录、可探活，但一个请求都不接 |
| ② 小流量验证 | `v2` 权重改 10，重新发布 | 约每 10 个请求 1 个走 v2，错误率/耗时对比才有意义 |
| ③ 逐级放量 | 10 → 50 → 100，每档重新发布 | 出问题就把权重改回 0，秒级回退，不用重新部署 |
| ④ 摘掉旧版 | 旧实例收到 SIGTERM | 自动摘流 + 排空在途，见下 |

规则里的 `splits` 按实例自报的版本分配流量：

```json
{
  "name": "订单入口", "prefix": "/api/v1/order", "service": "order-svc",
  "splits": [{ "version": "v1", "weight": 90 }, { "version": "v2", "weight": 10 }],
  "retries": 2
}
```

实例的版本标签就是 `app.version`，默认跟随构建注入（`make VERSION=v2 build`），
所以打新包时带上版本号即可，不用改配置。权重只表达比例（`90:10` 与 `900:100` 等价），**允许为 0**（"已登记、暂不给流量"），
但总和不能为 0（等于把流量丢进黑洞，保存时直接 400）。分流用平滑加权轮询而不是
随机抽样：任意 100 个请求严格按比例走，放量曲线可预测；某个版本此轮没有在线实例时，
它的份额退回其他版本，而不是给用户 503。分流表非空时 `version` 字段会被服务端清空，
杜绝"页面写 v1、实际走 v2"。改完必须重新发布，回滚走发布记录，和普通规则一致。

**旧进程下线是两阶段的，框架已经做掉**，运维只需要发信号：

```
SIGTERM
  → /readyz 立刻 503（外部负载均衡据此摘机）
  → 控制面置 draining（网关不再分配新请求）
  → 等 gov.drain_delay（默认 5s，等快照推送到所有数据面）
  → server.Shutdown（关闭监听，在途请求跑完，上限 server.shutdown_timeout）
```

顺序反过来（先关监听再摘流）就是每次发布都有几十秒零星 502：网关还在往没人接的
端口上发请求。`/readyz` 在排空期返回 `503` 并带 `inflight` 在途计数，判断"活干完了
没有"有据可依；`/healthz` 保持 200，因为它回答的是"进程活着吗"。

一个边界值得记住：**重试只对不带请求体的方法生效**（GET / HEAD / OPTIONS）。
`ReverseProxy` 第一次转发会把请求体读干，重试 POST 等于重发空载荷。写请求的可用性
靠摘流与排空保证，不靠重试。

细节见 [docs/governance.md](docs/governance.md) §6.3，接口见
[docs/api.md](docs/api.md) 的服务治理一节。

---

## 8. 性能参考

测试机：AMD EPYC 9K65（32 vCPU）、SQLite（WAL）、单进程。`go test -bench . -benchmem ./test/`

| 场景 | 单核延迟 | 32 并发吞吐 |
| --- | --- | --- |
| `GET /healthz`（含 DB/Cache 探活） | 95 µs | ~10.5k req/s |
| `GET /api/v1/users`（鉴权 + RBAC + 分页） | 452 µs | ~2.3k req/s |
| `GET /api/v1/auth/profile`（会话校验 + 菜单树） | 884 µs | ~0.5k req/s |

瓶颈在 SQLite 的串行写/页缓存，切换 MySQL/PostgreSQL 后可线性扩展；
单实例静态资源与业务同进程，无需 Node 构建链，冷启动约 120ms。

---

## 9. 文档

| 文档 | 内容 |
| --- | --- |
| [docs/architecture.md](docs/architecture.md) | 分层设计、请求链路、鉴权模型、缓存与数据权限；§13 沉淀设计与架构层的教训 |
| [docs/config.md](docs/config.md) | 全量配置项、环境变量映射、热更新 |
| [docs/api.md](docs/api.md) | 统一响应、错误码、分页/过滤/排序约定、接口清单 |
| [docs/microservices.md](docs/microservices.md) | 三种形态、服务发现、网关、服务间调用 |
| [docs/governance.md](docs/governance.md) | 服务治理面设计：注册发现、动态路由、配置中心、revision 与快照模型 |
| [docs/deploy.md](docs/deploy.md) | 二进制/Docker/Compose/K8s 部署、可观测、备份、扩容 |
| [docs/frontend-modules.md](docs/frontend-modules.md) | 前端模块约定、按产品裁剪、子路径部署与界面规范 |
| [docs/cn.md](docs/cn.md) | 邮箱注册、短信登录、OAuth 扩展、会员充值与支付 |
| [docs/development.md](docs/development.md) | 新增业务模块的完整步骤、分支模型、提交规范、测试分层与踩坑记录 |
| [docs/engineering-practices.md](docs/engineering-practices.md) | 外部项目调研结论、改进路线与验收标准（P0/P1 已落地，P2 待办） |
| [docs/architecture-roadmap.md](docs/architecture-roadmap.md) | 架构审视与演进优化路线：信任边界、并发模型、分布式一致性与数据解耦改进设计 |
| [docs/decisions.md](docs/decisions.md) | 轻量 ADR：关键设计取舍的背景、决定与后果 |
| [CHANGELOG.md](CHANGELOG.md) | 版本变更记录（语义化版本） |
| [CONTRIBUTING.md](CONTRIBUTING.md) | 贡献流程、架构铁律与提交规范 |
| [SECURITY.md](SECURITY.md) | 漏洞报告渠道、部署方必须做的配置、已知取舍 |
| [docs/logging.md](docs/logging.md) | 日志字段规范、stdout / 文件出口、接入外部观测系统 |

---

## 10. 安全基线

- 密码 bcrypt（cost 10）存储，强度策略可配（长度 / 字母+数字 / 四类字符）
- 登录失败计数 + 账号锁定，图形验证码可开启
- 通用自助注册默认关闭（`security.self_register_enabled`），开启后校验用户名/口令策略与唯一性并纳入认证入口限流
- 两步验证：TOTP（兼容 Google / Microsoft / Duo / Bitwarden 等）、恢复码、管理员重置
- JWT HS256 + 会话表双校验，登出/踢下线立即失效
- 审计日志对 `password` / `token` / `secret` 等字段自动脱敏
- 列表接口手机号脱敏；敏感配置项加密存储、展示为 `******`
- 上传文件扩展名白名单 + 大小限制 + 随机文件名，杜绝路径穿越
- `prod` 环境强制 ≥32 位 JWT 密钥，禁止默认密钥启动
- `prod` 首次启动不落默认口令、不建演示账号；一次性口令 24 位随机、写 `0600` 文件
- 全部 SQL 经 GORM 参数化；排序/过滤字段走白名单，`LIKE` 通配符转义

---

## 11. 许可

采用 [MIT License](LICENSE)，可自由用于商业项目与二次开发，保留版权声明即可。
