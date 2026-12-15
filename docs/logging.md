# 日志与链路

框架只负责**产生**结构化日志并给出**标准出口**，查询、存储、告警交给外部观测系统。
仓库里不内建日志检索，也不做 APM——那是另一层的事，自建一套只会和二套系统对不上。

## 一、两类日志，别混为一谈

| | 运行日志 | 审计日志 |
| --- | --- | --- |
| 目的 | 排查问题：请求、耗时、错误、SQL、下游调用 | 合规追溯：谁在什么时候改了什么 |
| 内容 | 结构化字段，量大，可采样 | 请求/响应摘要（脱敏后），不可丢 |
| 存储 | 本地文件 / stdout，由采集器转走 | `sys_operation_log` 表，随库备份 |
| 查询 | 外部系统（Loki / ES / ClickHouse…） | 管理端「操作日志」页，支持按链路号还原 |
| 保留 | 由采集端与磁盘轮转决定 | `ops:oplog:list` + 清理接口按天数保留 |

审计日志没有外包给日志系统：它要按用户、权限、模块检索，要脱敏，要能被业务代码
校验，落库是最省事且最可靠的形态。运行日志则相反——写进数据库既慢又贵，还和
「日志系统」重复。

## 二、字段规范

字段名直接采用 **OTel Logs Data Model**（规范 Stable）与 **Semantic Conventions**，
不自造同义词。这样采集端不需要写映射表，Loki / ES / Collector 都能直接识别。

顶层字段（Data Model 的 named fields）：

| 字段 | 对应 Data Model | 说明 |
| --- | --- | --- |
| `time` | Timestamp | 事件发生时间，**RFC3339**（`2026-12-13T22:03:49.123+08:00`）。不用 ISO8601 的 `+0800` 紧凑偏移：Loki 的 timestamp stage、Filebeat 的 date 处理器、Collector 的 `gotime` 布局默认都按 RFC3339 解析 |
| `severity_text` | SeverityText | `DEBUG` / `INFO` / `WARN` / `ERROR` / `FATAL` |
| `severity_number` | SeverityNumber | 数值区间：DEBUG 5、INFO 9、WARN 13、ERROR 17、FATAL 21（取区间最小值） |
| `body` | Body | 人读的短句，不要拼变量（变量走字段） |
| `trace_id` | TraceId | W3C trace-id，32 位小写十六进制 |
| `span_id` | SpanId | 本请求的 span，16 位小写十六进制；存在即意味着 TraceId 也在 |
| `trace_flags` | TraceFlags | W3C 标志，两位十六进制，`01` = sampled |
| `exception.stacktrace` | — | 只有 Error 级别带，对应 Data Model 的栈信息 |

Resource 属性（进程级，随每条日志输出；键名用语义约定的点分形式）：

| 字段 | 语义约定 | 取值 |
| --- | --- | --- |
| `service.name` | Stable / Required | 未配置时按规范退化为 `unknown_service:<进程名>` |
| `service.version` | Stable / Recommended | 构建版本 |
| `service.instance.id` | Stable / Required | 配置了 `runtime.instance_id` 时按规范派生 UUID v5，否则每进程一个 UUID v4 |
| `deployment.environment.name` | Stable / Required | `dev→development`、`prod→production`、`test→test`，有 well-known 值时 MUST 用它 |
| `host.name` | Stable | 主机名，多副本排查靠它定位到机器；取不到时不写 |
| `cloud.region` | Development | 机房 / 云区域，配置 `runtime.region` 后输出；留空不写 |
| `cloud.availability_zone` | Development | 可用区，配置 `runtime.zone` 后输出；留空不写 |

HTTP 访问日志的字段全部换成语义约定的属性名，采集端不需要再写映射：

| 字段 | 语义约定 | 说明 |
| --- | --- | --- |
| `http.request.method` | Stable | 请求方法 |
| `url.path` | Stable | 原始路径 |
| `http.route` | Stable | 路由模板（如 `/api/v1/users/:id`），未匹配时为 `unmatched` |
| `http.response.status_code` | Stable | 状态码 |
| `http.server.request.duration` | Stable | 耗时，**单位秒**（浮点）。语义约定规定 duration 一律用秒 |
| `http.response.body.size` | Stable | 响应字节数，未写 body 时为 0 |
| `client.address` | Stable | 客户端地址（信任代理链时取真实来源） |
| `user_agent.original` | Stable | 原始 UA |
| `enduser.id` | Experimental | 已登录用户 ID；未登录不写 |
| `ratelimit_scope` | 自定义 | 触发的限流桶（ip / device / auth）。语义约定没有对应属性，保留自定义键而不硬套相近标准名 |

