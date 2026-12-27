// Package config 基于 Viper 提供分层配置：默认值 -> 配置文件 -> 环境变量 -> 动态覆盖。
// 环境变量约定：TENON_SERVER_PORT 对应 server.port（点号替换为下划线）。
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// Config 是应用全量配置。
type Config struct {
	App       App       `mapstructure:"app"`
	I18n      I18n      `mapstructure:"i18n"`
	Server    Server    `mapstructure:"server"`
	Log       Log       `mapstructure:"log"`
	DB        DB        `mapstructure:"db"`
	Redis     Redis     `mapstructure:"redis"`
	Cache     Cache     `mapstructure:"cache"`
	JWT       JWT       `mapstructure:"jwt"`
	Security  Security  `mapstructure:"security"`
	Storage   Storage   `mapstructure:"storage"`
	Mail      Mail      `mapstructure:"mail"`
	CORS      CORS      `mapstructure:"cors"`
	RateLimit RateLimit `mapstructure:"rate_limit"`
	Metrics   Metrics   `mapstructure:"metrics"`
	Micro     Micro     `mapstructure:"micro"`
	// Gov 是治理面数据面（网关/服务实例）的订阅参数。
	Gov       Gov       `mapstructure:"gov"`
	Modules   Modules   `mapstructure:"modules"`
	Runtime   Runtime   `mapstructure:"runtime"`
	News      News      `mapstructure:"news"`
	Audit     Audit     `mapstructure:"audit"`
	Migration Migration `mapstructure:"migration"`
	Backup    Backup    `mapstructure:"backup"`
	OAuth     OAuth     `mapstructure:"oauth"`
	Docs      Docs      `mapstructure:"docs"`
	Cluster   Cluster   `mapstructure:"cluster"`

	// 可选能力：自助注册/短信登录、短信网关、支付网关。
	// 默认全部关闭；只有装配了 cnauth / recharge 模块时才需要填。
	CN      CN      `mapstructure:"cn"`
	SMS     SMS     `mapstructure:"sms"`
	Payment Payment `mapstructure:"payment"`
}

// Audit 审计队列满载时的行为。
type Audit struct {
	// DropPolicy 取 drop（默认，队列满立即丢弃并计数）或 block（最多等待 200ms 背压）。
	DropPolicy string `mapstructure:"drop_policy"`
}

// Cluster 多节点协同参数。
//
// 节点身份用于在共享数据库里登记自己，重启后必须保持不变，因此默认取
// runtime.instance_id，留空时用 hostname:port 推导。所有节点必须连接
// 同一个数据库；SQLite 部署会自动退化为单节点（无跨进程协调能力）。
type Cluster struct {
	Enabled       bool          `mapstructure:"enabled"`
	Name          string        `mapstructure:"name"`
	AdvertiseAddr string        `mapstructure:"advertise_addr"`
	Heartbeat     time.Duration `mapstructure:"heartbeat"`
	OfflineAfter  time.Duration `mapstructure:"offline_after"`
}

// UseCluster 判断是否启用节点登记与指令下发。
//
// 不再按 SQLite 禁用：单实例也需要在集群页看到自己，否则"节点列表为空"
// 会被误判成故障。单机下没有可下发的其它节点，指令下发自然退化为一条记录。
func (c *Config) UseCluster() bool {
	return c.Cluster.Enabled
}

// I18n 语言协商参数。
// 支持的语言由 pkg/i18n 决定；此处只配置客户端未声明语言时的兜底。
type I18n struct {
	DefaultLocale string `mapstructure:"default_locale"`
}

// Modules 业务模块启停参数。
// Enabled 为空时全部启用；非空时只启用列出的模块（自动补齐依赖，基础模块常驻）。
// 与 micro.modules 的区别：后者只在 micro.mode=service 生效，本项在单体模式也能裁剪。
type Modules struct {
	Enabled []string `mapstructure:"enabled"`
}

// News 资讯聚合参数。
type News struct {
	// RetentionDays 资讯保留天数，超期由定时任务物理删除。
	RetentionDays int `mapstructure:"retention_days"`
	// Premium 开启高级内容会员控制：带 premium 标记的资讯详情要求登录且
	// 拥有 news.premium 会员权益。
	Premium bool `mapstructure:"premium"`
	// FreeWindowDays 非会员可见的历史天数上限；0 表示不限制（与保留期一致）。
	FreeWindowDays int `mapstructure:"free_window_days"`
}

// Migration 数据库结构变更策略。
//
// versioned：按版本号执行迁移函数（支持回滚与数据回填），生产推荐；
// auto：沿用 GORM AutoMigrate，只增不减，适合本地快速迭代；
// off：完全不迁移，由外部 DBA 或 CI 执行 migrate 子命令。
type Migration struct {
	Mode      string `mapstructure:"mode"`
	TableName string `mapstructure:"table_name"`
}

