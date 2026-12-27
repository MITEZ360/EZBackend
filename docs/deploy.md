# 部署与运维

## 1. 产物

```bash
make build      # 前端 pnpm build → 编译 Go；bin/tenon 约 64MB（含内嵌前端），静态链接
make build-all  # 交叉编译 linux/arm64、darwin、windows（复用已有 web/dist）
make build-go   # 只编译 Go，跳过前端（dist 已是最新时用）
```

> **构建机需要 pnpm**（`npm i -g pnpm`），但**运行环境不需要 Node**：
> 前端产物在 `web/dist`，已被 `//go:embed` 打进二进制。
> CI 里如果没有 Node，可以用 `docker build` 多阶段构建，Node 只存在于中间层。

部署只需要三样东西：

```
tenon              二进制
configs/config.yaml
data/             数据目录（SQLite 与上传文件，可挂载）
```

前端已通过 `//go:embed` 打入二进制，不需要 Node、Nginx 托管静态资源。

---

## 2. 二进制部署（推荐起步）

```bash
# 1. 准备目录
mkdir -p /opt/tenon/{configs,data,logs} && cd /opt/tenon
cp tenon configs/config.yaml .

# 2. 生产配置（示例）
export TENON_APP_ENV=prod
export TENON_JWT_SECRET="$(openssl rand -base64 48)"
export TENON_SECURITY_INTERNAL_TOKEN="$(openssl rand -hex 24)"

# 3. 前台试跑
./tenon -config configs/config.yaml
```

也可以从最小配置起步：`configs/config.min.yaml` 只包含产品名与环境、监听端口、
数据库、Redis 与签发密钥，其余参数（验证码、锁定策略、限流、上传限制、邮件、
备份、集群心跳）在启动后到「运维中心 → 运行参数」设置。热生效项保存即生效，
需重启项会明确提示，并可在「危险操作」页统一重启。

这份模板**故意不写 `jwt.secret`**（`env: prod` 缺密钥会拒绝启动，防止仓库里的
占位串被原样带上生产），部署时用 `TENON_JWT_SECRET=<32 位随机串>` 注入即可。
其余出厂配置同样只写非默认值，默认值见 `docs/config.md` 的表格。

> 云平台（如 Cloud Run）只注入标准 `PORT` 环境变量时，未显式设置 `TENON_SERVER_PORT`
> 的进程会自动用 `PORT` 作为 `server.port`（优先级：`TENON_SERVER_PORT` > `PORT` > 配置文件 > 9000）。
>
> 同域托管自有用户端与管理端：把 `server.web_dir` 指向用户端目录（需含 `index.html`），
> `/` 托管用户端，内置管理端自动挪到 `/admin/`；此时管理端前端需按
> `VITE_BASE_PATH=/admin/` 构建，详见 [config.md](config.md) §2 与 [frontend-modules.md](frontend-modules.md) §3.1。

多节点部署时所有节点共用一个数据库，并为每个节点配置 `cluster.advertise_addr`；
节点通过共享库登记心跳并领取运维指令，「集群管理」页可以一次重启全部节点或
下发配置重载。SQLite 不支持多实例写入：`cluster.enabled` 下检测到其它在线节点时
启动会直接报错并要求改用 MySQL / PostgreSQL，不会静默带着锁库风险运行。

systemd 单元：

```ini
# /etc/systemd/system/tenon.service
[Unit]
Description=Tenon Server
After=network-online.target

[Service]
Type=simple
User=tenon
WorkingDirectory=/opt/tenon
EnvironmentFile=/opt/tenon/.env
ExecStart=/opt/tenon/tenon -config /opt/tenon/configs/config.yaml
Restart=always
RestartSec=3
LimitNOFILE=65535

# 优雅停机：先发 SIGTERM，等待 15s 再强杀
KillSignal=SIGTERM
TimeoutStopSec=20

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload && systemctl enable --now tenon
journalctl -u tenon -f
```