状态码 ≥500 记 Error，≥400 记 Warn，超过慢请求阈值（`server.slow_threshold_ms`）也记 Warn。

错误按语义约定拆成三件套，不塞进 `body`：`exception.type`（低基数类型名）、
`exception.message`、`exception.stacktrace`（能取到栈时才写）。用 `logger.ErrorFields(err)` 生成。

不用 `error.type` / `error.message` 这些名字：语义约定把 `error.type` 留给 HTTP/RPC 的
错误分类，异常本身属 `exception` 命名空间。写成 `error.*` 会让采集端的异常聚合规则
匹配不到，而字段看起来是对的，排查时才发现聚合表是空的。

SQL 日志同样用语义约定名：`db.operation.name`（select / insert / update / delete / other）、
`db.query.text`、`db.client.operation.duration`（秒）、`db.response.returned_rows`。
其中 `db.query.text` 在写出前做归一化，见第四节。

## 三、业务代码怎么记

```go
// 推荐：链路号、span、flags 自动带上，字段名与访问日志一致
logger.From(ctx).Info("批量导入完成",
    zap.Int("total", len(items)), zap.Int("skipped", skipped))

// 错误：用 ErrorFields 拆成 exception.type / exception.message / exception.stacktrace
logger.From(ctx).Error("批量导入失败",
    append(logger.ErrorFields(err), zap.String("batch", batchID))...)

// 不要这样：手工拼 trace_id 一旦漏写，这条日志在采集端就断了，
// 而 code review 几乎看不出这种漏写。
log.Info("批量导入完成", zap.String("trace_id", idFromSomewhere))
```

后台任务没有请求上下文，`logger.From(ctx)` 会退化为不带 `trace_id` 的日志——
这是正常结果，不必补一个假链路号。

## 四、出口：容器只写 stdout，裸机才落盘

两条出口的编码规则不同，这是刻意的：

| 出口 | 编码 | 说明 |
| --- | --- | --- |
| 文件 | 永远 JSON | `format` 不影响它，采集端读的就是 JSON |
| stdout | 默认 JSON | 只有 `format: console` **且 stdout 确实连着终端**时才输出彩色文本 |

第二行的条件很关键：容器里的 stdout 是管道，`format: console` 一旦直接生效，
`filelog` / `ndjson` 解析会全部失效，而运维只是改了一个看起来无害的开关。
现在管道形态强制 JSON，彩色只服务于「人在终端前面看」。

两种部署形态：

```yaml
# 容器 / K8s：只写 stdout，由 container runtime 落盘、节点采集器收集
log:
  dir: ""            # 关掉文件出口；空字符串是显式覆盖，不是「未设置」
  console: true
  format: json
```

```yaml
# 裸机 / VM：保留文件轮转，agent tail 文件
log:
  dir: logs
  console: true
  compress: false    # agent 通常不读 .gz 归档，压缩会让那部分日志丢失
```

`TENON_LOG_DIR=""` 与配置文件里的 `dir: ""` 等价：配置层把「环境变量存在但为空」
视为显式覆盖，不会被默认值 `logs` 顶掉。

采集器接入只需要这些标准动作，没有字段映射表：

| 采集器 | 配置要点 |
| --- | --- |
| Grafana Alloy / Promtail | `loki.source.file` 读 stdout 落盘文件或 `/var/log/pods/**`；`loki.process` 的 `stage.timestamp` 用 `RFC3339Nano`，`stage.labels` 只提 `service_name` |
| Fluent Bit | `parser json`；`Time_Key time`、`Time_Format %Y-%m-%dT%H:%M:%S.%L%z` |
| Filebeat | `filestream` + `parsers: [{ndjson: {target: ""}}]`；`processors.timestamp` 的 `layouts` 用 `2006-01-02T15:04:05.999999999Z07:00` |
| OTel Collector | `filelog` receiver + `json_parser`（`layout_type: gotime`）+ `move`（`attributes.body` → `body`） |

启动失败那一行也走同一个格式：日志器还没建起来时用最小 JSON 打到 stderr
（`time` / `severity_text` / `severity_number` / `body` / `exception.message`），
不编造 Resource。容器里 stderr 与 stdout 共用同一个日志驱动，两边都会进采集流，
所以不能在任何一条路径上留裸文本。

