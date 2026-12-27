# 配置说明

配置加载顺序（后者覆盖前者）：

```
内置默认值  →  configs/config.yaml  →  环境变量（TENON_ 前缀）  →  运行期覆盖（-mode）
```

环境变量映射规则：配置键的 `.` 替换为 `_`，加 `TENON_` 前缀。
例如 `server.port` → `TENON_SERVER_PORT`，`db.conn_max_lifetime` → `TENON_DB_CONN_MAX_LIFETIME`。

> 云原生平台（Cloud Run 等）注入的标准 `PORT` 环境变量会作为 `server.port` 的兜底：
> 优先级为 `TENON_SERVER_PORT` > `PORT` > 配置文件 > 默认值 `9000`。

---

## 0. 依赖自动装配

所有外部依赖遵循同一条规则：**没配置就不用，配置了就自动激活**，不需要额外的
开关。启动日志会打印实际生效的组合（`依赖组件已装配`），`/healthz` 同时返回各
组件状态。

| 依赖 | 判定方式 | 未配置时 | 配置后 |
| --- | --- | --- | --- |
| 数据库 | `db.driver`，留空按 `db.dsn` 推断 | SQLite 本地文件 | MySQL / PostgreSQL |
| 缓存 | `cache.type=auto` 时看 `redis.addr` 与 `cache.kv` | 进程内 LRU | Redis / Cloudflare Workers KV |
| 限流 | 跟随缓存实现 | 进程内令牌桶 | Redis 令牌桶（跨实例共享配额）；KV 下仍为进程内 |
| 任务锁 | 跟随缓存实现 | 进程内锁 | Redis 分布式锁（多实例只跑一份）；KV 下仍为进程内 |
| 文件存储 | `storage.type=auto` 时看 `storage.s3` 与 `storage.r2` | 本地磁盘 | MinIO / OSS / S3 / COS / Cloudflare R2 |
| 邮件 | `mail.provider=mock` 或 `mail.host` 非空 | 不创建实例 | SMTP / mock（写日志） |
| 服务发现 | `micro.registry.type` | 静态列表 | DNS（K8s Headless） |

显式关闭：`cache.type: local`（或 `redis.enabled: false`）、`mail.enabled: false`、`storage.type: local`。
`enabled` 不写时按上述规则自动判断，写 `true` 也不会跳过连接检查。

### runtime

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `stateless` | `auto` | 多实例无状态校验：`auto` 仅告警 / `strict` 拒绝启动 / `off` 不检查 |
| `instances` | `1` | 计划实例数；大于 1 或 `micro.mode=service` 时触发校验 |
| `instance_id` | 空 | 实例标识，留空自动生成；日志中按语义约定输出为 `service.instance.id` |
| `region` | 空 | 部署区域（机房）：输出为 `cloud.region`，并参与雪花节点号哈希 |
| `zone` | 空 | 可用区：输出为 `cloud.availability_zone` |

校验项：进程内缓存、进程内限流、本地磁盘、SQLite。`strict` 适合 CI 的部署清单检查：

```bash
TENON_RUNTIME_STATELESS=strict go run ./cmd/tenon -config configs/config.service.yaml
```

### 拓扑与一致性

多机房部署时填 `region` / `zone`，作用是三件事，都只是"打标签"，不改变行为：

1. 日志 Resource 输出 `cloud.region` / `cloud.availability_zone`，指标 `tenon_build_info`
   带同名字段——按机房切片、定位"只有华东在报错"才有依据；
2. 雪花节点号把这两个值拼进哈希输入，避免多机房同名主机（都叫 `app-01`）算出同一个
   节点号导致 ID 重复；
3. 启动日志打印 `config_fingerprint`：`jwt.secret`、`security.internal_token`、
   `security.data_encrypt_key` 三项的 8 位 SHA-256 前缀。**多实例必须一致**，
   不一致的表现是跨实例 401、密文读不出——这类故障不会自己报错，只能靠比对发现。

滚动发布期间新旧实例的指纹短暂不同属正常，因此只暴露、不阻断。

## 1. app

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `app.name` | `Tenon 企业服务端框架` | 服务名，写入日志 `service.name`、网关调用方标识、监控与 TOTP 发行者；站点展示名由参数配置的 `site.name` 决定，仅在 `site.name` 为空时兜底 |
| `app.icon` | 空 | 系统图标地址（`/uploads/...` 或外部图片 URL），用于侧栏、登录页与浏览器标签页 favicon；为空时回退名称首字与内置 `/favicon.svg`。可在「运行参数 → 基础」上传图片或填写地址，热生效 |
| `app.env` | `dev` | `dev` / `test` / `prod`（也可自定义 `staging`）；`prod` 会启用额外的安全校验。**同时是"我是谁"的判定依据**：启动时按它在环境清单里找到对应记录并置为当前，页头显示该记录的名称与主题色 |
| `app.version` | 构建注入版本 | 版本号，健康检查返回，同时是实例注册到服务目录时自报的 `version`——**灰度分流按它匹配**。默认取 `-X pkg/version.Version`（`make VERSION=1.1.0 build`），配置里写死则覆盖 |
| `app.timezone` | `Asia/Shanghai` | IANA 时区名。启动时设为进程 `time.Local`，统一影响 GORM 时间戳、cron 调度、备份文件名、会员到期解析等；非法值启动失败 |

### 环境清单在哪

不在配置里。清单只存在数据库（`sys_environment` 表），在「系统管理 → 环境设置」
里维护；配置只提供两件部署事实：

| 配置 | 决定 |
| --- | --- |
| `app.env` | 这套部署是谁：启动时按它把对应记录标成 `current`，页头显示其名称与主题色 |
| `server.port` / `server.tls_cert`+`tls_key` | 本环境入口的端口与协议（http / https） |

启动流程（`EnsureCurrent`）：

- `app.env` 指向的记录不存在 → 补一条，名称/配色按标识取默认值，主机名用探测到的
  本机 IP（`source=auto`）；
- 已存在 → 强制对齐协议与端口（页面改不了，改了也会被 409 拦）；主机名只在
  `source=auto` 时跟随探测结果，管理员手填过（`source=ui`）就不再覆盖；
- 本机有多个网卡时不做猜测：页面上可以改主机名，也能从「本机候选 IP」下拉里选
  （`GET /api/v1/environments/local-ips`）。
- 例外是**前面有网关**（`server.trust_proxy: true`）：进程监听的端口不再等于对外
  入口，此时页面可以覆盖协议与端口，启动也不会再按 `server.port` 打回；没开这个
  开关就锁死，改了返回 409。

老配置里如果还留着 `app.environments`，会被忽略（不报错），地址与成员以数据库为准。

## i18n（语言协商）## i18n（语言协商）

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `i18n.default_locale` | `zh-CN` | 客户端未声明语言时的兜底；目前支持 `zh-CN` / `en` |

请求按 `X-Locale` > `Accept-Language` > 默认语言协商。错误文案、字段级校验提示均按此翻译；未收录译文的文案自动降级为中文原文，逐步补齐语言包即可覆盖更多接口。用户可在个人中心保存自己的语言与时区偏好（`PUT /api/v1/auth/preferences`），登录后会覆盖本地选择。

## 2. server

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `host` / `port` | `0.0.0.0` / `9000` | 监听地址 |
| `mode` | `release` | gin 模式，`debug` / `release` |
| `read_timeout` | `30s` | 读超时 |
| `write_timeout` | `60s` | 写超时（大文件下载可调大） |
| `idle_timeout` | `120s` | 空闲连接保持 |
| `shutdown_timeout` | `15s` | 优雅停机等待时长 |
| `max_body_size` | `33554432`（32MB） | 请求体上限，超过返回 413 |
| `web_dir` | `web` | 默认只用二进制内嵌管理控制台。配置为其它目录且该目录存在 `index.html` 时，`/` 托管该目录的用户端产物，内置管理端自动挪到 `/admin/`（`/admin` 301 到 `/admin/`）；此时管理端前端需用 `VITE_BASE_PATH=/admin/ pnpm build` 构建，否则 `/admin/` 页面会去根路径加载 `/assets/*`。未找到 `index.html` 时记录警告并回退默认行为 |
| `trusted_proxies` | 空 | 可信代理的 CIDR 列表（如 `["10.42.0.0/16"]`）。**网关之后必须配**，否则取到的是网关 IP；支持环境变量 `TENON_SERVER_TRUSTED_PROXIES`（逗号分隔） |
| `trust_proxy` | `false` | 旧开关：`true` 等于信任任意来源的 `X-Forwarded-For`，可被伪造绕过限流。仅为兼容保留 |
| `tls_cert` / `tls_key` | 空 | 同时配置则启用 HTTPS |