// Mode 归一化迁移模式。
func (m Migration) ResolveMode() string {
	switch strings.ToLower(strings.TrimSpace(m.Mode)) {
	case "auto":
		return "auto"
	case "off", "none", "disabled":
		return "off"
	default:
		return "versioned"
	}
}

// VersionTable 返回版本记录表名，留空时使用 goose 默认值。
func (m Migration) VersionTable() string {
	if v := strings.TrimSpace(m.TableName); v != "" {
		return v
	}
	return "tenon_schema_migrations"
}

// Backup 数据库备份参数。
//
// 备份产物落在 Dir，文件名形如 tenon-sqlite-20261112-152524.db.gz；
// Retain 只保留最近 N 份，Compress 用 gzip 压缩。MySQL / PostgreSQL
// 通过外部 dump 工具导出，路径可配置，未安装时备份任务会明确报错。
type Backup struct {
	Enabled      bool   `mapstructure:"enabled"`
	Dir          string `mapstructure:"dir"`
	Retain       int    `mapstructure:"retain"`
	Compress     bool   `mapstructure:"compress"`
	MySQLDump    string `mapstructure:"mysql_dump"`
	MySQLRestore string `mapstructure:"mysql_restore"`
	PGDump       string `mapstructure:"pg_dump"`
	PGRestore    string `mapstructure:"pg_restore"`
	// AllowRestore 打开后才允许通过管理接口触发恢复；恢复会替换当前库，
	// 需要重启进程，默认关闭以免误操作。
	AllowRestore bool `mapstructure:"allow_restore"`

	// GFS 分档保留：按小时/天/周/月的「槽位」各留 N 份，避免断档时把窗口内唯一备份删掉。
	// 均为 0 时退回旧行为（仅按 Retain 保留最近 N 份）；无论哪档都永不删除最新一份。
	RetainHourly  int `mapstructure:"retain_hourly"`
	RetainDaily   int `mapstructure:"retain_daily"`
	RetainWeekly  int `mapstructure:"retain_weekly"`
	RetainMonthly int `mapstructure:"retain_monthly"`
}

// UseGFS 是否启用了分档保留策略。
func (b Backup) UseGFS() bool {
	return b.RetainHourly > 0 || b.RetainDaily > 0 || b.RetainWeekly > 0 || b.RetainMonthly > 0
}

// EffectiveDir 返回实际备份目录。
func (b Backup) EffectiveDir() string {
	if strings.TrimSpace(b.Dir) != "" {
		return b.Dir
	}
	return "data/backups"
}

// OAuth 第三方登录参数。
//
// 新增渠道只需在 providers 里加一段配置，代码不需要改动：
// 每个 provider 自行声明端点、scope 以及用户信息字段到本系统字段的映射。
// 敏感凭据建议用环境变量 TENON_OAUTH_<NAME>_CLIENT_ID / _CLIENT_SECRET 覆盖，
// 避免明文写进配置文件。
type OAuth struct {
	Enabled      bool            `mapstructure:"enabled"`
	CallbackBase string          `mapstructure:"callback_base"`
	FrontendPath string          `mapstructure:"frontend_path"`
	StateTTL     time.Duration   `mapstructure:"state_ttl"`
	Providers    []OAuthProvider `mapstructure:"providers"`
}

