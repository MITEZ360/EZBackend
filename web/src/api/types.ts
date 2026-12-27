/** 通用分页结果，与后端 PageData 对齐 */
export interface PageResult<T> {
  list: T[]
  total: number
  page: number
  pageSize: number
  pages: number
}

/** 列表查询参数（后端白名单：page / page_size / sort / order / keyword + 过滤字段） */
export interface ListQuery {
  page?: number
  page_size?: number
  sort?: string
  order?: 'asc' | 'desc'
  keyword?: string
  [key: string]: unknown
}

export interface TokenPair {
  accessToken: string
  refreshToken: string
  tokenType: string
  expiresIn: number
}

export interface UserInfo {
  id: string
  username: string
  nickname: string
  realName?: string
  avatar?: string
  email?: string
  phone?: string
  gender?: number
  deptId?: string
  deptName?: string
  isSuper: boolean
  /** 用户展示偏好：语言、IANA 时区与主题（JSON 文本），空值表示跟随默认 */
  locale?: string
  timezone?: string
  theme?: string
  totpEnabled?: boolean
  /** 口令由管理员设定或为一次性初始口令，前端必须先进强制改密页 */
  passwordReset?: boolean
  /** 剩余可用恢复码数量（仅个人中心接口返回） */
  recoveryCodesLeft?: number
  roles: string[]
  perms: string[]
  lastLoginAt?: string
  /** 当前会话 ID，用于在在线用户列表中标记自己 */
  sessionId?: string
}

/** 当前系统允许用户自助修改的个人资料项（由运行参数 profile.* 控制） */
export interface ProfileEditable {
  avatar: boolean
  nickname: boolean
  realName: boolean
  email: boolean
  phone: boolean
  gender: boolean
}

/** 菜单节点：type=dir 目录 / menu 页面 / button 权限点 */
export interface MenuNode {
  id: string
  parentId: string
  name: string
  path?: string
  component?: string
  icon?: string
  type: 'dir' | 'menu' | 'button'
  perm?: string
  sort: number
  visible: boolean
  keepAlive?: boolean
  status?: number
  createdAt?: string
  children?: MenuNode[]
}

export interface RoleBrief {
  id: string
  code: string
  name: string
  dataScope: number
  status: number
}

export interface RoleRow extends RoleBrief {
  createdAt: string
  updatedAt: string
  description?: string
  sort: number
  menuIds?: string[]
  userCount?: number
}

export interface DeptNode {
  id: string
  parentId: string
  name: string
  leader?: string
  phone?: string
  email?: string
  sort: number
  status: number
  userCount?: number
  createdAt?: string
  children?: DeptNode[]
}

export interface UserRow {
  id: string
  createdAt: string
  updatedAt: string
  username: string
  nickname: string
  realName?: string
  email?: string
  phone?: string
  gender?: number
  deptId?: string
  status: number
  isSuper: boolean
  remark?: string
  lastLoginAt?: string
  lastLoginIp?: string
  loginCount?: number
  totpEnabled?: boolean
  roles?: RoleBrief[]
  dept?: { id: string; name: string }
  /* 会员信息 */
  membershipLevelId?: string
  membershipStartAt?: string | null
  membershipExpireAt?: string | null
  membership?: MembershipLevel | null
  membershipState?: MembershipState
}

/* ---------------------------------------------------------------- 会员 */
export type MembershipState = 'none' | 'active' | 'expired' | 'disabled'

export interface MembershipBenefit {
  key: string
  label: string
  value: string
}

export interface MembershipLevel {
  id: string
  code: string
  name: string
  rank: number
  status: number
  description?: string
  /** 开通时的默认天数，0 表示长期有效 */
  defaultDays: number
  /** 充值售价（分），0 表示不可自助购买；只有装配充值模块时才有值 */
  price?: number
  /** 徽章标识色 #RRGGBB */
  color?: string
  benefits: MembershipBenefit[]
  /** 当前有效会员数（列表接口返回） */
  userCount?: number
  createdAt?: string
  updatedAt?: string
}

export interface MembershipSnapshot {
  member: boolean
  state: MembershipState
  level?: MembershipLevel | null
  levelId?: string
  startAt?: string | null
  expireAt?: string | null
  /** 剩余天数，-1 表示长期有效 */
  daysLeft: number
  benefits: Record<string, string>
  /** 可对比的等级目录（仅 /membership/me 返回） */
  levels?: MembershipLevel[]
}