### 2.1 多机扩容清单（物理机 / 虚拟机）

单机跑通后再加机器，只做部署配置，不需要新开关：

1. **数据库**：换成 MySQL 或 PostgreSQL，所有节点填写同一个 DSN；SQLite 只适合单机，
   `cluster.enabled` 下第二台节点启动会被拒绝。
2. **共享 Redis**：配置 `redis.addr` 指向同一个 Redis，否则每个实例各自缓存会话、
   验证码、登录失败计数、权限缓存、限流配额与任务锁；表现是同一枚登录令牌经网关
   落到另一台实例时返回 401（`40102 登录状态已失效`），启动日志也会有「多实例部署
   下存在本地状态」告警。单机可不配。
3. **密钥一致**：所有节点的 `jwt.secret`、`security.internal_token`、
   `security.data_encrypt_key` 必须相同；启动日志里的 `config_fingerprint` 一致才算配对成功。
4. **本机配置**：`server.port`、`cluster.advertise_addr` 填本机可达地址；上传目录多机用对象存储
   （本地目录各节点互不可见）。
5. **接入治理面**：`gov.enabled=true`、`gov.control_url` 指向控制面，其余保持默认即可
   （`gov.announce` 默认开，新实例启动自动注册；服务名留空时单机/领域服务默认
   `tenon-core`、网关默认 `tenon-gateway`，需要别的名字再配 `gov.service_name`）。
6. **验证**：控制台「服务治理 → 服务目录」看到新实例 online，网关在下一次快照周期内自动分流，
   无需重启网关；新机器到控制面、数据库与 Redis 的出向网络要先打通。

### 2.2 单机多项目（一个网关 + 一个配置中心）

同一台服务器运行多个独立项目（各自的数据库、前端与进程）时，共用一套治理面和一个统一入口即可，不必每个项目各起一套网关：

```text
tenon-gov     :9020  治理面（唯一）：服务目录 / 动态路由 / 配置中心
tenon-gateway :9100  唯一入口：按域名把整站请求转发到对应项目
proj-news     :9001  项目 A（自带界面 + API，独立库）gov.service_name=news
proj-learn    :9002  项目 B（自带界面 + API，独立库）gov.service_name=learn
```

1. **项目进程**：每个项目使用独立数据库与端口，`gov.enabled=true`、`gov.control_url` 指向同一个治理面，并配置不同的 `gov.service_name`（`news`、`learn`，符合标识符规则）。启动后各自注册为独立服务分组。后端只监听本机地址，不直接对外暴露。
2. **网关路由**：在「服务治理 → 动态路由」为每个项目建一条规则——`主机` 填项目域名（如 `news.example.com` / `learn.example.com`），`路径前缀` 填 `/`，`目标服务` 选对应项目，关闭「剥离前缀」。发布后网关按请求 Host 整站反代：项目页面、`/assets`、`/uploads`、`/api/v1` 全部透传到项目自己进程，不改写路径，同源存储天然按域名隔离。多个域名解析到同一台机器即可（本机调试可用 `/etc/hosts`）。
3. **配置中心**：治理面预建了共享命名空间 `runtime` 用于下发对所有项目生效的运行参数覆盖（键取运行参数白名单，如 `log.level`）；需要按项目设置不同值时新建项目专属命名空间 `<service>.runtime`（如 `news.runtime`、`learn.runtime`），项目只读取这两个命名空间，同键专属优先于共享。运行参数页的来源会显示「配置中心下发」；删除下发项后回落到项目本机覆盖或配置文件。业务配置仍按项目使用独立命名空间。配置中心支持**按环境覆盖**（参考 Nacos 的环境隔离）：每个键可只写基础值（所有环境生效），也可在配置中心页面切到 `DEV` / `TEST` / `PRO`（或自定义环境标识）为某个环境覆盖同键；客户端按进程 `app.env` 自动叠加，未覆盖的键继承基础值。同一个治理面同时管理多套环境部署时，运行参数覆盖也按此生效——例如 `runtime` 里 `rate_limit.rps` 基础值 20、`prod` 环境覆盖 50，则只有 `app.env=prod` 的项目拿到 50。发布与回滚按「命名空间 × 环境」各自独立，某一环境删空覆盖项后回落基础值。
4. **升级互不影响**：各项目进程各自重启/升级，网关与治理面无需跟着重启；项目摘流与网关路由变更都在下一次快照周期生效。
5. **注意**：网关保留路径 `/healthz`、`/readyz`、`/metrics`、`/internal/gov/reload` 归网关自身，项目不能占用；多项目整站分流时不要在通用前缀（如 `/api/v1`）上叠加不限 Host 的规则，否则会先于项目整站规则命中。动态路由是全局表，改规则时确认 Host 填对，避免误影响其他项目入口。