// OAuthProvider 单个第三方身份提供商（通用 OAuth2 / OIDC）。
type OAuthProvider struct {
	Name         string            `mapstructure:"name"`
	Label        string            `mapstructure:"label"`
	Icon         string            `mapstructure:"icon"`
	Enabled      bool              `mapstructure:"enabled"`
	ClientID     string            `mapstructure:"client_id"`
	ClientSecret string            `mapstructure:"client_secret"`
	AuthURL      string            `mapstructure:"auth_url"`
	TokenURL     string            `mapstructure:"token_url"`
	UserInfoURL  string            `mapstructure:"user_info_url"`
	EmailURL     string            `mapstructure:"email_url"`
	Scopes       []string          `mapstructure:"scopes"`
	FieldMap     map[string]string `mapstructure:"field_map"`
	// AutoRegister 未绑定且匹配不到本地账号时自动创建用户。
	AutoRegister bool `mapstructure:"auto_register"`
	// LinkExisting 允许按 MatchBy 把外部身份关联到已有本地账号。
	LinkExisting bool     `mapstructure:"link_existing"`
	MatchBy      string   `mapstructure:"match_by"`
	DefaultRoles []string `mapstructure:"default_roles"`
	// AuthStyle 对应 oauth2.AuthStyle：in_header / in_params / auto。
	AuthStyle   string            `mapstructure:"auth_style"`
	ExtraAuth   map[string]string `mapstructure:"extra_auth"`
	UserInfoRaw bool              `mapstructure:"user_info_raw"` // true 时用 POST 提交 token

	// ---- 国内渠道协议适配 ----
	// Protocol 协议适配器：空 / standard 走通用 OAuth2；wechat / qq 走专用流程。
	Protocol string `mapstructure:"protocol"`
	// AuthorizeSuffix 附加到授权 URL 末尾的片段，微信扫码登录需要 #wechat_redirect。
	AuthorizeSuffix string `mapstructure:"authorize_suffix"`
	// ExtraTokenParams 令牌交换时附加的参数（微信 appid/secret，QQ fmt=json）。
	ExtraTokenParams map[string]string `mapstructure:"extra_token_params"`
	// TokenParamsInQuery 为 true 时令牌交换参数放 query 而非表单 body。
	TokenParamsInQuery bool `mapstructure:"token_params_in_query"`
	// ProfileQuery 用户信息接口的附加 query 参数（模板支持 {token} 与 {openid}）。
	ProfileQuery map[string]string `mapstructure:"profile_query"`
	// ProfilePrefetchURL 拉取用户信息前先请求的端点（QQ 的 /oauth2.0/me），用于取 openid。
	ProfilePrefetchURL string `mapstructure:"profile_prefetch_url"`
	// ProfilePrefetchFields 从 prefetch 响应中提取的字段映射，如 {openid: "openid"}。
	ProfilePrefetchFields map[string]string `mapstructure:"profile_prefetch_fields"`
	// ProfileJSONP 为 true 时 prefetch 响应是 callback({...}) 形式，需剥壳。
	ProfileJSONP bool `mapstructure:"profile_jsonp"`
}

// Active 判断 provider 是否可以对外提供。
func (p OAuthProvider) Active() bool {
	return p.Enabled && p.ClientID != "" && p.ClientSecret != "" &&
		p.AuthURL != "" && p.TokenURL != "" && p.UserInfoURL != ""
}

// Docs 自动接口文档参数。
//
// Enabled 为三态：nil 时开发环境自动开启、生产环境自动关闭。
type Docs struct {
	Enabled *bool  `mapstructure:"enabled"`
	Path    string `mapstructure:"path"`
}

// UseDocs 判断是否挂载 Swagger UI。
func (d Docs) UseDocs(isProd bool) bool {
	if d.Enabled != nil {
		return *d.Enabled
	}
	return !isProd
}

// EffectivePath 返回文档挂载前缀。
func (d Docs) EffectivePath() string {
	p := strings.TrimSpace(d.Path)
	if p == "" {
		return "/docs"
	}
	return "/" + strings.Trim(p, "/")
}

// App 应用基础信息。
//
// 这里只放"这套部署是什么"的最小事实：叫什么、什么环境、什么版本、哪个时区。
// 环境切换清单、地址、配色这些会变的运营数据一律进数据库（system 模块的
// 环境设置页），配置里不再声明——配置越短，迁移和排错越不会出错。
type App struct {
	Name string `mapstructure:"name"`
	// Icon 是站点图标地址：控制台侧栏、登录页与浏览器标签页（favicon）共用。
	// 为空时显示名称首字与默认 favicon；可填上传后的 /uploads/... 地址或外部 URL。
	Icon        string `mapstructure:"icon"`
	Env         string `mapstructure:"env"` // dev / test / prod
	Version     string `mapstructure:"version"`
	Description string `mapstructure:"description"`
	Timezone    string `mapstructure:"timezone"`
}