/* ------------------------------------------------------------------ 字典 */
export interface DictItem {
  id: string
  typeCode: string
  label: string
  value: string
  tagColor?: string
  sort: number
  status: number
  remark?: string
}

export interface DictTypeRow {
  id: string
  createdAt: string
  code: string
  name: string
  remark?: string
  status: number
  items?: DictItem[]
}

/* ------------------------------------------------------------ 参数与公告 */
export type ConfigValueType = 'string' | 'text' | 'int' | 'float' | 'bool' | 'select' | 'theme' | 'json'

export interface ConfigRow {
  id: string
  createdAt: string
  key: string
  value: string
  name: string
  group: string
  encrypted: boolean
  public: boolean
  remark?: string
  /** 参数值类型，决定编辑控件与后端校验规则 */
  type: ConfigValueType
  /** select 类型的候选项 */
  options?: string[]
  /** 系统内置参数：不能删除、不能改参数名，只能改值 */
  builtin?: boolean
  min?: number
  max?: number
}

export type NoticeType = 'notice' | 'announcement' | 'warning'

export interface NoticeRow {
  id: string
  createdAt: string
  title: string
  content: string
  type: NoticeType
  status: number
  publisherId?: string
  publishAt?: string
}

/* -------------------------------------------------------------- 定时任务 */
export interface JobRow {
  id: string
  createdAt: string
  name: string
  cron: string
  handler: string
  params?: string
  status: number
  remark?: string
  lastRunAt?: string
  nextRunAt?: string
  runCount: number
  failCount: number
  lastResult?: string
}

export interface JobLogRow {
  id: string
  jobId: string
  jobName: string
  status: number
  output?: string
  costMs: number
  startedAt: string
}

/* ------------------------------------------------------------------ 文件 */
export interface FileRow {
  id: string
  createdAt: string
  name: string
  path: string
  url: string
  mime: string
  ext: string
  size: number
  hash?: string
  uploaderId?: string
  storage: string
}

/* ------------------------------------------------------------------ 审计 */
export interface LoginLogRow {
  id: string
  userId?: string
  username: string
  ip: string
  location?: string
  browser?: string
  os?: string
  status: number
  message?: string
  createdAt: string
}

export interface OperationLogRow {
  id: string
  userId?: string
  username?: string
  module: string
  action: string
  method: string
  path: string
  ip?: string
  request?: string
  response?: string
  status: number
  costMs: number
  traceId?: string
  error?: string
  createdAt: string
}

export interface OnlineSessionRow {
  id: string
  userId: string
  username: string
  nickname: string
  ip: string
  browser: string
  os: string
  lastSeenAt: string
  loginAt: string
}

/* ------------------------------------------------------------------ 监控 */
export interface PoolStats {
  openConnections: number
  inUse: number
  idle: number
  maxOpen: number
  waitCount: number
  waitDurationSeconds: number
}

export interface SystemInfo {
  app: {
    name: string
    version: string
    env: string
    mode: string
    startedAt: string
    uptimeSeconds: number
  }
  /** 数值来源为 go_* / process_* 标准指标，单位写在字段名里 */
  runtime: {
    goVersion: string
    os: string
    arch: string
    /** 核数，不是使用率 */
    cpuCores: number
    goroutines: number
    heapAllocBytes: number
    allocBytes: number
    sysBytes: number
    gcCycles: number
    /** 累计 CPU 秒数，取差值得使用率 */
    cpuSecondsTotal: number
    residentMemoryBytes: number
    openFileDescriptors: number
  }
  database: { driver: string; version: string; pool: PoolStats; poolError?: string }
  cache: { kind: string }
  rateLimit: { kind: string }
  storage: { kind: string }
  http: { routes: number; port: number }
}

export interface MonitorSummary {
  /** 直方图 _count 之和，即请求数 */
  count: number
  successes: number
  failures: number
  successRate: number
  p95Ms: number
}

export interface MonitorOverview {
  http: MonitorSummary
  db: MonitorSummary
  outbound: MonitorSummary
  /** 对应 http_server_active_requests */
  activeRequests: number
}

export interface RouteInfo {
  method: string
  path: string
  name?: string
}

/** 路由目录条目：运行时路由 + 作用/备注/示例 */
/** 路由鉴权方式：匿名 / 登录即可 / 权限点 */
export type RouteKind = 'anon' | 'public' | 'self' | 'perm' | 'api_key'