## 3. log

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `level` | `info` | `debug` / `info` / `warn` / `error` |
| `format` | `json` | `json`（便于采集）/ `console`（只在 stdout 是终端时彩色，管道仍输出 JSON） |
| `dir` / `filename` | `logs` / `tenon.log` | 落盘位置；`dir: ""` 关掉文件出口，只写 stdout |
| `max_size_mb` | `64` | 单文件大小上限，超出轮转 |
| `max_age_days` | `14` | 保留天数 |
| `max_backups` | `30` | 最多保留文件数 |
| `compress` | `true` | 轮转后 gzip。tail 型采集器不读归档，容器形态建议关掉 |
| `console` | `true` | 是否输出到 stdout。**容器形态必须为 true**，否则日志只落在容器内 |
| `caller` | `true` | 是否记录调用位置 |
| `redact` | `true` | 敏感字段掩码（口令、令牌、手机号、邮箱、证件、SQL 常量归一化） |
| `sampling_initial` | `100` | 每秒每类日志全量条数；`0` 关闭采样 |
| `sampling_thereafter` | `100` | 超出后每 N 条留 1 条；`<=1` 不采样 |

采样只作用于 Warn 及以下，**Error 及以上全量保留**——异常风暴时被丢掉的恰恰是最该
留下的那几条。

容器形态的推荐配置（只写 stdout，由运行时日志驱动交给采集端）：

```yaml
log:
  dir: ""
  console: true
```

等价的环境变量是 `TENON_LOG_DIR=""`：空字符串是显式覆盖，不会退回默认 `logs` 目录。

## 4. db

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `driver` | 空 | `sqlite` / `mysql` / `postgres`；留空按 `dsn` 自动推断 |
| `dsn` | `data/tenon.db` | 见下方示例 |
| `max_open_conns` | `50` | 连接池上限（实际最小值 10） |
| `max_idle_conns` | `10` | 空闲连接（实际最小值 5） |
| `conn_max_lifetime` | `1h` | 连接最大存活 |
| `conn_max_idle_time` | `10m` | 空闲连接回收 |
| `slow_threshold` | `200ms` | 慢 SQL 阈值，超过记 Warn |
| `log_level` | `warn` | GORM 日志级别，`info` 会打印全部 SQL |
| `auto_migrate` | `true` | 启动自动建表/加列（生产建议关掉，用脚本迁移） |
| `seed` | `true` | 首次启动写入内置菜单/部门/字典/账号（有用户则跳过） |

DSN 示例（`driver` 均可省略）：

```yaml
# SQLite：框架自动附加 busy_timeout / WAL / synchronous=NORMAL
dsn: data/tenon.db

# MySQL：DSN 含 @tcp( 或 @unix( 即识别
dsn: tenon:Tenon@123456@tcp(127.0.0.1:3306)/tenon?charset=utf8mb4&parseTime=True&loc=Asia%2FShanghai

# PostgreSQL：以 postgres:// 开头，或含 host= 与 dbname=
dsn: postgres://tenon:Tenon@123456@127.0.0.1:5432/tenon?sslmode=disable
# 也支持 key=value 形式
dsn: host=127.0.0.1 user=tenon password=Tenon@123456 dbname=tenon port=5432 sslmode=disable TimeZone=Asia/Shanghai
```

推断规则：`mysql://`、`mysql:`、含 `@tcp(` / `@unix(` → MySQL；`postgres://`、
`postgresql://`、含 `host=` 且含 `dbname=` → PostgreSQL；其余按 SQLite 处理。

## 5. 缓存（cache / redis / cache.kv）

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `cache.type` | `auto` | `auto` / `local` / `redis` / `cloudflare_kv`；`auto` 时优先 Redis，其次 `cache.kv`，都没有用进程内 LRU。同时配置 Redis 与 KV 时必须显式指定，否则启动失败 |

Redis 参数：

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `addr` | 空 | **填写地址即启用**；留空使用进程内 LRU 缓存 |
| `enabled` | 空（自动） | 可选，显式 `false` 关闭；`true` 时 `addr` 留空则用 `127.0.0.1:6379` |
| `optional` | `false` | 连接失败时是否降级为进程内缓存；默认直接启动失败 |
| `password` / `db` | 空 / `0` | 认证与库号 |
| `pool_size` | `32` | 连接池（实际最小值 16） |
| `prefix` | `tenon` | 键前缀，便于多环境共用实例 |
| `dial_timeout` / `read_timeout` | `3s` | 超时 |
| `local_size` | `100000` | 本地缓存容量（未启用 Redis 时生效） |

> 配置了 `addr` 却连不上时默认**启动失败**，而不是悄悄改用本地缓存——否则多实例
> 下验证码、登录失败计数、限流、任务锁会各自为政。确实需要容错时显式设
> `optional: true`，并在日志中确认降级。
>
> 启用 Redis 后，限流与定时任务锁自动切换为分布式实现，无需额外配置。

### 5.1 Cloudflare Workers KV（cache.kv）

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `cache.kv.account_id` | 空 | Cloudflare 账户 ID（32 位） |
| `cache.kv.namespace_id` | 空 | Workers KV 命名空间 ID |
| `cache.kv.api_token` | 空 | API Token，权限需包含 Workers KV Storage Read + Write |
| `cache.kv.api_base` | `https://api.cloudflare.com/client/v4` | REST API 根地址，便于测试或代理 |
| `cache.kv.prefix` | `tenon` | 写入 KV 时的键前缀，与 Redis 前缀隔离 |
| `cache.kv.timeout` | `5s` | 单次 REST 请求超时 |
| `cache.kv.optional` | `false` | 启动探测（list keys）失败时是否降级为进程内缓存 |

`cache.type=cloudflare_kv`（别名 `kv` / `cloudflare`）或 `auto` 且三项必填齐全时启用。启动时用只读 list keys 探测凭据与命名空间，不可用时默认直接失败；`optional: true` 才降级为本地缓存。

**限制**（选型前必读）：KV 是最终一致存储，且不提供原子自增 / 条件写 / 列表订阅：

- `Incr` 采用读-改-写，非原子；登录失败计数等强一致场景多实例会并发偏差，请用 Redis；
- 分布式锁与分布式限流仍回落到进程内实现（`Lock` / `NewLimiter` 只对 Redis 启用分布式版本）；
- TTL 最小 60 秒，更短的过期时间按 60 秒写入；同一键每秒最多写入 1 次，超限返回 429；
- 键上限 512 字节、值上限 25 MiB；运维中心缓存管理的键体积恒为 0（KV 无单键大小接口），TTL 通过 list keys 读取；
- 不提供发布订阅，治理/路由变更广播需 Redis（未配置 Redis 时 `notify` 只在本进程内生效）。

```yaml
cache:
  type: cloudflare_kv
  kv:
    account_id: "<account_id>"
    namespace_id: "<namespace_id>"
    api_token: "<api_token>"
    prefix: tenon
```

## 6. jwt

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `secret` | 内置开发密钥 | **生产必须替换**，≥32 位随机串 |
| `issuer` | `tenon` | 签发者，解析时校验 |
| `access_ttl` | `2h` | 访问令牌有效期 |
| `refresh_ttl` | `168h` | 刷新令牌有效期 |

`app.env=prod` 时若仍使用内置密钥，启动直接失败（网关形态除外，因为网关不签发令牌）。