时间解析与 label 策略是每个采集器都要配的固有项，不属于「为这个应用额外定制」；
字段名、类型、语义都已经对齐语义约定，不需要写任何 `rename` / `mapping`。

完整可用的 Collector 片段：

```yaml
receivers:
  filelog:
    include: [/var/log/pods/tenon*/tenon/*.log]
    start_at: beginning
    operators:
      - type: json_parser
        timestamp:
          parse_from: attributes.time
          layout_type: gotime
          layout: '2006-01-02T15:04:05.999999999Z07:00'
        severity:
          parse_from: attributes.severity_text
      - type: move
        from: attributes.body
        to: body
      - type: move
        from: attributes.trace_id
        to: trace_id
      - type: move
        from: attributes.span_id
        to: span_id
      - type: move
        from: attributes.trace_flags
        to: trace_flags

processors:
  batch: {}

exporters:
  otlphttp/loki:
    logs_endpoint: http://loki:3100/otlp/v1/logs

service:
  pipelines:
    logs:
      receivers: [filelog]
      processors: [batch]
      exporters: [otlphttp/loki]
```

`move` 的四个字段是 Data Model 的 named fields（body / trace_id / span_id / trace_flags），
必须从 attributes 提到顶层，否则后端会把它们当普通属性，链路关联失效。这段是标准
做法，不随应用变化。

## 五、采样：Error 及以上不采

默认每秒每类日志前 100 条全量，之后每 100 条留 1 条，用来防突发流量打爆磁盘。

**Error 及以上不走采样。** 直接套 `zapcore.NewSamplerWithOptions` 的话，它按
「级别 + body」计数，对 Error 同样生效——生产上一条报错在突变流量里被按 1/100
丢掉，事后既查不到现场也没有任何提示。采样省的磁盘，代价却是丢掉最该留的记录。

```yaml
log:
  sampling_initial: 100      # 每秒全量条数；0 表示关闭采样
  sampling_thereafter: 100   # 超出后每 N 条留 1 条；<=1 表示不采样
```

排障期直接设 `sampling_initial: 0` 全量输出，不需要改代码重编。

## 六、脱敏：在离开进程前做

采集端做脱敏要按每套部署单独配置，属于「接入时需要额外适配」的成本；而日志一旦被
采集走就收不回来，应用侧漏一条，后面所有环节都补救不了。所以脱敏在进程内完成，
默认开启（`log.redact: true`）。

规则：

- **键名**：去分隔符转小写后，等于敏感词或以敏感词结尾即命中。
  `password`、`user_password`、`newPassword`、`api_key`、`accessToken`、`phone`、
  `phone_number`、`email`、`id_card`、`authorization`、`cookie`、`session` 等。
  这样 `token_count`、`email_verified` 不命中，避免误伤指标类字段。
- **值**：命中即整值替换为 `[REDACTED]`，不保留尾号——部分掩码仍然泄漏可枚举信息，
  而且每种字段都要维护一套长度规则。数字类型的敏感字段（手机号常用 int64）同样替换。
- **SQL**：`db.query.text` 不走整值掩码，而是把常量归一化成 `?`（字符串字面量与独立
  数字都替换，与 `pg_stat_statements` 口径一致）。既避免用户输入落盘，也让同一模板
  的语句在聚合时能合到一起。超长语句截断到 4096 字符。

不处理 `body` 与 `exception.message` 的自然语言内容——那属于业务代码的责任：
不要把口令拼进消息里。脱敏只保证「结构化字段不会泄漏」。

## 七、为什么不内建 OTLP 上报

OpenTelemetry 的 Logs 信号值得关注，但截至接入时官方 Go 导出器仍是 `v0.x`（beta），
版本随 SDK 联动，跟随它意味着把不兼容变更引进入口层。而出口这一层本来就不该由
框架承担：

- stdout / 文件是**事实标准**，任何采集器都读得懂；
- 转发、鉴权、重试、背压、批量属于采集器职责，放进进程内会与业务抢资源；
- 想接 OTel，用 Collector 的 `filelog` receiver 读同一条 JSON 流即可，零代码改动。

真要进程内直推，后续可加一个 `log.otlp.endpoint` 配置驱动的 sink，届时只需实现
一个 `zapcore.Core`，不影响调用方。当前不做。

## 八、W3C traceparent 的段位（容易取错）

```
traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01
             │  │                                │                └─ flags（2 位，采样位）
             │  │                                └─ parent-id / span-id（16 位）
             │  └─ trace-id（32 位）
             └─ version（2 位）
```