export interface RouteEntry {
  method: string
  path: string
  name?: string
  /** 业务分组，来自路由目录 */
  group: string
  /** 挂载分组：public / authed / open */
  groupKind: string
  kind: RouteKind
  perm?: string
  /** 匿名理由，只有 kind=anon 有值 */
  reason?: string
  module: string
  title: string
  desc: string
  example: string
  registered: boolean
  /** 权限点是否有对应菜单项：false 表示角色树勾不到，提交不了授权 */
  grantable: boolean
  /** 鉴权方式写死，页面不允许调整 */
  fixed: boolean
  /** 当前值来自代码默认还是后台覆盖 */
  source: 'default' | 'override'
  defaultKind: RouteKind
  defaultPerm?: string
  /** 覆盖行指向的路由已不存在 */
  stale?: boolean
}

/** 一条接口的鉴权配置：当前值 + 代码默认值 + 是否允许改 */
export interface PolicyRow {
  method: string
  path: string
  kind: RouteKind
  perm?: string
  reason?: string
  /** default 表示按代码声明，override 表示被后台改过 */
  source: 'default' | 'override'
  defaultKind: RouteKind
  defaultPerm?: string
  /** 写死的接口：登录入口、凭据维护、授权管理自身 */
  fixed: boolean
  /** 所在路由组：public / authed / open */
  group?: string
  module: string
  /** 覆盖行指向的路由已不存在（改名或删除） */
  stale?: boolean
  operator?: string
  updatedAt?: string
  remark?: string
}

export interface PolicyPage {
  list: PolicyRow[]
  total: number
  /** 分页字段与全局分页契约一致（page/pageSize/pages） */
  page: number
  pageSize: number
  pages: number
  /** 分组枚举带计数，供筛选下拉；基于全量而非当前页 */
  groups: { name: string; count: number }[]
  fixed: number
  override: number
  stale: number
}

export interface RoutePage {
  list: RouteEntry[]
  total: number
  page: number
  pageSize: number
  registered: number
  unregistered: number
  anon: number
  self: number
  perm: number
  ungrantable: number
  groups: { name: string; count: number }[]
}

/** 缓存概况：Redis 的命中数与内存为实例级统计 */
export interface CacheOverview {
  kind: string
  prefix: string
  version: string
  dbKeys: number
  usedMemory: number
  hits: number
  misses: number
  capacity: number
  keys: number
  expiring: number
  persistent: number
  keyBytes: number
  truncated: boolean
  namespaces: { name: string; count: number }[]
}

/** 缓存键：ttl 单位为秒，-1 永不过期，-2 已不存在 */
export interface CacheKey {
  key: string
  namespace: string
  type: string
  size: number
  ttl: number
}

export interface CacheKeyPage {
  list: CacheKey[]
  total: number
  page: number
  pageSize: number
  truncated: boolean
}

/* -------------------------------------------------------------- 站内消息 */
export type MessageType = 'notice' | 'announcement' | 'warning' | 'system'

export interface MessageItem {
  id: string
  messageId: string
  title: string
  excerpt: string
  type: MessageType
  link?: string
  senderName?: string
  readAt?: string
  createdAt: string
}

export interface MessageDetail {
  id: string
  messageId: string
  title: string
  content: string
  type: MessageType
  link?: string
  senderName?: string
  readAt?: string
  createdAt: string
}

export interface MessageSentRow {
  id: string
  createdAt: string
  title: string
  type: MessageType
  audience: 'all' | 'role' | 'user'
  link?: string
  senderName?: string
  status: number
  total: number
  read: number
  refType?: string
}

/** 机器身份：服务端密钥可用于爬虫/服务间调用，客户端标识仅用于识别来源 */
export interface APIKeyRow {
  id: string
  createdAt: string
  updatedAt: string
  name: string
  prefix: string
  kind: 'service' | 'client'
  scopes: string[]
  ipAllow: string[]
  rateRps: number
  rateBurst: number
  dailyQuota: number
  expireAt?: string
  lastUsedAt?: string
  lastUsedIp?: string
  status: number
  remark?: string
  creatorName?: string
  todayUsage: number
}