---

## 3. Docker

```bash
make docker
# 或
docker build -t tenon:1.0.0 .

docker run -d --name tenon -p 9000:9000 \
  -e TENON_APP_ENV=prod \
  -e TENON_JWT_SECRET="$(openssl rand -base64 48)" \
  -e TENON_LOG_DIR="" \
  -v $PWD/data:/app/data \
  --log-driver json-file --log-opt max-size=64m --log-opt max-file=5 \
  tenon:1.0.0
```

`TENON_LOG_DIR=""` 让进程只写 stdout，日志由 Docker 的 json-file 驱动交给采集端；
不挂 `/app/logs`，否则日志留在容器里，`docker logs` 与节点采集器都拿不到。

镜像特点：

- 多阶段构建，运行层只有 `alpine + ca-certificates + tzdata + 二进制`，约 **42MB**。
- 非 root 运行（uid 10001），内置 `HEALTHCHECK` 调用 `/healthz`。
- 只声明 `/app/data` 卷；日志不进卷。

---

## 4. Compose（MySQL + Redis + Tenon）

```bash
make compose        # 等价于 docker compose -f deploy/docker-compose.yml up -d --build
make compose-logs
make compose-down
```

| 服务 | 端口 | 说明 |
| --- | --- | --- |
| `tenon` | 9000 | 应用，等待 mysql/redis 健康后启动 |
| `mysql` | 3306（仅内网） | 数据持久化到 `mysql-data` 卷 |
| `redis` | 6379（仅内网） | AOF 持久化，256MB 上限 + LRU |

首次启动会自动建表并写入种子数据，访问 <http://localhost:9000>，账号 `admin / Admin@123456`。

> 生产环境请修改 `deploy/docker-compose.yml` 中的 `TENON_JWT_SECRET`、数据库密码，
> 并把 `docker-compose.override.yml` 用于本地覆盖。

---

## 5. Kubernetes

两套清单：

```bash
kubectl apply -f deploy/k8s/tenon-core.yaml       # 单体形态（推荐）
kubectl apply -f deploy/k8s/tenon-gateway.yaml    # 网关 + 领域服务形态
```

`tenon-core.yaml` 包含：

| 资源 | 要点 |
| --- | --- |
| Namespace | `tenon` |
| ConfigMap | 非敏感配置，环境变量注入 |
| Secret | JWT 密钥、内部令牌、数据库 DSN |
| Deployment | 2 副本，滚动更新 `maxUnavailable=0`，非 root，资源 100m/128Mi 起 |
| PVC | `data` 目录 10Gi（上传文件、SQLite） |
| Service | ClusterIP 9000 |
| HPA | CPU 70% 触发，2 → 10 副本 |
| Ingress | `tenon.example.com`，body-size 32m |

探针：

```yaml
startupProbe:   { httpGet: { path: /healthz, port: http }, failureThreshold: 30, periodSeconds: 2 }
livenessProbe:  { httpGet: { path: /healthz, port: http }, periodSeconds: 15 }
readinessProbe: { httpGet: { path: /readyz,  port: http }, periodSeconds: 10 }
```