// Server HTTP 服务参数。
type Server struct {
	Host            string        `mapstructure:"host"`
	Port            int           `mapstructure:"port"`
	Mode            string        `mapstructure:"mode"` // debug / release
	ReadTimeout     time.Duration `mapstructure:"read_timeout"`
	WriteTimeout    time.Duration `mapstructure:"write_timeout"`
	IdleTimeout     time.Duration `mapstructure:"idle_timeout"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	MaxBodySize     int64         `mapstructure:"max_body_size"`
	// WebDir 是外部前端构建目录（如用户端 dist）。默认 "web" 表示只托管
	// 二进制内嵌的管理控制台；配置为其它目录且该目录存在 index.html 时，
	// 根路径 / 托管外部用户端，内置管理端自动挪到 /admin/（需用
	// VITE_BASE_PATH=/admin/ 构建前端产物）。
	WebDir string `mapstructure:"web_dir"`
	// TrustProxy 是旧开关：true 等于信任任意来源的 X-Forwarded-For。
	// 它只能二选一（信或不信），部署在网关后时两种选择都错：
	//   false → 所有请求 IP 都是网关地址，全站变成一个限流桶；
	//   true  → 攻击者可伪造 XFF，限流形同虚设。
	// 新部署请用 TrustedProxies 指定网关网段，此开关仅为兼容保留。
	TrustProxy bool `mapstructure:"trust_proxy"`
	// TrustedProxies 是可信代理的 CIDR 列表（如 ["10.42.0.0/16"]）。
	// 只有来自这些网段的请求，X-Forwarded-For 才会被采信。
	TrustedProxies []string `mapstructure:"trusted_proxies"`
	TLSCert        string   `mapstructure:"tls_cert"`
	TLSKey         string   `mapstructure:"tls_key"`
}

// Log 日志参数。
type Log struct {
	Level    string `mapstructure:"level"`
	Format   string `mapstructure:"format"` // json / console
	Dir      string `mapstructure:"dir"`
	Filename string `mapstructure:"filename"`
	// Redact 是否对敏感字段做掩码。默认开：日志一旦离开进程就收不回来，
	// 采集端做脱敏要额外配置，属于「接入时需要适配」的那种成本。
	Redact     bool `mapstructure:"redact"`
	MaxSizeMB  int  `mapstructure:"max_size_mb"`
	MaxAgeDays int  `mapstructure:"max_age_days"`
	MaxBackups int  `mapstructure:"max_backups"`
	Compress   bool `mapstructure:"compress"`
	Console    bool `mapstructure:"console"`
	Caller     bool `mapstructure:"caller"`
	// SamplingInitial 是每秒允许全量输出的同类日志条数；0 表示关闭采样。
	// 语义与 zap.Sampler 的 initial/thereafter 一致，不自造参数名。
	SamplingInitial int `mapstructure:"sampling_initial"`
	// SamplingThereafter 是超出 SamplingInitial 后每 N 条保留 1 条；<=1 表示不采样。
	SamplingThereafter int `mapstructure:"sampling_thereafter"`
}

// DB 数据库参数。
type DB struct {
	Driver          string        `mapstructure:"driver"` // sqlite / mysql / postgres
	DSN             string        `mapstructure:"dsn"`
	MaxOpenConns    int           `mapstructure:"max_open_conns"`
	MaxIdleConns    int           `mapstructure:"max_idle_conns"`
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`
	ConnMaxIdleTime time.Duration `mapstructure:"conn_max_idle_time"`
	SlowThreshold   time.Duration `mapstructure:"slow_threshold"`
	LogLevel        string        `mapstructure:"log_level"` // silent / error / warn / info
	AutoMigrate     bool          `mapstructure:"auto_migrate"`
	Seed            bool          `mapstructure:"seed"`
}

// ResolveDriver 解析实际使用的数据库驱动：driver 留空时按 DSN 推断。
// 这样只改一条 DSN 就能从 SQLite 切到 MySQL / PostgreSQL。
func (d DB) ResolveDriver() string {
	if driver := strings.ToLower(strings.TrimSpace(d.Driver)); driver != "" {
		return driver
	}
	dsn := strings.ToLower(strings.TrimSpace(d.DSN))
	switch {
	case strings.HasPrefix(dsn, "mysql://"), strings.HasPrefix(dsn, "mysql:"),
		strings.Contains(dsn, "@tcp("), strings.Contains(dsn, "@unix("):
		return "mysql"
	case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"),
		strings.HasPrefix(dsn, "postgres:"):
		return "postgres"
	case strings.Contains(dsn, "host=") && strings.Contains(dsn, "dbname="):
		return "postgres"
	default:
		return "sqlite"
	}
}

// QuoteIsValue 报告 GORM 的 Explain 输出里双引号是否表示"值"。
//
// mysql / sqlite 用双引号包值（标识符用反引号），postgres 用双引号包标识符
// （值用单引号）。日志侧要按这个语义决定是否替换双引号内容，但方言判断本身
// 只允许出现在配置层——这条语义放在这里，logger 只接收布尔。
func (d DB) QuoteIsValue() bool { return d.ResolveDriver() != "postgres" }

// IsSQLite 报告当前数据库是否为 SQLite（单写入者，不支持多实例共用）。
func (d DB) IsSQLite() bool { return d.ResolveDriver() == "sqlite" }