## 7. security

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `captcha_enabled` | `false` | 强制每次登录都要图形验证码（一般不必开，用下面的失败阶梯即可）；开启时 `/auth/signup` 同样要提交验证码 |
| `self_register_enabled` | `false` | 开放通用账号自助注册 `POST /api/v1/auth/signup`：校验用户名格式/口令强度/唯一性，创建用户并关联默认角色 `r_user`，直接签发登录态；不依赖 cnauth 的短信/邮箱验证码 |
| `max_login_fail` | `5` | 旧阈值，`fail_lock_after` 未配置时作为锁定阈值 |
| `fail_captcha_after` | `3` | 失败到该次数起**要求验证码**（不锁定） |
| `fail_lock_after` | `8` | 失败到该次数起**锁定账号** |
| `pow_enabled` | `true` | 失败到 `fail_captcha_after × 2` 起追加 PoW 挑战 |
| `pow_difficulty` | `16` | PoW 基础难度（sha256 前导零位数），随后续失败每 3 次 +2，上限 24 |
| `lock_duration` | `15m` | 锁定时长 |
| `password_min_len` | `8` | 密码最小长度 |
| `password_strength` | `2` | 1 仅长度 / 2 字母+数字 / 3 大小写+数字+符号 |
| `data_encrypt_key` | 空 | AES-256-GCM 密钥，用于 TOTP 密钥与敏感参数；空则复用 `jwt.secret` |
| `session_single` | `false` | 是否只允许一处登录 |
| `internal_token` | 开发环境占位值 | 服务间调用令牌（`X-Internal-Token`）；仅开发/测试环境回退到占位值，`app.env=prod` 必须显式配置（`TENON_SECURITY_INTERNAL_TOKEN`），否则启动失败 |

### 7.1 登录失败阶梯

不再「失败几次就锁账号」——那样攻击者故意输错别人的用户名就能把该账号锁掉。
改成三级：

| 失败次数 | 触发 | 用户感受 |
| --- | --- | --- |
| 1–2 | 无 | 正常提示密码错误 |
| ≥ `fail_captcha_after`（3） | 图形验证码 | 多输一次验证码，仍不锁定 |
| ≥ 3 × 2（6） | 追加 PoW 挑战 | 浏览器静默计算 50–500ms，无界面变化 |
| ≥ `fail_lock_after`（8） | 锁定该账号在此来源 | 按 `lock_duration` 解锁；换自己的网络仍可登录 |

PoW 求解规则：`sha256(challenge + ":" + nonce)` 的前导零位数 ≥ 难度，挑战一次性、
2 分钟过期。前端用同步 SHA-256 实现（`web/src/utils/pow.ts`），后端校验在
`internal/platform/authn/pow.go`，两侧规则必须一致——改分隔符或 nonce 的进制会
让前端永远算不出来。

### 7.2 锁定作用域：账号 + 来源

三个计数键各管一件事，混用任何一个都会出问题：

| 键 | 计数范围 | 用途 |
| --- | --- | --- |
| `login:fail:u:<用户名>` | 账号全域（跨所有 IP） | 只在「账号被分布式爆破」时并入难度，**不参与锁定** |
| `login:fail:ip:<来源>` | 来源全域（跨所有账号） | 触发验证码，防扫号；不参与锁定 |
| `login:fail:u:<用户名>:ip:<来源>` | 账号 + 来源 | **硬锁的唯一依据** |

为什么硬锁不看账号：锁在账号上时，任何人从任何 IP 输错别人的用户名 8 次就能把
该账号锁死，而且每补一次失败就重置 TTL——等于可以永久锁住一个账号。这比爆破
便宜得多，是标准的锁定型 DoS。锁在 `(账号, 来源)` 上之后，攻击者只能锁住
「他自己这个 IP 登这个账号」，受害者从自己的 IP 登录完全不受影响。

那换 IP 是不是就绕过了？每换一次 IP 只换来 8 次尝试机会，而账号全域计数跨 IP
累加，PoW 难度按它升级（上限 24 位 ≈ 1600 万次哈希），再叠上认证入口按 IP 的
额度（IPv6 聚合到 `/64`），分布式爆破的边际成本并不划算。

**分布式爆破的兜底**：每个 IP 只试一两次时组合键与来源键都到不了阈值。账号全域
失败达到 `fail_lock_after × 6`（默认 48）后，该账号的**所有来源**都追加一次 PoW。
这不是锁定——受害者仍能登录，只是多算一次哈希；攻击者换 IP 也逃不掉。

登录成功后的清理也有讲究：只清账号相关两个键，**不清来源键**。否则攻击者用自己
的合法账号成功登录一次，就能把整个 NAT 出口的扫号计数一起抹掉。

被锁时会记 `tenon_auth_lockout_total{scope="account_source"}` 并写一条 `Warn`
日志（带用户名与来源 IP）。指标不带用户名——攻击者用随机用户名会把标签基数打爆。

### 7.3 个人资料自助修改（profile）

`profile.*` 是系统内置参数，存放在「参数配置」（`sys_config`，参数配置 → 个人资料分组），默认全部 `true`；关闭后个人中心对应字段禁用，接口拒绝修改并返回 403，管理员用户接口不受影响。修改后立即生效（`config:values` 与参数列表缓存同步失效）。

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `profile.avatar_editable` | `true` | 是否允许上传/更换/移除头像（`POST /api/v1/auth/profile/avatar` 与 `avatar` 字段） |
| `profile.nickname_editable` | `true` | 是否允许修改昵称 |
| `profile.real_name_editable` | `true` | 是否允许修改姓名 |
| `profile.email_editable` | `true` | 是否允许修改邮箱 |
| `profile.phone_editable` | `true` | 是否允许修改手机号 |
| `profile.gender_editable` | `true` | 是否允许修改性别 |

`GET /api/v1/auth/profile` 返回的 `editable` 对象即上述开关的当前值，前端据此展示与禁用输入。头像上传按文件内容嗅探类型（不支持 SVG），单张上限 2MB。

### 7.4 系统参数类型与内置保护

「参数配置」的参数值带类型：`string` / `text` / `int` / `float` / `bool` / `select` / `json` / `theme`。前端按类型渲染控件（布尔用开关、枚举用选择器、数字用步进输入、主题/JSON 用文本域），提交前后端按同一套规则校验（整数范围、下拉候选、主题 JSON 规范化等）。

以下内置参数由代码登记并在启动时自动补齐，不能删除，也不能修改参数名、分组、类型与权限属性，只能修改参数值：

| 分组 | 键 | 类型 | 默认值 |
| --- | --- | --- | --- |
| basic | `site.name` | string | `Tenon 企业管理平台` |
| basic | `site.copyright` | string | `© 2026 Tenon Framework` |
| security | `security.password.min_len` | int（6–64） | `8` |
| security | `security.login.max_fail` | int（0–100） | `5` |
| storage | `upload.max_size_mb` | int（1–1024） | `20` |
| mail | `mail.from_name` | string | `Tenon 通知` |
| ui | `ui.theme.default` | theme | 空 |
| profile | `profile.*`（6 项） | bool | `true` |

其中 `site.name` 是管理端展示名的权威来源：浏览器标题、登录页与侧栏品牌名均读取它（`/public/environment` 与 `/public/config` 下发），为空时回落到 `app.name`；服务端在返回 `index.html` 时直接把 `<title>` 替换为该值，前端首屏同步前不会闪回占位标题。在「参数配置 → 基础 → 站点名称」修改后保存即刷新标题与品牌名。

自定义参数新增/编辑时可选择值类型、填写下拉候选项；自定义参数仍支持删除与改名。

## 8. storage

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `type` | `auto` | `auto` / `local` / `s3` / `r2`；`auto` 时依次看 `s3` 与 `r2` 配置 |
| `local_dir` | `data/uploads` | 本地存储根目录，按 `yyyy/MM/dd` 分目录 |
| `base_url` | `/uploads` | 本地文件对外前缀 |
| `max_size` | `20971520`（20MB） | 单文件上限 |
| `allow_ext` | 见下 | 扩展名白名单；留空即用内置清单 |

对象存储（`s3`）参数，兼容 MinIO、阿里云 OSS、AWS S3、腾讯云 COS：

| 键 | 说明 |
| --- | --- |
| `endpoint` | `host:port`，也可写 `https://host`，会解析出 TLS 开关 |
| `region` | 区域，MinIO 可留空，AWS 必填 |
| `bucket` | 桶名，不存在时启动自动创建 |
| `access_key` / `secret_key` | 访问密钥；都留空时使用云实例角色（IAM） |
| `use_ssl` | 是否使用 HTTPS，默认 `true`（`endpoint` 带 scheme 时以 scheme 为准） |
| `public_url` | 对外访问前缀，如 CDN 域名；留空按 `endpoint/bucket` 拼接 |