两段长度不同，**trace-id 是第 2 段**。取成第 3 段不会报错，只会让本系统记下的
“链路号”变成上游的 span-id——两边各成一条链，排查时表现为「APM 里两个系统
各有一条孤立链路」。

入站（`middleware.Trace`）：`X-Trace-Id` 优先（内部约定），否则严格校验
`traceparent`（版本、全小写十六进制、非全零）；非法即重新生成，不把垃圾值
带进链路。上游 span-id 存为 `parent_span_id`，供日志关联。

出站（`pkg/client`）：同时发 `X-Trace-Id` 与 `traceparent`（`00-<trace-id>-<新 span-id>-01`），
parent-id 每次调用新生成。链路号不是标准 32 位十六进制时**不发** `traceparent`——
下游会把非法值判为无效并重启追踪，比不发更糟。

## 九、前端埋点

前端没有任何观测一直是个洞：用户白屏、组件报错、页面加载慢，后端日志里看不到。
现在补上最小闭环，仍然遵守「采集在应用、存储交给平台」的分工。

### 9.1 上报什么

| 类型 | 来源 | 默认采样 |
| --- | --- | --- |
| `error` | `window.onerror`、`unhandledrejection`、Vue `errorHandler`、资源加载失败 | 100% |
| `pageview` | 路由 `afterEach`，page 用路由模板（`/system/user/:id`），不用完整 URL | 10% |
| `web-vital` | `web-vitals` 库：LCP / INP / CLS / FCP / TTFB | 100%（每页一次） |
| `event` | 预留的业务事件（当前未使用） | 100% |

传输用 `navigator.sendBeacon`（W3C Beacon，页面卸载时也能送出），失败回退 `fetch + keepalive`。
攒批 5 秒或 50 条，页面隐藏/卸载时立即冲刷。

### 9.2 端点

`POST /api/v1/frontend/events`，**匿名可调**——登录页也会白屏，要求登录等于把最
需要的那类错误挡在门外。因此它属于公开写入口，与认证入口共享独立的限流额度
（`rate_limit.auth_rps`），不占用全站额度。

挂在 `/api/v1` 的公开组而不是 `/api/open/v1`：后者整组以 `apikey` 模块为前提，
而 `base` / `gov` 发行版不带 apikey——埋在 open 组会让这些产品的埋点端点整组消失，
前端一直往 404 上报且没有任何提示。

请求体是数组，单批最多 50 条；`type` 只有上表四类，服务端按白名单过滤——
标签基数由服务端决定，不能让外部写入。字段超长（page 128 / message 512 / stack 4096）
在服务端截断，截断按 rune 边界，不会切出半个汉字。

响应恒为 `204`，包括超量与格式错误：埋点端点不该因为调用方出错返回 4xx 引发重试风暴。

### 9.3 后端怎么存

两处，都是「标准出口」：

1. **Prometheus 指标**（聚合）：
   - `tenon_frontend_events_total{type,page}`
   - `tenon_frontend_errors_total{page,kind}`
   - `tenon_frontend_web_vital_milliseconds{metric}`（LCP/INP/FCP/TTFB）
   - `tenon_frontend_cumulative_layout_shift`（CLS 无单位，单独 gauge）
2. **结构化日志**（明细）：错误一条 `Warn`，带 `page` / `exception.type` /
   `exception.message` / `exception.stacktrace` / `frontend_trace_id`，与后端日志同一个出口。

不落库：前端事件是诊断数据，量比业务日志大、价值比审计低，入库只会多一张要清理的表。
要查「最近前端报了什么错」，按 `page` 或 `kind` 在日志系统里过滤即可。

### 9.4 隐私边界

只上报 message 与 stack，不上报任何输入内容；page 用路由模板，查询参数（可能含用户输入）
不进标签也不进日志。采样与批量本身也是减少数据暴露的手段。

## 十、按链路还原一次请求

1. 响应头 `X-Trace-Id` 与响应体 `traceId` 给到调用方；
2. 运维在「操作日志」里粘这个值，或点详情里的 Trace ID，得到该请求的审计时间轴
   （`GET /api/v1/logs/trace/{traceId}`）；
3. 运行日志里同样的 `trace_id` 去外部系统查，看 SQL、下游调用与错误堆栈。

审计侧只记写操作（`GET` / `HEAD` / `OPTIONS` 跳过），所以纯查询请求的链路视图会空；
要看读请求，去运行日志里按 `trace_id` 查访问日志。