### 5.1 多机房 / 多区域

每个机房部署一套独立单元（独立配置、独立数据面），跨机房只走治理面或网关。给每个单元
补三个值，让拓扑在日志和指标里可查、让 ID 不冲突：

```yaml
env:
  - name: TENON_RUNTIME_REGION
    value: "cn-east"        # → cloud.region
  - name: TENON_RUNTIME_ZONE
    value: "cn-east-1a"     # → cloud.availability_zone
  - name: TENON_RUNTIME_INSTANCE_ID
    valueFrom: { fieldRef: { fieldPath: metadata.name } }   # Pod 名，作为固有实例标识
```

四条注意点（第三条是限流正确性的前提）：

1. `jwt.secret`、`security.internal_token`、`security.data_encrypt_key` 在三地必须完全
   一致，否则跨机房调用会 401、加密数据换机房读不出。启动日志里的 `config_fingerprint`
   三段相同才算配对成功。
2. 雪花节点号由「宿主名 + region + zone」哈希得出，同名主机在不同机房不会撞号。
3. **`TENON_SERVER_TRUSTED_PROXIES` 必须配成 Ingress 网段**（如 `10.42.0.0/16`）。
   不配的话，进程看到的来源 IP 全是 Ingress 地址，全站会退化成一个限流桶，
   审计日志里的来源 IP 也全是网关。用 `trust_proxy=true` 代替则更糟——
   攻击者换一个 `X-Forwarded-For` 就换一份额度。
4. 数据源（DB / Redis / 对象存储）指到本机房即可；跨机房读写在应用层不可见，如需
   多活请走数据库自身的复制方案，而不是让实例跨机房访问。

若各机房共用一套数据库，`runtime.config` 的运行期覆盖是**全局**的：一处修改对所有
机房生效。需要按机房差异化时，用环境变量在本机房内覆盖，不要改共享的覆盖表。

- `startupProbe` 给慢启动留 60s（首次建表 + 种子数据）。
- `readinessProbe` 依次检查数据库、缓存、文件存储，任一不可用即摘流量。

**多副本注意**（`runtime.stateless=strict` 会在启动时直接拦截这些问题）：

1. 配置 `TENON_REDIS_ADDR=redis:6379` 即自动启用 Redis，验证码、登录失败计数、
   权限缓存、限流配额、任务锁全部共享；无需再设 `TENON_REDIS_ENABLED`。
2. 文件改用对象存储（`TENON_STORAGE_TYPE=auto` + `TENON_STORAGE_S3_*`，或 `TENON_STORAGE_TYPE=r2` + `TENON_STORAGE_R2_*`）。
   继续用 `storage.local_dir` 必须挂 RWX 共享卷（NFS / CephFS / 阿里云 NAS），
   且只适合小规模；`emptyDir` 会导致文件随机 404。
3. SQLite 不适合多副本：并发写会锁库，改用 MySQL / PostgreSQL，并把
   `TENON_DB_AUTO_MIGRATE=false`，迁移放到发布流程的独立 Job 里执行一次。
4. 定时任务已用 Redis 分布式锁抢占，多副本只会执行一份，不必再单独部署 `job` 服务。
   若完全不用定时任务，可用 `TENON_MICRO_MODULES` 排除。

最小多副本配置：

```yaml
env:
  - name: TENON_DB_DSN
    value: "tenon:pass@tcp(mysql:3306)/tenon?charset=utf8mb4&parseTime=True"
  - name: TENON_DB_AUTO_MIGRATE
    value: "false"
  - name: TENON_REDIS_ADDR
    value: "redis:6379"
  - name: TENON_STORAGE_S3_ENDPOINT
    value: "minio:9000"
  - name: TENON_STORAGE_S3_BUCKET
    value: "tenon"
  - name: TENON_RUNTIME_INSTANCES
    value: "3"
  - name: TENON_RUNTIME_STATELESS
    value: "strict"
```