内置白名单：`.jpg .jpeg .png .gif .webp .bmp .pdf .doc .docx .xls .xlsx .ppt
.pptx .txt .csv .md .json .xml .zip .rar .7z .tar .gz .mp4 .mp3 .wav`。
**不含 `.svg`**：它是可执行脚本的文档类型，放在同源静态目录会形成存储型 XSS。
需要放宽就改 `allow_ext`（配置中心可改，保存即生效），但别加回 svg。

```yaml
storage:
  type: auto            # 填了 endpoint 与 bucket 就自动走对象存储
  s3:
    endpoint: "minio.internal:9000"
    bucket: "tenon"
    access_key: "..."
    secret_key: "..."
    use_ssl: false
```

> 文件下载始终走 `GET /api/v1/files/:id/download`（带权限校验），`url` 字段仅用于
> 展示；如果桶是私有的，直接访问该 URL 会 403。
>
> 多实例部署请使用对象存储：本地磁盘只有当前实例可见，`runtime.stateless` 会给出告警。

### 8.1 Cloudflare R2（storage.r2）

R2 通过 S3 兼容 API 接入，固定 `region=auto`，使用 R2 API Token 生成的 Access Key ID / Secret Access Key。**存储桶需要在 Cloudflare 控制台预先创建**，启动时只校验存在性，不自动建桶。

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `storage.r2.account_id` | 空 | Cloudflare 账户 ID；未填 `endpoint` 时用它推导 `https://<account_id>.r2.cloudflarestorage.com` |
| `storage.r2.bucket` | 空 | R2 桶名（需先创建） |
| `storage.r2.access_key` | 空 | R2 Access Key ID |
| `storage.r2.secret_key` | 空 | R2 Secret Access Key（与 access_key 同时必填） |
| `storage.r2.public_url` | 空 | 浏览器可访问前缀：自定义域名或 `https://pub-xxxx.r2.dev`；留空按 `endpoint/<bucket>` 拼接待签名的 S3 地址 |
| `storage.r2.endpoint` | 空 | 可选，覆盖 S3 API 地址（如私有网关或测试用 mock） |

```yaml
storage:
  type: r2
  r2:
    account_id: "<account_id>"
    bucket: "tenon-files"
    access_key: "<access_key_id>"
    secret_key: "<secret_access_key>"
    public_url: "https://files.example.com"
```

> R2 的 S3 端点 `*.r2.cloudflarestorage.com` 不对外公开，`url` 字段若要能被浏览器直接打开，请配置自定义域名或 `public_url`；文件下载走 `GET /api/v1/files/:id/download` 时不依赖公开访问。`storage.type=auto` 且同时配置了 S3 与 R2 时优先 S3，建议显式写 `type`。迁移到 R2 前写入本地的历史文件仍可通过保存的 `storage=local` 读取。

### 8.2 mail

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `provider` | `smtp` | `smtp` 走 SMTP；`mock` 只把邮件写入日志（本地联调，无需 host） |
| `host` | 空 | smtp 下**填写即启用**；留空不创建实例 |
| `enabled` | 空（自动） | 可选，显式 `false` 关闭 |
| `port` | `587` | 465 走隐式 TLS（SMTPS），其它端口按服务端能力 STARTTLS |
| `username` / `password` | 空 | 留空表示不认证（内网中继） |
| `from` | `noreply@host` | 发件人；账号是邮箱时默认取账号 |
| `tls` | `true` | 是否启用 TLS |

## 9. cors

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `allow_origins` | `["*"]` | 生产建议收敛为具体域名 |
| `allow_methods` | GET/POST/PUT/PATCH/DELETE/OPTIONS | |
| `allow_headers` | Origin/Content-Type/Authorization/X-Requested-With/X-Trace-Id | |
| `expose_headers` | X-Trace-Id / Content-Disposition | 让前端能读到 traceId 与下载文件名 |
| `allow_credentials` | `false` | 与 `*` 源互斥，需要 Cookie 时改具体域名 |
| `max_age` | `86400` | 预检缓存秒数 |

## 10. rate_limit

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `enabled` | `true` | 令牌桶限流 |
| `rps` / `burst` | `200` / `400` | 每秒补充速率与桶容量（登录用户维度） |
| `by_user` | `true` | 登录后按 `user_id` 限流 |
| `ip_rps` / `ip_burst` | `100` / `200` | 匿名请求的 **IP 硬上限**。IPv6 自动聚合到 `/64` |
| `device_rps` / `device_burst` | `10` / `20` | 匿名的 `IP + 设备指纹` 细分额度 |
| `auth_rps` / `auth_burst` | `10` / `100` | 认证入口与公开写入口的独立额度 |

### 10.1 限流维度

| 场景 | 维度 | 说明 |
| --- | --- | --- |
| 已登录 | `user_id` | 可追溯、可封号；不再消耗匿名额度 |
| 匿名 / 公开接口 | `IP` 硬上限 + `IP+指纹` 细分 | 双桶，任一超限即拒 |

- **IP 桶是安全边界**：指纹可以伪造，出口 IP 不能（至少要先换出口）。所以 `ip_rps`
  必须显著大于 `device_rps × 预期设备数`，否则设备桶永远先撞，硬上限形同虚设。
- **指纹只做分摊**：由完整 `User-Agent`（含版本）+ `Accept-Language` +
  `Sec-CH-UA-Platform` + `Sec-CH-UA-Mobile` 哈希得到。并入版本号是为了区分度——
  代价是浏览器升级后该设备换一份新额度，这是有意取舍（额度只会更宽松，不会误拒）。
  同型号同浏览器会碰撞，后果是「两人共用一份额度」而非「一人拿双倍」，对正常用户安全。
- **被拒可见**：每次拒绝都会让 `tenon_rate_limit_denied_total{scope}`
  （`ip` / `device` / `user` / `auth` / `pub`）+1，并在访问日志里带
  `ratelimit_scope` 字段。`device` 桶持续增长通常意味着指纹碰撞或单设备滥用。
- **IPv6 按 `/64` 聚合**：一个用户通常控制整个 `/64`，按单地址限流换一个地址就能绕过。
- **认证入口的 `auth_burst` 从 20 提到 100**：NAT 出口的整点集体登录是瞬时突发，
  令牌桶的 `burst` 决定突发容忍、`rps` 决定长期速率，只该放宽前者。
- 匿名数据可丢弃：公开写入口（埋点）超限时静默返回 204，不返回 429。

管理端可以在「参数配置」里热更新这些值，下一个请求即生效。

## 11. metrics

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `enabled` | `true` | 暴露 Prometheus 指标 |
| `path` | `/metrics` | 指标路径 |
| `token` | 空 | 非空时需 `Authorization: Bearer <token>` 才能抓取 |

### 11.1 news

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `retention_days` | `7` | 资讯保留天数。超期由 `news.cleanup` 任务物理删除，查询侧也会强制加上该时间窗 |
| `premium` | `false` | 高级内容会员控制：开启后带 `premium` 标记的资讯详情要求登录且拥有 `news.premium` 会员权益（列表仍可看摘要） |
| `free_window_days` | `0` | 非会员可见的历史天数上限；0 不限制。会员始终可见完整保留期 |

调整保留期后无需重启：清理任务与查询侧都实时读取该值。若某个任务需要不同口径，
可在定时任务的参数里显式传 `{"days": N}` 覆盖。

### 11.2 audit

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `drop_policy` | `drop` | 审计异步队列满载策略：`drop` 立即丢弃并计入 `tenon_audit_dropped_total`；`block` 最多等待 200ms 背压再丢弃（适合强合规场景）。队列容量 1024，后台批量 100 条 / 1s 落库 |

## 12. micro

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `mode` | `mono` | `mono` / `gateway` / `service` |
| `modules` | `[]` | service 形态下启用的模块，空表示全部 |
| `timeout` | `5s` | 网关转发与客户端超时 |
| `retries` | `2` | 失败重试次数 |
| `registry.type` | `static` | `static`（配置）/ `dns`（K8s Headless） |
| `registry.endpoints` | `[]` | 形如 `tenon-core=10.0.0.1:9000,10.0.0.2:9000` |
| `registry.dns_suffix` | 空 | 形如 `tenon.svc.cluster.local:9000` |
| `registry.interval` | `30s` | DNS 解析缓存时长 |
| `routes` | `[]` | 网关转发规则：`host`（可选，精确域名或 `*.example.com`）/ `prefix` / `service` / `targets` / `strip_prefix` |
| `breaker.*` | `enabled=true, max_failed=10, interval=30, timeout=15` | 熔断参数 |