// Redis 缓存参数。
//
// Enabled 为三态指针：nil 表示自动判断——Addr 非空即启用；
// 显式 false 可强制使用进程内缓存，true 可在 Addr 留空时使用默认地址。
type Redis struct {
	Enabled     *bool         `mapstructure:"enabled"`
	Addr        string        `mapstructure:"addr"`
	Username    string        `mapstructure:"username"`
	Password    string        `mapstructure:"password"`
	DB          int           `mapstructure:"db"`
	PoolSize    int           `mapstructure:"pool_size"`
	Prefix      string        `mapstructure:"prefix"`
	DialTimeout time.Duration `mapstructure:"dial_timeout"`
	ReadTimeout time.Duration `mapstructure:"read_timeout"`
	LocalSize   int           `mapstructure:"local_size"` // 未启用 Redis 时的本地缓存容量
	// Optional 为 true 时，Redis 连接失败会降级为进程内缓存；默认 false，
	// 配置了就用不上不如直接启动失败，避免多实例状态悄悄分裂。
	Optional bool `mapstructure:"optional"`
}

// UseRedis 判断是否启用 Redis：未显式配置时由 addr 是否为空决定。
func (r Redis) UseRedis() bool {
	if r.Enabled != nil {
		return *r.Enabled
	}
	return strings.TrimSpace(r.Addr) != ""
}

// EffectiveAddr 返回实际使用的地址，启用但未填地址时回落本地默认端口。
func (r Redis) EffectiveAddr() string {
	if addr := strings.TrimSpace(r.Addr); addr != "" {
		return addr
	}
	return "127.0.0.1:6379"
}

// Cache 缓存后端选择参数。
//
// Type 支持 auto / local / redis / cloudflare_kv：auto 时优先看 redis.addr，
// 其次看 cache.kv 是否完整配置，都没有则使用进程内 LRU。
// 同时配置了 Redis 与 Cloudflare KV 时必须在 type 中明确选择，避免静默选错后端。
type Cache struct {
	Type string       `mapstructure:"type"`
	KV   CloudflareKV `mapstructure:"kv"`
}

// CloudflareKV 是 Cloudflare Workers KV 的 REST 配置。
type CloudflareKV struct {
	AccountID   string        `mapstructure:"account_id"`
	NamespaceID string        `mapstructure:"namespace_id"`
	APIToken    string        `mapstructure:"api_token"`
	APIBase     string        `mapstructure:"api_base"`
	Prefix      string        `mapstructure:"prefix"`
	Timeout     time.Duration `mapstructure:"timeout"`
	Optional    bool          `mapstructure:"optional"`
}

// ResolveKind 归一化缓存类型；空值与 auto 均返回 auto。
func (c Cache) ResolveKind() string {
	switch strings.ToLower(strings.TrimSpace(c.Type)) {
	case "", "auto":
		return "auto"
	case "local":
		return "local"
	case "redis":
		return "redis"
	case "cloudflare_kv", "kv", "cloudflare", "cloudflare-kv", "workers_kv":
		return "cloudflare_kv"
	default:
		return strings.ToLower(strings.TrimSpace(c.Type))
	}
}

// Configured 判断 Cloudflare KV 的必填项是否齐全。
func (k CloudflareKV) Configured() bool {
	return strings.TrimSpace(k.AccountID) != "" &&
		strings.TrimSpace(k.NamespaceID) != "" &&
		strings.TrimSpace(k.APIToken) != ""
}

// Any 判断是否配置了任意 Cloudflare KV 相关字段，用于识别不完整配置。
func (k CloudflareKV) Any() bool {
	return strings.TrimSpace(k.AccountID) != "" ||
		strings.TrimSpace(k.NamespaceID) != "" ||
		strings.TrimSpace(k.APIToken) != ""
}

// JWT 令牌参数。
type JWT struct {
	Secret     string        `mapstructure:"secret"`
	Issuer     string        `mapstructure:"issuer"`
	AccessTTL  time.Duration `mapstructure:"access_ttl"`
	RefreshTTL time.Duration `mapstructure:"refresh_ttl"`
}