---

## 6. 可观测

### 6.1 健康检查

```bash
curl -s localhost:9000/healthz | jq
{
  "status": "up",
  "version": "1.0.0",
  "checks": { "self": "up", "database": "up", "cache": "up" },
  "time": "2026-11-02T21:12:35+08:00"
}
```

依赖异常时返回 503，并在 `checks` 中给出具体原因（含下游错误信息）。

### 6.2 Prometheus

```yaml
scrape_configs:
  - job_name: tenon
    metrics_path: /metrics
    static_configs:
      - targets: ["tenon:9000"]
```

指标（HTTP / DB / 出站三类直接采用 OpenTelemetry 语义约定名称，按 prometheus
兼容规范转换：点换下划线、单位 `s` 换 `_seconds`）：

| 指标 | 类型 | 说明 |
| --- | --- | --- |
| `http_server_request_duration_seconds` | histogram | 入站请求耗时。标签 `http_request_method` / `http_route` / `http_response_status_code`；桶边界用语义约定推荐值 |
| `http_server_active_requests` | gauge | 在途请求数（语义约定为 UpDownCounter，Prometheus 侧导出 gauge） |
| `http_client_request_duration_seconds` | histogram | 出站调用耗时。标签 `http_request_method` / `server_address` / `http_response_status_code` / `error_type` |
| `db_client_operation_duration_seconds` | histogram | 数据库操作耗时。标签 `db_system_name` / `db_operation_name` / `error_type` |
| `db_client_connection_count` | gauge | 连接数，`state="idle"` / `state="used"` |
| `db_client_connection_limit` | gauge | 最大打开连接数 |
| `db_client_connection_pending_requests` | gauge | 等待获取连接的累计次数 |
| `tenon_business_operations_total` | counter | 业务动作计数（无对应语义约定，属自定义域） |
| `tenon_build_info` | gauge | 恒为 1，标签 `version` / `env` / `region` / `zone` / `instance` |
| `go_*` / `process_*` | — | 由 client_golang 默认注册器提供：`go_goroutines`、`go_memstats_*`、`go_gc_duration_seconds`、`process_cpu_seconds_total`、`process_resident_memory_bytes`、`process_open_fds`（后三项仅 Linux） |

**没有独立的请求计数器**：语义约定不定义 `*_requests_total`，请求量由直方图的
`_count` 派生。这样只有一份事实，不会出现「counter 与 histogram 对不上」。标签不含
SQL 文本与完整 URL，避免基数爆炸与敏感信息。

管理端「服务监控」页的 `GET /api/v1/monitor/system` 与 `/monitor/overview` 读的是
同一个注册表（`prometheus.DefaultGatherer`），与采集器看到的数据一致；多实例聚合
仍然要走 Prometheus：

```promql
# 5 分钟 5xx 比例
sum(rate(http_server_request_duration_seconds_count{http_response_status_code=~"5.."}[5m]))
/
sum(rate(http_server_request_duration_seconds_count[5m]))

# 出站失败率（error_type 非空即失败）
sum(rate(http_client_request_duration_seconds_count{error_type!=""}[5m]))
/
sum(rate(http_client_request_duration_seconds_count[5m]))
```

常用告警：