网关路由也可以用环境变量简化：

```bash
TENON_GATEWAY_ROUTES="/api/v1=tenon-core,/uploads=tenon-file"
```

### 12.0 治理订阅（gov）

数据面订阅治理控制面时才需要这一段；`enabled: false` 或 `control_url` 留空表示
纯静态路由。

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `enabled` | `true` | 订阅开关；关闭后完全不访问控制面 |
| `control_url` | 空 | 控制面地址，必须是 `http(s)://host[:port]`，写错启动即失败 |
| `poll_interval` | `5s` | SSE 断连后的兜底轮询；要求 ≥ `100ms`（写裸数字会被当成纳秒） |
| `snapshot_file` | `data/gov-snapshot.json` | 本地快照，控制面不可用时靠它启动 |
| `service_name` | 空 | 数据面在服务目录里的名字（标识符，≤64）；留空时网关取 `tenon-gateway`，单体/领域服务取 `tenon-core` |
| `self_service` | `tenon-core` | 控制面自身登记用的服务名（标识符，≤64） |
| `announce` | `true` | 是否把自己注册为实例 |
| `advertise_addr` | 空 | 对外声明的主机名；留空取主机名 |
| `drain_delay` | `5s` | 停机时摘流后等待实例表传播的时长，上限 `1m` |
| `snapshot_parts` | 空 | 数据面声明的快照分区（最小权限）：`route` / `registry` / `config:<namespace>`；为空兼容拉取全部，网关默认只订阅 `route,registry`。支持 `TENON_GOV_SNAPSHOT_PARTS`（逗号分隔） |

`drain_delay` 是**停机预算的第一段**：进程收到 SIGTERM 后先把自己标记为
`draining`，再等这么久才关监听。SSE 通道通常毫秒级就把新实例表推下去，
但轮询兜底最长要一个 `poll_interval`，所以这个值不应短于它。设成 0 只在
单机调试时合理——生产上等于不留传播时间，请求会打到已经没人接的端口。

总停机时间 ≈ `drain_delay` + `server.shutdown_timeout`（默认 15s）+ 2s 余量，
容器编排的 `terminationGracePeriodSeconds` 要大于这个和，否则会在排空途中被强杀。

启动期还会校验 `micro.mode`（mono/gateway/service）、`server.mode`
（debug/release/test）、`log.level` 与 `app.timezone`：这些值写错的后果都是
"启动成功但行为不对"，因此统一在 `Config.Validate` 里 fail-fast。

---

## 12.1 modules（业务模块启停）

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `modules.enabled` | `[]` | 空表示全部启用；非空时作为白名单，只启用列出的模块。也可在管理端「运维中心 → 运行参数」勾选 |

- **依赖自动补齐**：启用某模块时会自动启用它依赖的模块（`news` → `apikey` + `job`，
  `user` → `role` → `menu`，`cluster` → `configcenter`）。
- **基础模块常驻**：`auth` / `config` / `dict` / `notice` / `environment` 因公开路由依赖，
  始终启用。
- **未知模块 fail-fast**：列出不存在的模块名会在装配阶段直接拒绝启动，并打印可用清单。
- **与 `micro.modules` 的关系**：`micro.modules` 仅在 `micro.mode=service` 生效；
  `modules.enabled` 在 mono 模式也能裁剪，两者同时配置时以 `micro.modules` 为准。

### 关闭一个模块会发生什么

模块开关是完整闭环，不只是隐藏路由：

| 影响面 | 关闭后 | 重新启用后 |
| --- | --- | --- |
| API 路由 | 不挂载，访问返回 404 | 恢复 |
| 侧边栏菜单 | 内置菜单置为停用（不删除） | 恢复原状态，管理员改过的名称与排序不丢 |
| 数据表 | 新库不建表；已存在的表保留 | 缺失的表自动补建 |
| 定时任务 | 不再补种该模块的清理任务 | 恢复补种 |
| 后台循环 | 调度器、集群心跳等不启动 | 恢复启动 |
| 前端页面 | 页面仍在包里，但前端按 `/public/modules` 的启用集合守卫：菜单不显示，直链落 404 | 恢复可达 |

之所以「停用菜单」而不是删除：重新启用后角色授权、管理员自定义的名称与排序都还在。
已建的表同理，关闭模块不会删数据。

版本化迁移是一次性的，模块先关后开时 baseline 不会回头执行，因此启动时会对
「已启用但表不存在」的可选模块补一次幂等建表，不修改已有表结构。

### 在管理端调整

`运维中心 → 运行参数` 提供逐个模块的勾选开关，不需要改文件：

- **优先级**：管理端保存的值写进覆盖表，优先级高于配置文件（见第 13 节）。
  想让配置文件重新生效，点该区域的「恢复配置文件值」删掉覆盖行。
- **需重启**：模块开关决定装配范围，只能在启动时生效，因此标记为「需重启」。
  保存后接口返回 `needRestart`，页面会提示并可直接下发「重启全部节点」。
- **依赖与常驻**：勾选时前端按 `dependsOn` 自动补依赖，取消时级联移除依赖它的模块，
  与后端解析规则一致；基础模块置灰不可取消。
- **非法值当场拒绝**：保存时会逐项校验模块名，避免写错一个名字导致下次启动 fail-fast 起不来。
- **当前运行**：页面展示的是实际启用集合（依赖补齐后），与勾选不一致说明改动还没重启。

装配顺序为此做了调整：先打开数据库、读取覆盖表，再解析模块白名单。因此
`modules.enabled` 存在 `sys_runtime_config` 里也能在启动阶段生效。

> 注意：把 `configcenter` 自己取消勾选并重启后，配置页会消失，只能改配置文件或
> 直接改覆盖表。覆盖表本身在底座表里，不会跟随模块关闭而不建，所以白名单不会
> 因为「关掉配置中心」而丢失，重启后模块不会静默恢复成全开。

### 发行版裁剪示例

只保留后台管理与运维控制台，去掉资讯、消息、会员、API 密钥与工作台：

```yaml
modules:
  enabled: [auth, config, dict, notice, user, role, menu, dept,
            job, file, audit, monitor, routemanage, cacheadmin,
            maintenance, configcenter, cluster]
```

实测效果：路由 172 → 126，内置菜单停用 23 条（侧边栏 30 → 22 项），
定时任务 5 → 3，被裁模块的接口全部 404。表与数据保留，重新启用后原样恢复。

### 两层裁剪：运行期开关 vs 编译期裁剪

Go 里裁剪有两条独立路径，别混在一起：

| | 运行期开关（`modules.enabled`） | 编译期裁剪（发行版导入清单） |
| --- | --- | --- |
| 作用 | 同一份二进制按配置关掉模块 | 不导入的模块不进入二进制 |
| 生效 | 保存后重启 | 重新编译 |
| 效果 | 路由、菜单、建表、任务、循环都不生效 | 代码根本不存在，体积与攻击面都变小 |
| 适合 | 同一发行版交付不同客户，按需开功能 | 做精简发行版、把演示业务整块摘掉 |

编译期裁剪改的是产品清单：`internal/distribution/<产品>/*.go` 只有空白导入，
删一行就少一个模块的全部代码——路由、表、菜单、任务、后台循环一并消失。
默认产品只收通用后台能力（登录、RBAC、组织、运维控制台、消息/会员/API 密钥/资讯/服务治理），
国内能力（自助注册/短信登录、会员充值）不在默认产品中，是独立的可选模块；
`tenon-msg` 已显式收录它们。

运行期实际启用集合通过匿名接口 `GET /api/v1/public/modules` 暴露（含常驻模块与依赖补齐），
前端挂载前取一次，用它决定页面与软调用是否可用。编译期清单只说明"代码在不在二进制里"，
不说明"这次部署开没开"。

