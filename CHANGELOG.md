# 更新日志

遵循 [语义化版本](https://semver.org/lang/zh-CN/)：`MAJOR.MINOR.PATCH`。
重大的架构取舍记录见 [docs/decisions.md](docs/decisions.md)。

## [Unreleased]

从「靠人记得跑」改为「机制拦住」：账号生命周期、会话作废、认证限流、静态分析、
依赖升级都收口到单点或声明处，并由校验链自动把关。

### 新增
- **账号生命周期（强制改密）**：`sys_user.password_reset` 标记 + 令牌声明 + 中间件闸门
  `RequirePasswordChanged`。管理员建号、管理员重置口令、`prod` 一次性初始口令都会置位，
  未改密前只能访问改密、登出、读自己资料；改密后清零并作废全部会话。前端有独立
  强制改密页与守卫（`decideRoute`），后端闸门是权威、前端只负责体验
- **会话作废契约**：`modulekit.TokenSessionAdmin` + `SessionAdmin` 接口，`auth.Service.
  RevokeUserSessions` 单一出口（改库 + 清缓存）。此前用户模块重置口令只改库不清缓存，
  旧令牌在一个 TTL 内仍可用——这是本轮修掉的真实漏洞
- **认证入口独立限流**：`rate_limit.auth_rps` / `auth_burst`（默认 10/20），覆盖登录、
  验证码、刷新令牌、TOTP 校验、第三方回调。与全站额度分开，挡撞库不误伤业务
- **静态分析制度**：`.golangci.yml`（errcheck / govet / ineffassign / staticcheck / unused）、
  `make lint`、CI 用 golangci-lint action。当前零告警，不设全局白名单
- **接口鉴权档位快照**：`test/testdata/policy.snapshot.json` 记录 231 条接口的档位与权限点，
  改档位必须显式更新快照
- **文档事实数字校验**：`scripts/check_docs.py`，README 的 stats 块与代码不一致即失败
- **覆盖率棘轮**：`scripts/check_coverage.py` + `coverage.baseline.json`
- **前端守卫测试**：`decideRoute` 抽成纯函数，`web/tests/router/guard.spec.ts` 覆盖六条分支
- **SECURITY.md**：漏洞报告渠道、部署方必须完成的配置、已知取舍
- **`make cover` 口径修正**：加 `-coverpkg=./internal/...,./pkg/...`，此前跨包调用
  （bootstrap / router / database）被记成 0%
- **`make verify` 纳入集成测试与静态分析**：只跑单测时集成用例的语义漂移不会被发现
- **个人中心资料自助修改与细粒度开关**：系统内置参数新增 `profile.*` 开关（头像/昵称/姓名/邮箱/手机号/性别，默认 true，在「参数配置」中以开关展示），`GET /auth/profile` 返回 `editable`，`PUT /auth/profile` 逐字段校验并在关闭项返回 403；新增 `POST /auth/profile/avatar` 头像上传（按内容嗅探位图、≤2MB、走统一存储）；个人中心新增「基本资料」卡片与头像更换/移除
- **系统参数类型化与内置保护**：`sys_config` 增加值类型与候选项（迁移 v24），「参数配置」按类型渲染开关/数字输入/下拉选择/JSON 文本并校验合法性（布尔、整数范围、下拉候选、主题 JSON）；内置参数启动自动补齐，禁止删除、改名或改属性，只允许改值
- **Cloudflare R2 与 Workers KV 集成**：文件存储新增 `storage.type=r2`（S3 兼容 API、region=auto、固定 R2 端点、公网地址可配、保留本地历史文件读取）；缓存新增 `cache.type=cloudflare_kv`（REST API、启动探测、支持读/写/删/自增/过期/TTL 与缓存管理扫描，TTL 最小 60s，分布式锁与限流仍走 Redis），并支持 `cache.type` 显式选择及 Redis/KV 同时配置时的启动报错
- **管理端移动端 / 平板 / 桌面响应式适配**：统一断点（手机 ≤767px / 平板 768–1023px / 桌面 ≥1024px，`useViewport` 与 `styles/responsive.scss` 双向约束）；侧栏在平板默认折叠、手机改为抽屉；全局窄屏规则覆盖工具栏筛选、弹窗/抽屉/表单/分页/表格固定列与触控尺寸，并修复页面级栅格与固定宽度溢出（仪表盘、消息、会员、流程设计器、配置中心、字典、服务目录、危险操作等）；新增响应式单元测试与巡检，320/375/768/1280 宽度逐页无横向溢出

### 安全
- **prod 不再写入默认口令**：优先 `TENON_ADMIN_PASSWORD`（按策略校验），否则生成 24 位
  随机口令写 `0600` 文件；不再创建演示账号 `demo/Demo@123456`
- 口令变更（自助改密 / 管理员重置 / 重置 TOTP）一律作废该用户全部会话并清缓存

### 修复
- 开放读接口改为 `public` 档位后，`TestContentKeyScopes` / `TestContentDailyQuota` 仍按
  「必须密钥」断言，全量测试长期红。改为先经后台热改档位再断言
- `MembershipLevel.BenefitMap` 在 nil 检查前取 `len(l.Benefits)`，nil 等级会 panic
- Excel 导出逐处检查 excelize 返回值：此前写入失败会被吞掉，产出一份缺行但能下载的报表
- 流程引擎 `afterTaskDone` 的错误被丢弃；集群命令状态存在冗余赋值
- seed 的 `initialAdminPassword` 对 nil logger 崩溃
- **管理端标题改为读取参数配置 `site.name`**：`/public/environment` 与 `/public/config` 原先读配置文件 `app.name`，导致在「参数配置」修改站点名称后标题、登录页与侧栏品牌不变；现改为优先 `site.name`（空值回落 `app.name`），`index.html` 由服务端按当前站点名注入 `<title>`，前端首屏保留注入值不再闪回写死的「Tenon 管理控制台」，保存 `site.name` 后即时刷新
- **日志字段对齐 OTel 语义约定**：`msg→body`、`level→severity_text`、新增 `severity_number`
  （DEBUG 5 / INFO 9 / WARN 13 / ERROR 17 / FATAL 21，按 Data Model 取区间最小值）、
  Resource 改为 `service.name` / `service.version` / `service.instance.id` /
  `deployment.environment.name`（`prod→production` 等 well-known 值）；采集端不再需要映射表
- **补齐 SpanId / TraceFlags**：每个请求生成 16 位 span-id 与 W3C trace-flags，
  随 `logger.From(ctx)` 输出；此前只有 trace_id，日志只能说明「哪次请求」不能说明「哪一步」
- **出站 parent-id 语义修正**：改为复用当前请求的 span（W3C 定义 parent-id 是发起调用的
  span），而非每次新生成；自己生成的 trace-id 也从 36 位 UUID 改为 32 位小写十六进制，
  否则客户端永远发不出 `traceparent`
- **错误拆成三件套**：`logger.ErrorFields(err)` 输出 `exception.type` / `exception.message` /
  `exception.stacktrace`，可按异常类型聚合。不用 `error.*`：语义约定把 `error.type`
  留给 HTTP/RPC 的错误分类，异常本身属 `exception` 命名空间，混用会让采集端的异常
  聚合规则匹配不到
- **日志时间改为 RFC3339**：原先用 zap 的 ISO8601 编码器，时区偏移写成 `+0800`，
  Loki 的 timestamp stage、Filebeat 的 date 处理器、Collector 的 `gotime` 布局默认
  都不认，每套部署都要加一条自定义时间格式
- **stdout 在管道形态强制 JSON**：`format: console` 过去对 stdout 直接生效，容器里
  输出彩色文本，`filelog` / `ndjson` 解析全部失效。现在只有 stdout 确实连着终端时
  才彩色，彩色只服务于人读
- **采样不再丢弃 Error**：`zapcore.NewSamplerWithOptions` 按「级别 + body」计数，
  对 Error 同样生效，异常风暴时被按 1/100 丢掉；改为 Error 及以上直通，采样只覆盖
  Warn 及以下，并可用 `log.sampling_initial` / `sampling_thereafter` 调整或关闭
- **访问日志与 SQL 日志换成语义约定属性名**：`method/path/route/status/cost_ms/bytes/
  ip/ua/user_id` → `http.request.method/url.path/http.route/http.response.status_code/
  http.server.request.duration/client.address/user_agent.original/enduser.id`；
  `sql/elapsed/rows` → `db.query.text/db.operation.name/db.client.operation.duration/
  db.response.returned_rows`。采集端不再需要字段映射表
- **新增进程内日志脱敏**（`log.redact`，默认开）：敏感键名整值替换为 `[REDACTED]`，
  `db.query.text` 的常量归一化为 `?` 并截断到 4096 字符。采集端脱敏要按每套部署
  单独配置，属于「接入时需要额外适配」，放在进程内一次解决
- **Resource 补 `host.name`**：多副本排查靠它定位机器，采集端不会替应用补这个字段
- **容器部署改为只写 stdout**：K8s 的 ConfigMap 与 compose 此前是 `TENON_LOG_CONSOLE=false`
  + 挂 `/app/logs`，日志留在 Pod/容器内，节点采集器读不到、`kubectl logs` 也是空的。
  现统一为 `TENON_LOG_DIR=""` + `console: true`，镜像只声明 `/app/data` 卷
- **`traceparent` 解析取错段**：W3C 格式中 trace-id 是第 2 段、parent-id 是第 3 段，
  原实现取第 3 段，等于把上游的 span-id 当成 trace-id，与上游链路永远对不上；
  同时补上严格校验（版本 / 全小写十六进制 / 非全零）
- **下游调用不发 `traceparent`**：只发自定义 `X-Trace-Id`，APM 与 Collector 认不出，
  跨系统链路在边界断掉。现同时发标准头，链路号非 32 位十六进制时不发（避免下游
  判定无效后重启追踪）

### 新增
- **指标改用 OpenTelemetry 语义约定**：`http_server_request_duration_seconds`、
  `http_client_request_duration_seconds`、`db_client_operation_duration_seconds`、
  `http_server_active_requests`，标签改用 `http_request_method` / `http_route` /
  `http_response_status_code` / `server_address` / `db_system_name` / `error_type`，
  桶边界取规范推荐值；采集端可直接套用社区看板与告警模板
- **不再维护独立的请求计数器**：语义约定没有 `*_requests_total`，数量由直方图
  `_count` 派生，避免 counter 与 histogram 两份事实对不上
- **连接池指标**：`db_client_connection_count{state}` / `_limit` / `_pending_requests`，
  用 Collector 抓取时现读，不做定时采样
- **管理端与采集器同源**：`/monitor/system`、`/monitor/overview` 改读
  `prometheus.DefaultGatherer`，不再手写 `runtime.ReadMemStats`；新增
  `cpuSeconds` / `rssMB` / `openFDs` 三个资源字段
- **部署拓扑标签**：`runtime.region` / `runtime.zone` 输出为 `cloud.region` /
  `cloud.availability_zone`（日志 Resource）与 `tenon_build_info` 标签，
  支持按机房切片与定位；留空不写，单机房部署零影响
- **配置一致性指纹**：启动日志打印 `config_fingerprint`（`jwt.secret` /
  `internal_token` / `data_encrypt_key` 的 8 位 SHA-256 前缀），多实例配对错误
  从「跨实例 401 静默排查」变成「一眼比对」
- **`tenon_build_info{version,env,region,zone,instance} 1`**：Prometheus info 系列惯例，
  供指标与版本/机房关联

### 修复
- **连接池采集器重复注册**：初版每次启动都 `MustRegister`，注册表是进程级全局状态，
  多实例启动（测试里每个用例一个应用）直接 panic。改为 `sync.Once` + 原子指针，
  注册一次、db 可替换
- **雪花节点号跨机房撞号**：`NodeFromHost` 只哈希宿主名，两机房都有 `app-01` 时
  节点号相同、ID 可能重复。改为 `NodeFromSegments(region, zone)` 把拓扑拼进哈希输入

### 修复
- **账号锁定型 DoS**：硬锁从「账号」改为「(账号, 来源)」组合键。旧实现下任何人
  从任何 IP 输错别人的用户名 8 次即可锁死该账号，且每补一次失败就重置 TTL，
  等于可以永久锁住一个账号。改后攻击者只能锁住「他自己这个 IP 登这个账号」，
  受害者从自己的 IP 登录不受影响
- **人机校验门槛不再被账号全域计数操纵**：门槛只按「本来源对本账号」与「本来源」
  计算。旧实现把账号全域失败数直接计入阶梯，攻击者可以持续输错把受害者从干净
  IP 登录时的 PoW 难度顶到上限
- **分布式爆破兜底**：账号全域失败达到 `fail_lock_after × 6`（默认 48）后，该账号
  所有来源追加一次 PoW。不是锁定——仍能登录，只是多算一次哈希，换 IP 也逃不掉
- **成功登录不清来源计数**：否则攻击者用自己的合法账号登录一次，就能抹掉整个
  NAT 出口的扫号计数

### 新增
- **登录锁定可观测**：`tenon_auth_lockout_total{scope="account_source"}` +
  带用户名与来源 IP 的 `Warn` 日志（指标不按用户名打标签，避免随机用户名打爆基数）；
  `docs/deploy.md` 补对应告警规则

### 新增
- **登录失败阶梯**：`fail_captcha_after`（默认 3，要求验证码）→ `fail_captcha_after × 2`
  （要求 PoW）→ `fail_lock_after`（默认 8，锁定）。不再「失败几次就锁账号」，
  堵掉「故意输错别人用户名把账号锁死」这一 DoS
- **失败计数分维度**：账号计数决定锁定，IP 计数折半参与风险分——NAT 出口一个人
  被爆破不会让整栋楼被锁，但持续扫号仍会触发验证码
- **PoW 工作量证明**：`GET /auth/verification` 下发一次性挑战（2 分钟过期），
  客户端算 `sha256(challenge:nonce)` 前导零；难度随失败次数递增（每 3 次 +2，上限 24）。
  前端用同步 SHA-256（Web Crypto 的异步开销会把 100ms 拖到数秒），
  后端 `internal/platform/authn/pow.go` 校验，两侧规则由测试向量对齐
- **验证码改为阶梯触发**：正常用户一次成功看不到任何校验；`captcha_enabled`
  降级为「强制每次都要」的开关

### 新增
- **登录失败阶梯**：`fail_captcha_after`（默认 3，要求验证码）→ `fail_captcha_after × 2`
  （要求 PoW）→ `fail_lock_after`（默认 8，锁定）。不再「失败几次就锁账号」，
  堵掉「故意输错别人用户名把账号锁死」这一 DoS
- **失败计数分维度**：账号计数决定锁定，IP 计数折半参与风险分——NAT 出口一个人
  被爆破不会让整栋楼被锁，但持续扫号仍会触发验证码
- **PoW 工作量证明**：`GET /auth/verification` 下发一次性挑战（2 分钟过期），
  客户端算 `sha256(challenge:nonce)` 前导零；难度随失败次数递增（每 3 次 +2，上限 24）。
  前端用同步 SHA-256（Web Crypto 的异步开销会把 100ms 拖到数秒），
  后端 `internal/platform/authn/pow.go` 校验，两侧规则由测试向量对齐
- **验证码改为阶梯触发**：正常用户一次成功看不到任何校验；`captcha_enabled`
  降级为「强制每次都要」的开关

### 变更
- **两个超长 service 按用例拆分**：`auth/service.go` 1085 → 212 行，拆为 `login.go` /
  `session.go` / `profile.go` / `totp.go`；`news/service.go` 1200 → 311 行，拆为
  `ingest.go` / `article.go` / `stats.go` / `source.go` / `category.go`。
  同包多文件、不新建包与接口，调用方零影响，`pkg` 快照不变
- **启动装配拆成阶段函数**：`bootstrap.New` 313 行 → 10 步编排。中间状态放进
  `boot` 结构体按依赖顺序传递，失败时统一 `cleanup()`（原先每个分支各写一次
  `closeDB`，mailer 失败时漏关数据库）
- **前端分页收敛到 `usePagedList`**：处理请求竞态（旧响应不覆盖新结果）、页码越界
  （删完最后一页自动回退）、筛选与分页分离。角色页已接入作为范式

### 修复
- **审计摘要漏脱敏支付与开放接口的密钥**：`sanitizeBody` 原来枚举精确字段名，
  列表里没有 `apiKey` / `privateKey` / `accessKeySecret`，它们会被原样写进审计表。
  改为按敏感词子串匹配键名
- **删除已被 `AuthGate` 取代的中间件**：`Auth` / `OptionalAuth` / `RequirePerm` /
  `RequireSuper` / `APIKeyAuth` 五个函数零调用点，留着会被后来者误用

### 新增
- **`middleware` 包测试补齐**：覆盖率 36.5% → 72.7%。补的是全站唯一入口上
  一直没断言的行为：安全头、HSTS 条件、panic 不泄漏堆栈、CORS 白名单、
  超时 503 兜底、internal 令牌、`/metrics` 鉴权、全局限流降级
- **页面级测试**：角色列表页 4 条（挂载取数、筛选回第一页、越界回退、请求竞态）

### 变更
- **出站 HTTP 收敛到 `pkg/httpc`**：短信（腾讯/阿里）、微信支付、OAuth 四处原先各自
  持有 `&http.Client{}`，调第三方时 `traceparent` 断在边界、也没有耗时指标。现统一
  超时、链路注入与 `http_client_request_duration_seconds`，`server_address` 用逻辑名
  （`sms.tencent` / `pay.wechat` / `oauth.provider`）
- **链路注入只有一份实现**：`telemetry.InjectTrace(ctx, header)`，`pkg/client` 与
  `pkg/httpc` 共用。此前客户端内联一份，新增出站路径时会各自复刻
- **脱敏收敛**：`utils.MaskIfSet` / `utils.MaskedPlaceholder` 取代 system、recharge、
  govconfig 三处的 `"******"` 字面量；user 的 `maskPhone` 复用 `utils.MaskPhone`。
  不足 7 位的号码改为全星号（原样返回等于不脱敏）
- **截断收敛**：`utils.TruncateRunes`（静默，写日志/标签用）与 `Truncate`（带省略号，
  展示用）；monitor 自己那份按字节回退的实现删除
- **JSON 绑定统一到 `httpx.BindJSON`**：12 处手写 `ShouldBindJSON` 补上 `validate`
  字段校验与字段级错误提示
- **前端公用能力**：新增 `utils/storage`（本地存储异常降级到内存）、`fmtNumber`
  （固定 locale 的千分位）、`copyText`（Clipboard API 缺失时回退 execCommand）、
  `composables/usePolling`（页面隐藏暂停、恢复即刷、慢请求不叠并发）

### 修复
- **`httpx.BindJSON` 对切片入参报内部错误**：`validate.Struct` 只接受结构体，
  传 `[]RouteInput` 会返回 `validator: (nil *[]route.RouteInput)` 并让空数组请求
  400。改为识别 `InvalidValidationError` 并跳过字段级校验
- **Safari 下恢复码下载无反应**：原实现没有把 `<a>` 挂进文档树，`click()` 不触发
  下载；改用 `saveBlob`
- **内网 HTTP 下复制按钮静默失效**：Clipboard API 只在安全上下文可用，四处直调
  直接抛异常。`copyText` 回退到 `execCommand('copy')`
- **轮询不理会页面可见性**：集群、监控、消息三处标签页在后台仍持续请求

### 新增
- **公开写入口改为路由声明**：新增 `routekit.PublicWrite(理由)`，限流中间件从路由
  注册表读集合，删除 `internal/middleware` 里硬编码的 `publicWritePaths` 路径表——
  漏一行会静默降级成全局限流且无报错
- **`response.PageOKWith`**：标准分页体上附加汇总字段（分组枚举、各类计数），
  保留 `list/total/page/pageSize/pages` 为不可覆盖的契约
- **前端 `track(name, page?)`**：业务事件埋点统一入口，新页面不再自拼 `sendBeacon`
- **业务事件名不进指标标签**：`tenon_frontend_events_total{type}` 的 `type` 只取固定的
  `event`，具体事件名进日志明细。原先 `event` 的 `name` 由调用方传入并直接做标签值，
  随机名字几百次就能把标签基数打爆

### 修复
- **路由策略列表的筛选与分页是空转**：`GET /routes/policies` 收下前端的
  `page` / `page_size` / `keyword` / `method` / `group` / `kind` 却全部忽略，返回整表。
  现按统一约定消费，并补齐 `page` / `pageSize` / `pages` 与带计数的 `groups` 枚举
- **策略行缺 `group` 字段**：前端按组分筛选时没有可比的值，只能空转

### 新增
- **限流拒绝可观测**：`tenon_rate_limit_denied_total{scope}`（`ip` / `device` / `user` /
  `auth` / `pub`）+ 访问日志 `ratelimit_scope` 字段，被拒时能回答「哪个桶在拒、拒了多少」；
  `docs/deploy.md` 补对应告警规则
- **指纹并入完整版本号**：按用户要求提高区分度，代价是浏览器升级后该设备换一份新额度
  （额度只会更宽松，不会误拒）

### 新增
- **限流维度重构**：匿名请求改为双桶——`IP` 硬上限（`ip_rps`/`ip_burst`）+ `IP+设备指纹`
  细分（`device_rps`/`device_burst`），任一超限即拒；已登录仍按 `user_id`，不再消耗匿名额度
- **IPv6 按 `/64` 聚合**：一个用户通常控制整个 `/64`，按单地址限流换一个地址即可绕过
- **设备指纹**：`User-Agent`（产品名+主版本）+ `Accept-Language` + `Sec-CH-UA-Platform`
  + `Sec-CH-UA-Mobile` 哈希；刻意不含次版本号，避免浏览器升级当天所有 NAT 用户换新额度
- **`Accept-CH` 响应头**：声明 Client Hints，让浏览器在后续请求带上平台/架构等稳定字段
- **`server.trusted_proxies`（CIDR 列表）**：只有来自这些网段的请求才采信 `X-Forwarded-For`。
  旧 `trust_proxy` 是布尔开关，两种取值都错——`false` 时全站退化成一个限流桶，
  `true` 时来源 IP 可伪造；保留但启动时告警
- **认证入口 `auth_burst` 20 → 100**：NAT 出口整点集体登录是瞬时突发，只该放宽 burst

### 新增
- **前端埋点闭环**：新增公开端点 `POST /api/open/v1/frontend/events`（匿名可调、
  与认证入口共享独立限流），前端用事实标准三件套上报——`window.onerror` /
  `unhandledrejection` / Vue `errorHandler` 捕获错误，`web-vitals` 上报 LCP/INP/CLS/FCP/TTFB，
  `navigator.sendBeacon` 传输出口（回退 `fetch + keepalive`），5 秒或 50 条攒批
- 后端接收后两处落地：Prometheus 指标（`tenon_frontend_events_total` /
  `tenon_frontend_errors_total` / `tenon_frontend_web_vital_milliseconds` /
  `tenon_frontend_cumulative_layout_shift`）+ 结构化日志（错误带 page/kind/message/stack）；
  不落库，避免为诊断数据多养一张表
- 服务端白名单过滤 `type`（四类）、限批量 50 条、按 rune 边界截断超长字段；
  响应恒 204，调用方出错也返回 204，避免重试风暴

### 新增
- **前端埋点闭环**：新增公开端点 `POST /api/open/v1/frontend/events`（匿名可调、
  与认证入口共享独立限流），前端用事实标准三件套上报——`window.onerror` /
  `unhandledrejection` / Vue `errorHandler` 捕获错误，`web-vitals` 上报 LCP/INP/CLS/FCP/TTFB，
  `navigator.sendBeacon` 传输出口（回退 `fetch + keepalive`），5 秒或 50 条攒批
- 后端接收后两处落地：Prometheus 指标（`tenon_frontend_events_total` /
  `tenon_frontend_errors_total` / `tenon_frontend_web_vital_milliseconds` /
  `tenon_frontend_cumulative_layout_shift`）+ 结构化日志（错误带 page/kind/message/stack）；
  不落库，避免为诊断数据多养一张表
- 服务端白名单过滤 `type`（四类）、限批量 50 条、按 rune 边界截断超长字段；
  响应恒 204，调用方出错也返回 204，避免重试风暴

### 新增
- **监控接口字段与指标同源**：`/monitor/system` 改为结构化 DTO，字段名对齐指标且
  单位入名（`heapAllocBytes` / `sysBytes` / `gcCycles` / `cpuSecondsTotal` /
  `residentMemoryBytes` / `openFileDescriptors`）；`cpu` 改名 `cpuCores` 避免被误读为使用率；
  `/monitor/overview` 的 `total`→`count`、`inflight`→`activeRequests`；连接池从 map
  改为 `PoolStats` 结构体（`openConnections` / `inUse` / `maxOpen` / `waitDurationSeconds`）
- 就绪探针的 `inflight` 同步改名 `activeRequests`，全系统一个说法
- 前端监控页改用字节值 + `fmtBytes` 展示，不再在接口层预先换算成 MB；新增常驻内存、
  CPU 累计、打开文件三项展示

### 新增
- **错误响应兼容 RFC 7807**：4xx/5xx 返回 `application/problem+json`，在 `code`/`message`
  之外补 `type` / `title` / `status` / `instance`；标准客户端与既有前端可各自解析，
  成功响应不变
- **分页参数同时接受 `page_size` 与 `pageSize`**（下划线优先），避免按驼峰书写的
  调用方静默拿到默认值
- **前端时间格式统一入口**：新增 `fmtShortTime`，操作日志页不再自己 `new Date` 拼格式
  （那样会绕开用户时区偏好，服务器与浏览器时区不同时同一行数据显示不同时间）

### 文档
- **`docs/architecture.md` 新增 §13「设计与架构的教训」**：11 条横向判断错误，每条附本项目
  现场证据——公用能力存在不等于会被使用、同一事实有两个来源必然漂移、复用不是"能塞就塞"、
  按模块切目录不等于分层、横切关注点必须挂在入口、降级路径是设计的一部分、迁移要么一次
  切完要么别开始、能自动化的约束别写成规范、抽象成本按回归面算、共享全局状态是装配复杂度
  源头、测试优先级按错误传播距离排
- 与 `development.md` 11.1（实现层六类错误）互相引用，明确两份文档的分工

### 文档
- **踩坑记录补 14 条并归纳为六类错误**：`docs/development.md` 11.1 把重复出现的坑
  提炼成可复用的防御习惯——用源码搜索代替运行时验证、两个各自正确的组件组合失效、
  枚举式白名单永远不全、注册不幂等、平台假定与实现不符、装配代码没有端到端测试
- **ADR #48–#51**：锁定作用域改为账号+来源、公开写入口由路由声明、日志指标采用
  OTel 语义约定、前端能力下沉到 utils/composables
- **贡献规范补第 5 条测试要求**：装配代码按"可能被调用多次"写，注册全局单例必须幂等
- 修正 `engineering-practices.md` 状态表里过时的文档条目数

### 文档
- **测试规范**：新功能必须带单元测试，按二八原则（约 20% 用例覆盖 80% 风险面），
  判据为主路径 / 失败路径 / 关键边界 / 装配端到端四条；覆盖率棘轮只保证不下降。
  写入 `CONTRIBUTING.md`「测试要求」与 `docs/development.md` 8.1

### 依赖
- Go 1.21 → 1.26.10（`toolchain go1.26.12`，标准库漏洞只能靠补丁版本消除）
- gin 1.9.1 → 1.12.0、gorm 1.25.11 → 1.31.2、mysql/postgres driver 1.6.x
- jwt 5.2.2、pgx 5.10.0、go-redis 9.6.3、x/net 0.64.0、zap 1.28.0、excelize 2.11.1、
  fsnotify 1.10.1、gin-swagger 1.6.1、base64Captcha 1.3.8
- `govulncheck`：升级前 29 个可达漏洞，升级后 0

## [1.1.0] - 2026-11-22

上线保障与工程成熟度集中补齐，全部配置驱动。

### 新增
- **会员体系**：多等级配置、权益键值对、开通/续费/取消、到期自动降级、权益中间件
- **API 密钥**：服务端/客户端两类机器身份，scope、IP 白名单、独立配额、轮换
- **资讯聚合**：爬虫批量推送、来源/分类白名单、双去重、游标分页、7 天滚动清理、开放接口与图标下发
- **版本化数据库迁移**：goose 版本账本，支持 up/down/up-to/down-to 与 CLI 子命令
- **备份与恢复**：tar 容器归档（数据库 + `files/` 文件资产 + 清单）、SHA-256、完整性校验、dry-run、恢复后逐表比对
- **GFS 保留策略**：按小时/天/周/月分档保留，最新一份永不删除
- **配置化 OAuth2/OIDC**：`oauth.providers` 新增渠道不改代码，字段映射、邮箱补全、自动注册与绑定
- **自动接口文档**：swag 生成 OpenAPI 2.0，Swagger UI 随二进制嵌入
- **架构约束自动化**：`make check-arch`（依赖边界 / 方言白名单 / `pkg` 签名快照）
- **启动自检**：关键依赖（数据库/缓存/存储）不可用即 fail-fast，报告挂 `app.SelfCheck`
- **跨方言契约测试**：`make test-dialect` 在真实 MySQL/PG 上验证时间/JSON/布尔/唯一索引/LIKE
- **模块可拔插**：`modules.enabled` 白名单，依赖自动补齐、基础模块常驻
- **接口回归脚本入库**：`make test-regression` 一键起停服务跑 136 项断言
- **CI / 治理**：GitHub Actions（后端/前端/文档幂等）、Dependabot、issue/PR 模板、MIT 许可

### 修复
- OAuth 绑定唯一约束与冲突处理（v4 迁移）：一个外部账号只能属于一个本地用户，冲突返回 409
- 资讯游标时间 UTC 统一、图标 `/uploads` 静态路由、Swagger 路由冲突等历史问题

## [1.0.0] - 2026-11-03

基础框架基线：工程骨架、HTTP 内核与中间件、存储/ORM/缓存、认证与 RBAC、
组织/字典/参数/公告/消息/审计/任务/文件/监控模块、Vue3 + Element Plus 管理控制台、
两步验证、依赖自动激活与无状态多实例部署。

[Unreleased]: https://github.com/MITEZ360/tenon/compare/v1.1.0...HEAD
[1.1.0]: https://github.com/MITEZ360/tenon/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/MITEZ360/EZBackend/releases/tag/v1.0.0