```promql
# P99 > 500ms
histogram_quantile(0.99,
  sum by (le) (rate(http_server_request_duration_seconds_bucket[5m]))) > 0.5

# 5xx 比例 > 1%
sum(rate(http_server_request_duration_seconds_count{http_response_status_code=~"5.."}[5m]))
/ sum(rate(http_server_request_duration_seconds_count[5m])) > 0.01

# goroutine 泄漏（持续 10 分钟上涨）
deriv(go_goroutines[10m]) > 0

# 连接池打满
db_client_connection_count{state="used"} / db_client_connection_limit > 0.9

# 限流被触发（按桶）：ip 桶增长说明有单出口滥用；device 桶增长通常是
# 指纹碰撞或单设备刷量；auth 桶增长要警惕撞库
sum by (scope) (rate(tenon_rate_limit_denied_total[5m])) > 5

# 前端错误突增
sum by (page) (rate(tenon_frontend_errors_total[5m])) > 1

# 登录锁定持续发生：说明有账号正在被爆破。指标不带用户名（随机用户名会打爆
# 标签基数），具体是哪个账号去登录日志里按 status=0 过滤
rate(tenon_auth_lockout_total{scope="account_source"}[5m]) > 0.2
```

### 6.3 日志

- **容器/K8s 只写 stdout**：`log.dir: ""`（或 `TENON_LOG_DIR=""`）+ `console: true`，
  由 container runtime 落盘、节点级采集器（Alloy / Fluent Bit / Filebeat）读取。
  落盘到容器内文件会让节点采集器读不到，`kubectl logs` 也是空的。
- 裸机/VM 才保留文件轮转：`logs/tenon.log`，64MB 轮转、14 天、gzip；此时建议
  `compress: false`，tail 型采集器不读归档。
- stdout 与文件都是 **JSON 一行一条**。`format: console` 只在 stdout 是终端时输出彩色，
  容器里的管道形态强制 JSON——否则采集端解析会全部失效。
- 关键字段（OTel Logs Data Model 命名）：`time / severity_text / severity_number / body /
  trace_id / span_id / trace_flags / caller`，Resource 为 `service.name / service.version /
  service.instance.id / deployment.environment.name / host.name`。
- 访问日志用语义约定属性名：`http.request.method / url.path / http.route /
  http.response.status_code / http.server.request.duration`（秒）`/ http.response.body.size /
  client.address / user_agent.original / enduser.id`。
- 错误三件套：`exception.type / exception.message / exception.stacktrace`。
- 时间格式 RFC3339，采集端的时间解析按默认配置即可；`trace_id` / `span_id` /
  `trace_flags` 三个字段需要从 attributes 提到顶层（Collector 见
  [logging.md](logging.md) 第四节的完整片段）。

采集侧只需配置时间解析与 label 策略，不需要字段映射表：

```yaml
# docker-compose 里追加（有界轮转，别用默认的无限 json-file）
logging:
  driver: json-file
  options: { max-size: "64m", max-file: "5" }
```

按 traceId 串一次请求：

```bash
# 容器形态
docker logs tenon-app 2>&1 | jq -c 'select(.trace_id=="0f3a1c9e-...")'
# 裸机形态
jq -c 'select(.trace_id=="0f3a1c9e-...")' logs/tenon.log
```

### 6.4 审计

管理台「运维中心 → 登录日志 / 操作日志 / 在线用户」可查：

- 谁、什么时候、从哪个 IP、用什么设备、调了哪个接口、耗时多久、结果如何。
- 请求/响应体各截断 4KB，`password`、`token`、`secret` 等字段自动脱敏。
- 支持按天清理，内置任务 `log.cleanup` 每天 03:00 执行。

---

## 7. 数据库运维

### 7.1 版本化迁移

默认 `migration.mode: versioned`：启动时按版本号执行迁移，版本表 `tenon_schema_migrations`
记录已应用版本。迁移体用 GORM 编写，同一份代码覆盖 SQLite / MySQL / PostgreSQL；
改列、删列、数据回填、回滚都由版本表达，不只是「加列」。

```yaml
migration:
  mode: versioned                # versioned / auto / off
  table_name: tenon_schema_migrations
```

CLI 子命令与服务端共用同一份配置，适合放进发布流水线：

```bash
tenon -config configs/config.yaml migrate status     # 当前版本 / 待应用版本
tenon -config configs/config.yaml migrate up         # 升级到最新
tenon -config configs/config.yaml migrate up-to 2    # 升级到指定版本
tenon -config configs/config.yaml migrate down       # 回滚最近一个版本
tenon -config configs/config.yaml migrate down-to 1  # 回滚到指定版本
```