> 没有生成器，也没有构建标签。产品定义就是代码：一个包一份导入清单，
> 加一个 `cmd/<产品>/main.go` 调用 `bootstrap.Main`。清单入库，可 review、可 diff，
> `go build ./...` 一次覆盖全部产品。旧的 `cmd/distgen` + `profile.go` + `-tags profile`
> 已经删除——它把产品定义放在 gitignore 生成文件里，CI 只能校验默认版。

### 现有产品

| 产品包 | 产物 | 模块数 | 定位 |
| --- | --- | --- | --- |
| `internal/distribution/tenon` | `bin/tenon` | 28 | 默认版：后台 + 运维 + 会员/资讯/服务治理 |
| `internal/distribution/base` | `bin/tenon-base` | 20 | 基础版：只有后台管理与运维 |
| `internal/distribution/gov` | `bin/tenon-gov` | 23 | 治理面：Base + 注册发现/动态路由/配置中心/集群协同 |
| `internal/distribution/msg` | `bin/tenon-msg` | 25 | 消息管理：内容中台（资讯推送/查询 + 开放密钥）+ 邮箱注册 + 会员/充值 |

```bash
make modules          # 看有哪些模块、谁依赖谁；+ 为默认产品不含
make check-dist       # 校验全部产品的依赖闭包（缺依赖、常驻缺失即失败）
make build            # 默认产品（全量前端 + bin/tenon）
make dist-base        # 基础版
make dist-gov         # 治理面
make dist-msg         # 消息管理（内容中台 + 注册 + 会员/充值）
make dist             # 全部产品构建
```

`dist-<产品名>` 是一条通用规则：产品名就是 `internal/distribution/` 下的目录名，
Makefile 不为任何产品写单独目标，`PRODUCTS` 也从 `cmd/` 下的启动入口自动发现。

### 新增一个产品

```bash
cp -r internal/distribution/base internal/distribution/acme   # 1. 复制清单
$EDITOR internal/distribution/acme/acme.go                    #    改包名、改导入、改 Name
mkdir cmd/tenon-acme                                          # 2. 加启动入口
```

```go
package main

import (
	"github.com/MITEZ360/tenon/internal/bootstrap"
	"github.com/MITEZ360/tenon/internal/distribution/acme"
)

func main() { bootstrap.Main(acme.Name, acme.Product) }
```

不用改 Makefile：`make check-dist`、`make build-products`、`make dist-acme`
都会自动发现它（产品名取 `cmd/` 目录名去掉 `tenon-` 前缀，即 `acme`）。
整个流程没有一处手工清单——产品由代码里的两个文件定义，其余全部推导。

### 三道闸门

| 闸门 | 检查什么 | 何时 | 违反后果 |
| --- | --- | --- | --- |
| 静态 | 业务模块之间不得实体导入（白名单为空，零例外） | `make check-arch` | 构建失败 |
| 装配 | 模块依赖闭包完整、`Need` 的提供方在消费方依赖闭包里 | `make check-dist` / 进程启动 | 闭包不完整直接报错；服务索取不一致阻断启动 |
| 前端 | 模块名在后端存在、页面 import 的接口 ↔ 归属模块 ↔ 声明 ↔ 产品清单 一致；菜单路径有页面、权限点已声明 | `make web`、`make verify` | 构建失败 |

前端清单也不再单独维护：`make web PRODUCT=tenon-base` 会执行
`go run ./cmd/tenon-base -print-modules` 取回后端编译进来的模块名，
前端裁剪与后端二进制用的是同一份事实。

发行版名不只是一个标签：启动横幅、`-version` 输出都会带上它，便于在机器上
区分同时部署的多个版本：

```bash
$ ./bin/tenon-base -version
Tenon Base 1.0.0 (b864f62 2026-11-25T13:40:14Z)
```

`make dist-base` 产物为 `bin/tenon-base`，发行版名 `Base`
（`internal/distribution/base/base.go` 里的 `const Name`）。它不含会员、资讯、
充值、自助注册、开放密钥、集群协同，前端按同一份模块清单裁剪，可选模块页面
不生成 chunk。页面里要不要显示某个入口，统一问 `hasModule('<模块名>')`，
不另设发行版开关。

`make dist-gov` 产物 `bin/tenon-gov`，发行版名 `Gov`：Base 的后台能力 +
`registry` `route` `govconfig`（配置中心）`cluster`（集群协同），再加 Base 也有的
`configcenter`（运行参数）`configclient`（配置中心客户端），去掉 `routemanage`，共 23 个模块。
它是一台可独立部署的治理控制台，配套配置
`configs/config.gov.yaml`（端口 9020、库 `data/tenon-gov.db`、`gov.self_service: tenon-gov`），
详见 [governance.md](governance.md) §12.1。

`make dist-msg` 产物 `bin/tenon-msg`，发行版名 `Msg`：Base 的后台能力 + `news` `apikey`
+ `cnauth`（邮箱注册）`membership`（会员等级/权益）`recharge`（充值）。配套配置
`configs/config.msg.yaml`（端口 9040、库 `data/msg.db`）。它独立运行，不依赖治理面，
是唯一的「内容 + 用户运营」发行版（原 `content` 发行版已并入）：上游用 `news:ingest`
密钥推送，开放读接口默认公开（不登录也可读），可在后台「路由管理」收紧为 `api_key`
（此时下游读接口需要 `news:read` scope）；只做内容中台时关闭 `cn.register_enabled`
等注册开关即可。邮箱注册只允许 `cn.email_domains` / `cn.email_allowlist` 内的地址，
手机短信注册留待后续。`news.premium` 开启后带 `premium` 标记的消息详情仅对拥有
`news.premium` 会员权益的用户开放，`news.free_window_days` 可限制非会员可见的历史窗口。
资讯的保留窗口由 `news.retention_days` 控制，该值同时决定"多久以前的数据推送时会被直接拒收"——
当长期档案用时记得调大。

### 资讯中心：可裁剪的独立模块

`news` 的全部代码仍在 `internal/modules/news`（`service.go` + `handler.go` +
`module.go`），默认产品导入它，Base / Gov 不导入：

| 影响面 | 默认发行版 |
| --- | --- |
| 路由 | `/api/v1/news*`、`/api/v1/news-sources`、`/api/open/v1/news*` 全部 404 |
| 数据表 | 新库不建 `news_source` / `news_category` / `news_article` |
| 菜单 | 资讯中心目录与其页面不出现；旧库里这些内置菜单被自动停用 |
| 配置中心 | 「资讯」分组整组隐藏（配置项带 `Module` 归属，模块不在发行版就隐藏） |
| 定时任务 | `news.cleanup` 不补种 |
| 模块开关 | 配置中心的候选清单里没有 `news`（代码都不在，勾了也没用） |

要做"只有内容、没有会员"的产品，就复制 `internal/distribution/msg` 并删掉
`cnauth` / `membership` / `recharge` 的导入（也可同时删 `configclient`）；要验证某个组合能不能跑，用 `make check-dist` 加
`go build ./cmd/<产品>`，不需要先改任何全局清单。

> 包是裁剪的最小单位。`system` 包同时注册了 `dict` / `config` / `notice` /
> `environment` 四个模块，导入它就会把四个都带进来——它们本来就是常驻模块，
> 没有实际影响。若将来某个包内含多个**可选**模块，包级裁剪后会全带进来，
> 那时应把可选模块拆到独立包，而不是靠运行期开关掩盖。

### 国内能力：两个可选模块

中国大陆常用的注册/短信与支付/充值做成两个模块，`catalog` 收录；默认发行版不含，
`tenon-msg` 已内置它们（含 `membership`）：

| 模块 | 依赖 | 内容 |
| --- | --- | --- |
| `cnauth` | `auth` | 邮箱注册（验证码 + 域名/白名单）、短信注册/登录、找回密码 |
| `recharge` | `membership` | 等级售价、充值下单、微信/支付宝回调、订单管理 |

```bash
# 典型用法：直接使用内置 tenon-msg，或复制 tenon 产品包加上 cnauth / recharge 再建一个 cmd 入口
cp -r internal/distribution/tenon internal/distribution/cn
# 在 internal/distribution/cn/cn.go 里补两行空白导入，然后把 Name/Product 改成 "CN"
```

体量与边界和资讯中心一致：