// Security 安全参数。
type Security struct {
	CaptchaEnabled bool `mapstructure:"captcha_enabled"`
	// SelfRegisterEnabled 开放通用账号自助注册（POST /api/v1/auth/signup）。
	// 不依赖短信/邮箱验证码；开启后仍受总体验证码与限流开关约束。
	SelfRegisterEnabled bool          `mapstructure:"self_register_enabled"`
	MaxLoginFail        int           `mapstructure:"max_login_fail"`
	LockDuration        time.Duration `mapstructure:"lock_duration"`
	PasswordMinLen      int           `mapstructure:"password_min_len"`
	PasswordStrength    int           `mapstructure:"password_strength"` // 1 弱(仅长度) 2 中(字母+数字) 3 强(大小写+数字+符号)
	DataEncryptKey      string        `mapstructure:"data_encrypt_key"`
	SessionSingle       bool          `mapstructure:"session_single"` // 同一账号是否只允许一处登录
	// FailCaptchaAfter / FailLockAfter 是失败阶梯的阈值：
	// 达到前者起要求人机校验（不锁定），达到后者才锁定。
	// 拆成两级是为了不再「失败几次就锁死账号」——那样攻击者
	// 故意输错别人的用户名就能把该账号锁掉。
	FailCaptchaAfter int `mapstructure:"fail_captcha_after"`
	FailLockAfter    int `mapstructure:"fail_lock_after"`
	// POWDifficulty 是工作量证明的难度（要求 sha256 前导零位数）。
	// 16 位在普通笔记本上约 50-100ms，脚本吞吐从上千/秒降到几十/秒。
	POWDifficulty int    `mapstructure:"pow_difficulty"`
	POWEnabled    bool   `mapstructure:"pow_enabled"`
	InternalToken string `mapstructure:"internal_token"`
}

// Storage 文件存储参数。
//
// Type 支持 auto / local / s3 / r2：auto 时根据 s3 / r2 配置自动选择，
// 未配置对象存储就落到本地磁盘，零依赖也能跑。
type Storage struct {
	Type     string   `mapstructure:"type"`
	LocalDir string   `mapstructure:"local_dir"`
	BaseURL  string   `mapstructure:"base_url"`
	MaxSize  int64    `mapstructure:"max_size"`
	AllowExt []string `mapstructure:"allow_ext"`
	S3       S3       `mapstructure:"s3"`
	R2       R2       `mapstructure:"r2"`
}

// Kind 解析最终生效的存储类型。
func (s Storage) Kind() string {
	switch strings.ToLower(strings.TrimSpace(s.Type)) {
	case "", "auto":
		if strings.TrimSpace(s.S3.Bucket) != "" && strings.TrimSpace(s.S3.Endpoint) != "" {
			return "s3"
		}
		if strings.TrimSpace(s.R2.Bucket) != "" && strings.TrimSpace(s.R2.AccountID) != "" {
			return "r2"
		}
		return "local"
	case "s3", "oss", "minio", "cos":
		return "s3"
	case "r2", "cloudflare-r2", "cloudflare_r2":
		return "r2"
	default:
		return strings.ToLower(strings.TrimSpace(s.Type))
	}
}

// S3 兼容对象存储参数（MinIO、阿里云 OSS、AWS S3）。
type S3 struct {
	Endpoint  string `mapstructure:"endpoint"`
	Region    string `mapstructure:"region"`
	Bucket    string `mapstructure:"bucket"`
	AccessKey string `mapstructure:"access_key"`
	SecretKey string `mapstructure:"secret_key"`
	UseSSL    bool   `mapstructure:"use_ssl"`
	PublicURL string `mapstructure:"public_url"`
}

// R2 是 Cloudflare R2 对象存储参数（S3 兼容 API）。
// Endpoint 可选，留空按 account_id 推导为 https://<account_id>.r2.cloudflarestorage.com；
// PublicURL 是浏览器可访问的公开地址（自定义域名或 r2.dev），留空时按 endpoint/bucket 拼接。
type R2 struct {
	AccountID string `mapstructure:"account_id"`
	Bucket    string `mapstructure:"bucket"`
	AccessKey string `mapstructure:"access_key"`
	SecretKey string `mapstructure:"secret_key"`
	PublicURL string `mapstructure:"public_url"`
	Endpoint  string `mapstructure:"endpoint"`
}

// Mail 邮件通知参数。
//
// Enabled 同样是三态：nil 表示 host 非空即启用，显式 false 关闭。
type Mail struct {
	Enabled *bool `mapstructure:"enabled"`
	// Provider 邮件发送方式：smtp（默认，需配置 host）或 mock（只写日志，用于本地联调）。
	Provider string `mapstructure:"provider"`
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
	From     string `mapstructure:"from"`
	TLS      bool   `mapstructure:"tls"`
}

// Use 判断是否启用邮件：显式关闭时一律不启用；mock 方式无需 host；
// smtp 方式必须有 host。
func (m Mail) Use() bool {
	if m.Enabled != nil && !*m.Enabled {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(m.Provider), "mock") {
		return true
	}
	return strings.TrimSpace(m.Host) != ""
}

// UseSMTP 判断是否启用 SMTP 邮件：必须有 host，显式关闭时一律不启用。
func (m Mail) UseSMTP() bool {
	return m.Use() && !strings.EqualFold(strings.TrimSpace(m.Provider), "mock")
}