/** 资讯条目。列表接口不返回 content，详情接口才带正文 */
export interface NewsArticle {
  id: string
  sourceId: string
  sourceCode: string
  sourceName: string
  externalId: string
  title: string
  summary?: string
  content?: string
  /** 正文格式：plain / markdown / html */
  contentFormat: 'plain' | 'markdown' | 'html'
  url?: string
  author?: string
  category: string
  /** 高级内容：开启 news.premium 后仅会员可读详情 */
  premium?: boolean
  tags: string[]
  coverUrl?: string
  wordCount: number
  viewCount: number
  publishedAt: string
  ingestedAt: string
  status: number
}

export interface NewsSource {
  id: string
  createdAt: string
  updatedAt: string
  code: string
  name: string
  kind: 'crawler' | 'api' | 'rss'
  icon?: string
  color?: string
  sort: number
  homepage?: string
  status: number
  lastIngestAt?: string
  totalIngested: number
  remark?: string
}

export interface NewsCategory {
  id: string
  createdAt: string
  updatedAt: string
  code: string
  name: string
  icon?: string
  color?: string
  sort: number
  status: number
  remark?: string
  articleCount: number
}

export interface NewsCount {
  name: string
  count: number
}

export interface NewsStats {
  total: number
  today: number
  last24h: number
  categories: NewsCount[]
  sources: NewsCount[]
  retentionDays: number
}

/* -------------------------------------------------------------- 配置中心 */
export interface ConfigChoice {
  value: string
  label: string
  description?: string
  /** 依赖项，勾选时会一并选中 */
  dependsOn?: string[]
  /** 常驻项，不可取消 */
  locked?: boolean
}

export interface ConfigItem {
  key: string
  group: string
  name: string
  description: string
  type: 'string' | 'text' | 'bool' | 'int' | 'float' | 'duration' | 'list' | 'secret'
  unit?: string
  options?: string[]
  choices?: ConfigChoice[]
  default: string
  hot: boolean
  restart: boolean
  secret: boolean
  min?: number
  max?: number
  value: string
  source: 'governance' | 'db' | 'file' | 'default'
  overridden: boolean
  editable: boolean
  /** 运行期实际生效值（仅 modules.enabled） */
  running?: string[]
  runningSource?: string
}

export interface ConfigGroup {
  name: string
  label: string
  description: string
  items: ConfigItem[]
}

export interface DeployItem {
  key: string
  name: string
  value: string
  description: string
}

export interface ConfigDeploy {
  items: DeployItem[]
  note: string
}

export interface ConfigListResult {
  groups: ConfigGroup[]
  deploy: ConfigDeploy
}

export interface ConfigApplyResult {
  applied: string[]
  needRestart: string[]
  changed: number
  configVersion: number
  message: string
}

/* ---------------------------------------------------------------- 集群 */
export interface ClusterNode {
  id: string
  name: string
  host: string
  port: number
  version: string
  configVersion: number
  status: 'online' | 'offline'
  online: boolean
  self: boolean
  leader: boolean
  lagging: boolean
  startedAt: string
  lastSeen: string
}

export interface ClusterNodesResult {
  /** cluster.enabled 决定是否登记节点；不存在中间的单机降级态 */
  mode: 'cluster' | 'disabled'
  nodeId: string
  nodes: ClusterNode[]
}

export interface ClusterTarget {
  nodeId: string
  nodeName: string
  status: string
  message: string
  startedAt?: string
  finishedAt?: string
}

export interface ClusterCommand {
  id: string
  action: 'restart' | 'reload-config'
  scope: 'all' | 'selected'
  status: string
  total: number
  succeeded: number
  failed: number
  operator: string
  createdAt: string
  targets: ClusterTarget[]
}

export interface ClusterCommandsResult {
  list: ClusterCommand[]
}

/** 环境清单里的一项：另一套可以跳转过去的部署 */
export interface EnvRow {
  id: string
  name: string
  env: string
  scheme: string
  host: string
  port: number
  /** 后端拼好的跳转地址，host 为空时是空串 */
  url: string
  color: string
  /** 本环境由服务端按 app.env 判定，前端只读 */
  current: boolean
  /** 协议与端口由部署决定、页面不可改（本环境且没有前置网关时为 true） */
  addressLocked: boolean
  /** auto：地址是启动时探测本机 IP 填入的（会跟随网段）；ui：页面填的，不再自动覆盖 */
  source: string
  sort: number
  status: number
  remark?: string
  createdAt: string
}

/** 公开接口下发的本环境标识 */
export interface EnvPublic {
  name: string
  env: string
  color: string
  siteName: string
  /** 站点图标地址（app.icon）；空串表示使用名称首字与默认 favicon */
  icon: string
  version: string
}