`mode: auto` 退回 GORM AutoMigrate（只增不减，适合本地快速迭代）；`mode: off`
完全不迁移，交给 CI / DBA 显式执行。`db.auto_migrate`、`db.seed` 仅控制 auto 模式与种子数据。

> 回滚 baseline（v1）会删除全部业务表，仅用于新建环境的回退演练，生产不要执行。

### 7.2 备份与恢复

内置 `db.backup` 定时任务（默认每天 02:00）与「运维中心 → 备份与迁移」页面，无需手写脚本：

- 产物：`data/backups/tenon-<driver>-<时间戳>.tar.gz`（SQLite）或 `.sql.tar.gz`，是 **tar 容器**，内含：
  - `database.db`（或 `database.sql`）：数据库快照
  - `manifest.json`：归档内清单（数据库名 + 文件资产路径/大小/SHA-256）
  - `files/`：`storage.local_dir` 下的全部文件资产（资讯图标、上传附件等）
- 每份附带 `.meta.json`：时间、大小、SHA-256、表清单、用户数、文件数与文件清单
- SQLite 用 `VACUUM INTO` 生成在线一致性快照（含 WAL 已提交数据），**不需要停服**
- 旧格式 `*.db[.gz]` / `*.sql[.gz]` 仍可正常校验与恢复（读取时自动识别）
- 对象存储模式（`storage.type: s3` / `r2`）跳过文件资产，元信息标注存储类型，由对象存储自身保障

**保留策略（GFS）**：默认按小时/天/周/月分档保留 24/14/8/12 份，逐档按**槽位**挑选
（同槽位只留最新），避免断档时误删窗口内唯一备份；**最新一份永不删除**。四档全设 0 时退回
`backup.retain` 的「最近 N 份」。可用演练命令先看保留/删除集合：

```bash
# 手动备份（与页面等价）
tenon -config configs/config.yaml backup
# 保留策略演练（不删任何文件）
tenon -config configs/config.yaml backup-prune --dry-run
# 实际执行清理
tenon -config configs/config.yaml backup-prune
```

SQLite 恢复必须停机后替换数据文件；恢复前会自动把当前库另存为 `pre-restore-*.db`、
把旧文件资产目录改名保留，并用 `.meta.json` 做恢复后逐表行数比对：

```bash
# 先演练：只输出计划，不改动任何文件
tenon -config configs/config.yaml restore --dry-run tenon-sqlite-20261122-020000.tar.gz
systemctl stop tenon
tenon -config configs/config.yaml restore tenon-sqlite-20261122-020000.tar.gz
systemctl start tenon
```

页面上的「演练」「恢复」按钮对 MySQL / PostgreSQL 同样有效（需 `backup.allow_restore: true`），
恢复后会展示逐表比对结果与文件资产还原数量。外部工具路径由 `backup.mysql_dump` / `backup.pg_dump`
等配置指定。

> **演练与自检**：dry-run 前后数据库与备份目录的 SHA-256 不变、不产生 `pre-restore-*` 安全副本；
> 真实恢复后逐表比对行数，发现不一致时提示核查安全副本。方案与验收标准见
> [工程实践借鉴与改进路线](engineering-practices.md) P0-1 ~ P0-3（已落地）。

### 7.3 容量参考

| 数据 | 量级 | 说明 |
| --- | --- | --- |
| 用户/角色/菜单/部门 | 万级 | 常驻缓存，压力极小 |
| 操作日志 | 百万级/年 | 建议按月分表或定期归档，保留 90 天 |
| 登录日志 | 百万级/年 | 同上 |
| 文件 | 取决于业务 | 建议 6 个月以上冷数据转对象存储 |

---

## 8. 扩容与调优