// Runtime 运行期行为参数。
type Runtime struct {
	// Stateless 无状态校验策略：auto 仅告警、strict 阻断启动、off 不检查。
	Stateless string `mapstructure:"stateless"`
	// Instances 计划运行的实例数，大于 1 时 auto 策略会启用无状态校验。
	Instances int `mapstructure:"instances"`
	// InstanceID 实例标识，留空时自动生成，用于日志与只跑一份的任务。
	InstanceID string `mapstructure:"instance_id"`
	// Region/Zone 是部署拓扑标签：region 对应机房或云区域，zone 对应可用区。
	//
	// 只用于标识与就近判断，不参与任何功能开关——把它做成配置分支会让同一份
	// 代码在不同机房跑出不同行为，这正是多数据中心最想避免的事。
	Region string `mapstructure:"region"`
	Zone   string `mapstructure:"zone"`
}

// ConsistencyFingerprint 返回「必须全集群一致」的敏感配置的短指纹。
//
// 多实例部署时，jwt.secret / security.internal_token / security.data_encrypt_key
// 有任何一个不一致，表现都是静默的：token 解不开、内部调用 401、密文读不出。
// 日志里打一个 8 位指纹，让部署方在聚合平台上直接比对，比事后排查便宜得多。
//
// 不做自动阻断：滚动发布期间新旧实例的密钥本来就可能短暂不同，阻断会把
// 正常发布拦死。这里只暴露事实，一致性由配置管理保证。
func (c *Config) ConsistencyFingerprint() string {
	if c == nil {
		return ""
	}
	h := sha256.New()
	// 分隔符避免拼接歧义（"ab"+"c" 与 "a"+"bc"）。
	for _, v := range []string{c.JWT.Secret, c.Security.InternalToken, c.Security.DataEncryptKey} {
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:8]
}

// CacheKindHint 返回将使用的缓存实现，用于启动日志与无状态自检。
func (c *Config) CacheKindHint() string {
	switch c.Cache.ResolveKind() {
	case "local":
		return "local"
	case "redis":
		return "redis"
	case "cloudflare_kv":
		return "cloudflare_kv"
	default:
		if c.Redis.UseRedis() {
			return "redis"
		}
		if c.Cache.KV.Configured() {
			return "cloudflare_kv"
		}
		return "local"
	}
}

// StatelessMode 归一化无状态校验策略。
func (c *Config) StatelessMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Runtime.Stateless)) {
	case "strict":
		return "strict"
	case "off":
		return "off"
	default:
		return "auto"
	}
}

// MultiInstance 判断是否按多实例部署运行：显式实例数优先，其次看微服务形态。
func (c *Config) MultiInstance() bool {
	if c.Runtime.Instances > 1 {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(c.Micro.Mode), "service")
}

// CORS 跨域参数。
type CORS struct {
	AllowOrigins     []string `mapstructure:"allow_origins"`
	AllowMethods     []string `mapstructure:"allow_methods"`
	AllowHeaders     []string `mapstructure:"allow_headers"`
	ExposeHeaders    []string `mapstructure:"expose_headers"`
	AllowCredentials bool     `mapstructure:"allow_credentials"`
	MaxAge           int      `mapstructure:"max_age"`
}

// RateLimit 限流参数。
type RateLimit struct {
	Enabled bool    `mapstructure:"enabled"`
	RPS     float64 `mapstructure:"rps"`
	Burst   int     `mapstructure:"burst"`
	ByUser  bool    `mapstructure:"by_user"`
	// AuthRPS/AuthBurst 是登录、验证码、刷新令牌、第三方回调的独立额度。
	//
	// 与全站额度分开的原因：全站默认 200rps 是按正常调用方定的，用它挡
	// 撞库等于没挡；而把全站额度压到 10rps 又会误伤正常业务。认证入口是
	// 攻击面最集中的固定几跳，单独给一组小额度最省事也最有效。
	AuthRPS   float64 `mapstructure:"auth_rps"`
	AuthBurst int     `mapstructure:"auth_burst"`
	// 匿名请求用双桶，任一超限即拒：
	//   IPRPS 是硬上限——指纹可以伪造，IP 不能（至少要先换出口）；
	//   DeviceRPS 按 IP+设备指纹细分，把 NAT 后面几百台设备拆开，
	//   避免一个出口的人互相挤占。
	// IP 额度必须大于 Device 额度 × 预期设备数，否则设备桶永远先撞。
	IPRPS       float64 `mapstructure:"ip_rps"`
	IPBurst     int     `mapstructure:"ip_burst"`
	DeviceRPS   float64 `mapstructure:"device_rps"`
	DeviceBurst int     `mapstructure:"device_burst"`
}

// Metrics 监控参数。
type Metrics struct {
	Enabled bool   `mapstructure:"enabled"`
	Path    string `mapstructure:"path"`
	Token   string `mapstructure:"token"` // 为空表示仅内网可访问
}