| 影响面 | 默认发行版 |
| --- | --- |
| 路由 | `/api/v1/auth/register`、`/api/v1/auth/email/code`、`/api/v1/auth/sms/code`、`/api/v1/auth/login/phone`、`/api/v1/pay/notify/*`、`/api/v1/recharge/*` 全部 404 |
| 数据表 | 新库不建 `cn_sms_code` / `cn_email_code` / `cn_recharge_order` / `cn_payment_config` |
| 菜单 | 充值订单与支付配置按钮不出现 |
| 配置中心 | 「注册与验证」「支付」两组整组隐藏 |
| 登录页 | `public/cn-config` 404，注册入口保持隐藏 |

两点实现细节：

- 平台库 `internal/platform/sms`、`internal/platform/pay` 不算模块，只在被模块
  引用时进二进制；会员等级表的 `price` 列由迁移 v9 无条件加上（列在默认版里恒为 0，
  不装配 `recharge` 时没有读取方）。
- 微信/QQ 的 OAuth 协议适配留在 `auth` 模块内部，由 `oauth.providers[].protocol`
  驱动；不填 `protocol` 时走标准 OAuth2，行为与之前一致。因此“第三方登录”不需要
  额外模块，只要配置。

### 遗留菜单会被自动停用

先用全量版跑过、再换成精简版时，数据库里还留着被裁模块的菜单记录。
启动时会把这些「不在当前发行版内」的内置菜单置为停用（`status=0`），
不是删除，换回全量版后原样恢复。

判据是菜单 ID 的 `m_` 前缀：内置菜单一律以 `m_` 开头，管理员自建菜单用
雪花 ID，脚本按模块停用内置菜单时不会误伤手工建的菜单。**这也是内置菜单
必须保留 `m_` 前缀的原因**——换成别的 ID 规范就会被当成自建菜单而漏掉。

> 数据库里两条历史遗留菜单（`m_recharge`、`m_recharge_pay_config`）不属于
> 任何模块，会在每次启动时被停用。这是预期行为，不是误伤。


### 模块如何自描述

每个模块包里有一个 `module.go`，在 `init()` 里声明自己的一切：

```go
func init() {
    modulekit.Register(modulekit.Spec{
        Name:      "news",
        Label:     "资讯聚合",
        DependsOn: []string{"apikey"},
        Models:    []any{&model.NewsArticle{}, /* … */},
        Menus:     []modulekit.Menu{ /* 扁平声明，Parent 指向目录 */ },
        Jobs:      []modulekit.Job{{Handler: "news.cleanup", Cron: "15 * * * *"}},
        Setup:     setup,  // 构造服务、挂路由、注册任务实现
        Sync:      Sync,   // 每次启动的幂等数据补齐
    })
}
```

`Setup` 拿到的 `modulekit.Context` 只暴露平台能力（DB、Cache、Config、Log、
Storage、JWT、Authz、事件总线、路由快照、重启入口）与服务查找：

- `c.Authed/Public/Open(fn)` 声明路由，中间件由框架按组挂好；
- `c.Provide(modulekit.TokenX, svc)` 供其它模块取用，`modulekit.Need[T](c, modulekit.TokenX)` 取；
- `c.Job(handler, fn)` 注册任务实现；
- `c.OnStart/OnStop` 声明后台循环的生命周期；
- `c.After(fn)` 在全部模块装配完成后做跨模块注入。

模块之间**不允许互相 import**。需要别的模块的能力时，契约写在
`internal/platform/modulekit/contracts.go`：令牌用 `Token` 常量（不写字符串），
接口只描述消费方用到的方法，传输结构放同一个文件。

```go
// 1. 契约（contracts.go 里已有 TokenNotify / Notifier / Notice）
// 2. 提供方：Provide 一个收窄的适配器，不暴露完整 Service
c.Provide(modulekit.TokenNotify, noticeAdapter{svc})
// 3. 消费方：硬依赖用 Need，可选能力用 Optional（含 hasModule 语义的降级）
n, ok := modulekit.Optional[modulekit.Notifier](c, modulekit.TokenNotify)
// 4. 消费方 DependsOn 必须包含提供方，否则 AuditDeps 阻断启动
```

可选依赖只放宽"没人提供"，不放宽依赖声明：提供方一旦装进某个产品，消费方
没写 `DependsOn` 依然会在启动时被拦下。这样任一模块都能被单独裁掉。

### 新增一个模块

1. 新建 `internal/modules/<name>/`，实现 service 与 handler；
2. 写 `module.go`：`init()` 里 `modulekit.Register`（`Pkg` 填本包导入路径），`setup` 里挂路由；
3. 加进产品：在需要它的 `internal/distribution/<产品>/` 里加一行空白导入；
   谁都不需要就什么都不加（`catalog` 里可留一份，供 `make modules` 列出）；
4. 写完。`bootstrap`、`router`、`seed` 都不用改。

运行参数采用**声明式模块自带清单**：模块在 `modulekit.Spec` 里通过
`ConfigGroups` 与 `Configs` 自报分组和配置项（结构定义在
`internal/platform/modulekit/config.go`），`configcenter` 只保留框架自身的
`coreItems`（基础、安全、限流、日志、存储、令牌、邮件、模块开关），启动时把
内置项与已注册模块的声明合并后统一校验：

```go
modulekit.Register(modulekit.Spec{
    Name: "mybiz",
    ConfigGroups: []modulekit.ConfigGroup{
        {Name: "mybiz", Label: "我的业务", Desc: "业务参数", Order: 130},
    },
    Configs: []modulekit.ConfigItem{
        {Key: "mybiz.enabled", Group: "mybiz", Name: "启用功能", Type: "bool",
            Default: "false", Hot: true},
    },
})
```

- 归属模块由 `Register` 自动填为模块名；模块未编进发行版时，该项连同空分组
  一起隐藏，不会留下"改了不生效"的输入框。
- 键名必须是 `config.Config` 对应的点分路径（`internal/distribution/catalog` 的测试会遍历全部模块反射对账，
  写错键名直接失败）；保存入口只接受合并后清单里的键。
- 启动装配时还校验键唯一、分组已声明、类型非空，模块声明漂移会阻断启动。
- 声明项不随模块裁剪而残留：`Module` 字段指向未注册模块时 `available` 判为不可见。


---

## 13. 配置分层与热更新

优先级从低到高：**内置默认值 < 配置文件 < 环境变量 < 管理端覆盖**。
管理端覆盖存放在 `sys_runtime_config`（与业务参数 `sys_config` 分表），
键名就是本文档里的点分路径。

两条热更新路径：

1. **文件监听**：`config.Watch()` 监听配置文件，变更后重新解析、校验，
   原地覆盖全局配置并触发 `OnChange` 回调；管理端覆盖仍然优先。
2. **运行参数（本地配置）**：`运维中心 → 运行参数` 修改后调用 `config.Apply`，
   热项立即生效，不需要重启。

热生效项：日志级别、登录安全策略（验证码、失败锁定、密码强度、单点登录）、
限流参数、上传大小与扩展名、JWT 有效期（只影响新签发的令牌）。

需重启项：监听端口、数据库/Redis、存储后端与本地路径、邮件、JWT 密钥、
服务时区、备份策略、集群参数、业务模块开关。保存后接口返回 `needRestart`，页面会提示
并可直接跳到「危险操作」重启全部节点。

**多节点同步**：每次保存都会把覆盖表版本号加一，节点每 10 秒比对
`MAX(version)`，发现变化后自动重新加载，因此不必逐台操作；也可以在
「集群管理」页手动下发 `reload-config` 立即拉齐。

**出厂配置的写法**：`configs/*.yaml` 一律只写**非默认值**——本文档表格里那些
"默认值"不会在文件里重复一遍。所以单看一个配置文件往往只有十几行，读它等于
读"这套部署与默认值的差异"：

- `config.yaml` / `config.base.yaml` / `config.gov.yaml` / `config.msg.yaml`：
  产品名、端口、日志文件名、库文件；
- `config.service.yaml` / `config.gateway.yaml`：再加 `micro.*` 形态参数；
- `config.cn.yaml`：可选模块（注册/短信/支付）与 OAuth 渠道示例；
- `config.oauth.example.yaml`：只有 oauth 段的片段，复制进主配置使用。