| 场景 | 措施 |
| --- | --- |
| QPS 上不去 | 换 MySQL/PostgreSQL；配置 `redis.addr`；增加副本（无状态） |
| 列表接口慢 | 确认 `slow_threshold` 日志，给过滤列加索引，避免深分页（改用游标） |
| 登录慢 | bcrypt cost 固定为 10，属预期；高并发下可前置验证码或提高 Redis 命中率 |
| 内存增长 | 检查本地缓存 `redis.local_size`，必要时启用 Redis 卸载 |
| 上传慢 | `server.write_timeout` 调大；换对象存储（多副本必须） |

GOMEMLIMIT（Go 1.19+）可按容器限额设置，例如容器 512Mi：

```yaml
env:
  - name: GOMEMLIMIT
    value: "400MiB"
```

---

## 9. 升级流程

### 9.1 单机

```bash
# 1. 备份：页面点「立即备份」，或 CLI 执行 tenon -config ... backup
# 2. 检查待应用版本：tenon -config ... migrate status
# 3. 停服 → 替换二进制 → tenon -config ... migrate up → 启动
# 4. 观察 /healthz、错误率、P99
# 5. 回滚：停服 → tenon restore <升级前的备份> → 换回旧二进制 → 启动
```

### 9.2 多机手工滚动升级（物理机 / 虚拟机）

一台台替换后端实例，网关始终把流量发给在线实例，全程无 5xx：

1. **备份**：升级前做一次数据库备份，确认可恢复。
2. **摘流一台**：控制台「服务治理 → 服务目录」找到目标实例，点「摘流」（`draining`）；
   网关每次拉快照时会把 draining 实例排除在转发列表外。
3. **等待传播**：等一个 `gov.poll_interval`（默认 5s，SSE 正常时更快），确认该实例不再有新请求。
4. **替换并重启**：在这台机器上替换二进制，`systemctl restart tenon`，确认 `/healthz`、`/readyz` 正常。
5. **确认回来**：服务目录里该实例重新 online（新版本号可区分时也可先用动态路由的
   `splits` 权重做小流量灰度），观察错误率与延迟。
6. **换下一台**：对剩余实例重复第 2~5 步。

> 网关进程自身不在该流程里，入口仍保持在线；升级网关副本时同样逐台替换，
> 如果只有一个网关副本，重启会有短暂窗口，可前置 keepalived / DNS 轮询。

**数据库迁移兼容约束（滚动升级必读）**：
新版本启动会自动执行版本化迁移，而旧版本实例在灰度期间仍在运行、共用同一个库。
因此滚动升级期间只允许**向后兼容**的迁移：只加列 / 加表 / 补索引，不删列、不改名、
不收紧约束；删除旧列放到下一个版本再做。若迁移无法向后兼容，必须停掉全部旧实例后
再统一启动新版本。

多实例部署时，迁移与备份由 `SET NX` 任务锁保证只在一个实例执行。

优雅停机保证在途请求处理完成：

```
SIGTERM → 标记 draining 并通知控制面 → 等实例表传播（drain_delay）
        → HTTP Server.Shutdown（等待在途请求，最长 shutdown_timeout）
        → 定时任务停止
        → 审计队列 flush
        → 缓存/数据库连接关闭
```

---

## 10. 安全检查清单

- [ ] `jwt.secret` 已替换为 ≥32 位随机串（prod 下不替换无法启动）
- [ ] `security.internal_token` 已替换
- [ ] `security.captcha_enabled=true`
- [ ] `cors.allow_origins` 收敛为具体域名
- [ ] `server.trust_proxy=true` 且只信任已知代理网段
- [ ] `/metrics` 配置 `token` 或仅内网可达
- [ ] 数据库账号最小权限，禁止 root
- [ ] 管理台不直接暴露公网，或前置 WAF / IP 白名单
- [ ] 日志目录与上传目录不在 Web 根目录下
- [ ] 定期检查「在线用户」与「操作日志」异常行为