// Micro 微服务参数。
type Micro struct {
	Mode     string        `mapstructure:"mode"` // mono / gateway / service
	Modules  []string      `mapstructure:"modules"`
	Registry Registry      `mapstructure:"registry"`
	Routes   []ProxyRoute  `mapstructure:"routes"`
	Timeout  time.Duration `mapstructure:"timeout"`
	Retries  int           `mapstructure:"retries"`
	Breaker  Breaker       `mapstructure:"breaker"`
}

// Gov 是治理面数据面的订阅参数。
//
// 控制面地址与网关形态的 micro.registry 相互独立：micro.registry 是启动兜底，
// gov.control_url 才是常态配置源。
type Gov struct {
	// ControlURL 控制面地址，如 http://127.0.0.1:9000。
	ControlURL string `mapstructure:"control_url"`
	// PollInterval 版本轮询间隔；SSE 不可用时它决定最大收敛延迟。
	PollInterval time.Duration `mapstructure:"poll_interval"`
	// SnapshotFile 本地快照路径，控制面不可用时靠它启动。
	SnapshotFile string `mapstructure:"snapshot_file"`
	// Enabled 关闭后数据面完全不访问控制面，只用配置文件路由。
	Enabled bool `mapstructure:"enabled"`
	// ServiceName 数据面注册到服务目录时用的服务名。
	//
	// 不能直接取 app.name：那是给人看的显示名（可含中文与空格），
	// 而服务名是路由与实例上报告的主键。
	ServiceName string `mapstructure:"service_name"`
	// AdvertiseAddr 数据面对外声明的 host，留空时取主机名。
	AdvertiseAddr string `mapstructure:"advertise_addr"`
	// Announce 是否把自己登记为服务实例；关闭后只在控制面被动观测不到它。
	Announce bool `mapstructure:"announce"`
	// SelfService 控制面把自身登记为哪个服务的实例。
	//
	// 与 ServiceName 的区别：ServiceName 是数据面（gateway）上报的身份，
	// SelfService 是控制面进程自己出现在服务目录里的身份。独立部署治理面时
	// 它应设成该发行版的服务名，否则所有形态都会显示成同一个 tenon-core。
	SelfService string `mapstructure:"self_service"`
	// DrainDelay 停机时先把自己标记为 draining，再等这么久才关监听。
	//
	// 这段时间是留给"新实例表传播到各数据面"的：SSE 通道通常毫秒级，
	// 但轮询兜底最长要一个 poll_interval。设成 0 等于不等待，只在单机
	// 调试时合理；生产上短于 poll_interval 就会留下一段打到死实例的窗口。
	DrainDelay time.Duration `mapstructure:"drain_delay"`
	// SnapshotParts 是数据面拉取治理快照时声明的分区（最小权限）。为空表示
	// 兼容旧行为拉取全部；网关默认只订阅 route/registry，不接触配置分区。
	SnapshotParts []string `mapstructure:"snapshot_parts"`
}

// GovServiceName 返回数据面在服务目录里的名字。
//
// 显式配置优先；留空时按运行形态给默认值：网关是 tenon-gateway，单体与领域
// 服务都是内核服务 tenon-core。不能固定成 tenon-gateway，否则所有服务实例
// 都会挤进网关的服务分组。
func (c *Config) GovServiceName() string {
	if c != nil {
		if name := strings.TrimSpace(c.Gov.ServiceName); name != "" {
			return name
		}
		if strings.EqualFold(strings.TrimSpace(c.Micro.Mode), "gateway") {
			return "tenon-gateway"
		}
	}
	return "tenon-core"
}

// Registry 服务发现参数。
type Registry struct {
	Type      string        `mapstructure:"type"` // static / dns
	Endpoints []string      `mapstructure:"endpoints"`
	DNSSuffix string        `mapstructure:"dns_suffix"`
	Interval  time.Duration `mapstructure:"interval"`
}

// ProxyRoute 网关转发规则。
type ProxyRoute struct {
	// Host 是可选主机匹配条件，留空匹配任意主机；支持 *.example.com。
	Host    string   `mapstructure:"host"`
	Prefix  string   `mapstructure:"prefix"`
	Service string   `mapstructure:"service"`
	Targets []string `mapstructure:"targets"`
	Strip   bool     `mapstructure:"strip_prefix"`
}

// Breaker 熔断参数。
type Breaker struct {
	Enabled   bool `mapstructure:"enabled"`
	MaxFailed int  `mapstructure:"max_failed"`
	Interval  int  `mapstructure:"interval"`
	Timeout   int  `mapstructure:"timeout"`
}