想加一项参数，先看本文档有没有默认值：有就不要写进文件，需要改时在配置中心
改；没有默认值的（如 `jwt.secret`）才必须写。

**最小部署配置**：`configs/config.min.yaml` 只保留产品名与环境、端口、数据库、
Redis 与签发密钥，其余参数启动后在管理端设置。它**故意不写 `jwt.secret`**：
`env: prod` 下缺密钥直接拒绝启动，就是为了不让"仓库里的占位串"悄悄上生产。
按 `TENON_JWT_SECRET=<32位随机串>` 注入即可（环境变量优先级高于文件）。

**部署前自检**：`go test ./internal/platform/config/ -run TestShippedConfigsLoad`
会把 `configs/` 下所有模板加载一遍，模板写错、校验规则改了没跟上，这里先红。

---

## 14. 环境变量速查

规则：键名转大写、`.` 换成 `_`、加 `TENON_` 前缀，优先级**高于配置文件**。
本文档表格里的标量键都支持；切片键（`micro.modules`、`micro.registry.endpoints`、
`cors.allow_origins`、`storage.allow_ext`）用英文逗号分隔。网关路由有专门的
`TENON_GATEWAY_ROUTES`（`前缀=服务名`，逗号分隔）。复杂结构（`oauth.providers`、
`payment.*` 的多层凭据）只能用配置文件或配置中心。

```bash
# 数据库
TENON_DB_DRIVER=mysql
TENON_DB_DSN="tenon:pass@tcp(mysql:3306)/tenon?charset=utf8mb4&parseTime=True"
# 缓存（填地址即启用，无需 TENON_REDIS_ENABLED）
TENON_REDIS_ADDR=redis:6379
# 或使用 Cloudflare Workers KV（与 Redis 互斥，自动模式二选一）
# TENON_CACHE_TYPE=cloudflare_kv
# TENON_CACHE_KV_ACCOUNT_ID=...
# TENON_CACHE_KV_NAMESPACE_ID=...
# TENON_CACHE_KV_API_TOKEN=...
# 文件存储（填了 endpoint 与 bucket 即启用）
TENON_STORAGE_TYPE=auto
TENON_STORAGE_S3_ENDPOINT=minio:9000
TENON_STORAGE_S3_BUCKET=tenon
TENON_STORAGE_S3_ACCESS_KEY=...
TENON_STORAGE_S3_SECRET_KEY=...
# 或使用 Cloudflare R2
# TENON_STORAGE_TYPE=r2
# TENON_STORAGE_R2_ACCOUNT_ID=...
# TENON_STORAGE_R2_BUCKET=tenon-files
# TENON_STORAGE_R2_ACCESS_KEY=...
# TENON_STORAGE_R2_SECRET_KEY=...
# TENON_STORAGE_R2_PUBLIC_URL=https://files.example.com
# 邮件（填 host 即启用）
TENON_MAIL_HOST=smtp.example.com
TENON_MAIL_USERNAME=...
TENON_MAIL_PASSWORD=...
# 多实例无状态校验
TENON_RUNTIME_STATELESS=strict
TENON_RUNTIME_INSTANCES=3
# 安全
TENON_JWT_SECRET="$(openssl rand -base64 48)"
TENON_SECURITY_INTERNAL_TOKEN="$(openssl rand -hex 24)"
# 形态
TENON_MICRO_MODE=service
TENON_MICRO_MODULES=user,role,dept
TENON_GATEWAY_ROUTES="/api/v1=tenon-core"   # 仅网关形态，格式 前缀=服务名
# 注册发现
TENON_MICRO_REGISTRY_TYPE=dns
TENON_MICRO_REGISTRY_DNS_SUFFIX=tenon.svc.cluster.local:9000
```

> 上面这些变量在 `internal/platform/config` 里有用例覆盖；新增一项默认值时
> 不需要再登记一次——凡是设了默认值的键都会自动接受同名环境变量。

补充：

```bash
# 迁移与备份
TENON_MIGRATION_MODE=versioned
TENON_MIGRATION_TABLE_NAME=tenon_schema_migrations
TENON_BACKUP_ENABLED=true
TENON_BACKUP_DIR=/var/backups/tenon
TENON_BACKUP_RETAIN=14
TENON_BACKUP_ALLOW_RESTORE=false
# 接口文档（不配置时 dev 开 / prod 关）
TENON_DOCS_ENABLED=true
TENON_DOCS_PATH=/docs
# OAuth 凭据（名称转大写、非字母数字转下划线）
TENON_OAUTH_GITHUB_CLIENT_ID=...
TENON_OAUTH_GITHUB_CLIENT_SECRET=...
TENON_OAUTH_ENABLED=true
```

---

## 15. 数据库迁移、备份、第三方登录与接口文档

### 15.1 migration

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `migration.mode` | `versioned` | `versioned` 按版本执行 / `auto` 沿用 AutoMigrate / `off` 不迁移 |
| `migration.table_name` | `tenon_schema_migrations` | 版本记录表 |

`db.auto_migrate`、`db.seed` 仅影响 `auto` 模式与种子数据。版本清单、回滚与 CLI
用法见 `docs/deploy.md` 7.1。

### 15.2 backup

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `backup.enabled` | `true` | `db.backup` 定时任务是否真正执行 |
| `backup.dir` | `data/backups` | 产物目录 |
| `backup.retain` | `7` | 兜底：保留最近 N 份（GFS 四档全为 0 时生效） |
| `backup.retain_hourly` | `24` | GFS：保留最近 N 个小时槽位（同槽位只留最新一份） |
| `backup.retain_daily` | `14` | GFS：保留最近 N 个天槽位 |
| `backup.retain_weekly` | `8` | GFS：保留最近 N 个周槽位（ISO 周） |
| `backup.retain_monthly` | `12` | GFS：保留最近 N 个月槽位 |
| `backup.compress` | `true` | gzip 压缩（备份为 tar 容器，含数据库 + `files/` 文件资产） |
| `backup.allow_restore` | `false` | 是否允许在线恢复（高危） |

> **GFS 保留**：任一分档 >0 即启用；按槽位挑选而非时间窗，避免断档时误删窗口内唯一备份，
> **最新一份永不删除**。演练命令 `tenon -config ... backup-prune --dry-run`。
> 备份会一并纳入本地存储目录（`storage.local_dir`）的文件资产；对象存储模式跳过并在元信息标注。
| `backup.mysql_dump` / `mysql_restore` | `mysqldump` / `mysql` | 外部工具路径 |
| `backup.pg_dump` / `pg_restore` | `pg_dump` / `psql` | 外部工具路径 |

### 15.3 oauth

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `oauth.enabled` | `false` | 总开关 |
| `oauth.callback_base` | 空 | 回调基址，网关后必填；留空按请求 Host 推断 |
| `oauth.frontend_path` | `/oauth/callback` | 回调成功后前端接收页 |
| `oauth.state_ttl` | `10m` | state 有效期 |
| `oauth.providers` | `[]` | 渠道列表，见下表 |

单个 provider 的关键字段：

| 字段 | 说明 |
| --- | --- |
| `name` / `label` / `icon` / `enabled` | 唯一标识、按钮文案、图标 URL、开关 |
| `client_id` / `client_secret` | 凭据，可用 `TENON_OAUTH_<NAME>_CLIENT_*` 覆盖 |
| `auth_url` / `token_url` / `user_info_url` / `email_url` | 端点 |
| `scopes` | 授权范围 |
| `field_map` | 用户信息字段映射，支持点路径、数组下标、逗号分隔多候选 |
| `link_existing` / `match_by` | 是否按已验证邮箱或用户名关联已有账号 |
| `auto_register` / `default_roles` | 是否自动建号及其默认角色编码 |
| `auth_style` | `auto` / `in_header` / `in_params` |
| `extra_auth` | 附加到授权 URL 的自定义参数 |
| `user_info_raw` | `true` 时用 POST 请求用户信息接口 |

完整可复制示例：`configs/config.oauth.example.yaml`。

### 15.4 docs

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `docs.enabled` | 未配置 | 三态：未配置时 dev 开 / prod 关；显式 `true`/`false` 覆盖 |
| `docs.path` | `/docs` | Swagger UI 与 `doc.json` 挂载前缀 |
