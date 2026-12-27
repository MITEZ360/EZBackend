package configcenter

import (
	"fmt"
	"sort"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// Item 是运行参数项，定义在 modulekit：configcenter 的内置清单与各模块的
// 声明共用同一份结构，页面、校验与热更新都只认这一份。
type Item = modulekit.ConfigItem

// Choice 是 list 类型配置项的候选项。
type Choice = modulekit.Choice

// available 判断配置项是否属于当前发行版。
//
// 判据是模块是否已注册：未编入发行版的模块不会注册，它的配置项自然消失。
// 运行期被 modules.enabled 关掉的模块仍会展示——它还在二进制里，下次重启
// 打开就能生效。
func available(it Item) bool {
	if it.Module == "" {
		return true
	}
	_, ok := modulekit.Find(it.Module)
	return ok
}

// KeyModules 是模块开关的配置键。
const KeyModules = "modules.enabled"

// moduleChoices 用当前注册表生成模块候选项。
//
// 不能写成包级变量：模块清单由各模块的 init() 注册，本包与其它模块的
// 初始化顺序没有保证，静态求值可能只拿到一部分模块，管理端就会漏掉选项
// 甚至拒绝合法值。每次读取时生成，代价可以忽略。
func moduleChoices() []Choice {
	specs := modulekit.All()
	out := make([]Choice, 0, len(specs))
	for _, s := range specs {
		out = append(out, Choice{
			Value: s.Name, Label: s.Label, Desc: s.Desc,
			DependsOn: s.DependsOn, Locked: s.AlwaysOn,
		})
	}
	return out
}

func num(v float64) *float64 { return &v }

// coreItems 是框架自身的运行参数，不归属任何业务模块，所有发行版都有。
//
// 这里的清单是"白名单"：只有出现在清单里的键才会被写入覆盖表并合并进
// platform/config。数据库地址、端口、Redis 地址、密钥这类部署拓扑与
// 自举参数不在清单内，避免管理端把服务改到无法启动。
//
// 业务模块的运行参数由模块在 modulekit.Spec.Configs 里自带声明，经
// allItems 合并进来；不要往这里追加模块专属项。
var coreItems = []Item{
	// ---- 基础 ----
	{Key: "app.name", Group: "basic", Name: "服务名称", Type: "string",
		Desc:    "用于日志 service.name、网关调用方标识、两步验证发行者与监控展示；管理端页面标题与品牌名请在参数配置的 site.name 修改；改后已绑定的验证器需要重新绑定",
		Default: "", Restart: true},
	{Key: "app.icon", Group: "basic", Name: "系统图标", Type: "string",
		Desc:    "控制台侧栏、登录页与浏览器标签页（favicon）使用的图标地址，支持直接上传图片或填写 URL；留空使用名称首字与默认图标",
		Default: "", Hot: true},
	{Key: "i18n.default_locale", Group: "basic", Name: "默认语言", Type: "string",
		Desc:    "客户端未声明语言时的兜底；改动在重启后对全局中间件生效",
		Default: "zh-CN", Options: []string{"zh-CN", "en-US"}, Restart: true},
	{Key: "app.timezone", Group: "basic", Name: "服务时区", Type: "string",
		Desc:    "影响定时任务、日志轮转与备份命名；重启后生效",
		Default: "Asia/Shanghai", Restart: true},

	// ---- 安全 ----
	{Key: "security.captcha_enabled", Group: "security", Name: "登录图形验证码", Type: "bool",
		Desc: "开启后登录必须提交验证码，可显著降低撞库成功率", Default: "false", Hot: true},
	{Key: "security.self_register_enabled", Group: "security", Name: "开放通用自助注册", Type: "bool",
		Desc:    "开启后 /api/v1/auth/signup 接受账号密码注册，新账号自动关联普通用户角色 r_user；不依赖短信/邮箱验证码",
		Default: "false", Hot: true},
	{Key: "security.max_login_fail", Group: "security", Name: "最大登录失败次数", Type: "int",
		Desc: "达到阈值后锁定账号，0 表示不锁定", Default: "5", Hot: true, Min: num(0), Max: num(100)},
	{Key: "security.lock_duration", Group: "security", Name: "账号锁定时长", Type: "duration",
		Desc: "例如 15m、1h；登录失败达到阈值后的冷却时间", Default: "15m", Hot: true},
	{Key: "security.password_min_len", Group: "security", Name: "密码最小长度", Type: "int",
		Desc: "新密码与改密校验使用", Default: "8", Hot: true, Min: num(6), Max: num(64)},
	{Key: "security.password_strength", Group: "security", Name: "密码强度", Type: "int",
		Desc: "1 仅长度，2 字母+数字，3 大小写+数字+符号", Default: "2", Hot: true,
		Options: []string{"1", "2", "3"}, Min: num(1), Max: num(3)},
	{Key: "security.session_single", Group: "security", Name: "单点登录", Type: "bool",
		Desc: "同一账号仅保留最新会话，其他设备会被踢下线", Default: "false", Hot: true},

	// ---- 限流 ----
	{Key: "rate_limit.enabled", Group: "ratelimit", Name: "启用接口限流", Type: "bool",
		Desc: "关闭后所有接口不再限流，仅建议排障时临时关闭", Default: "true", Hot: true},
	{Key: "rate_limit.rps", Group: "ratelimit", Name: "每秒请求数", Type: "float",
		Desc: "单实例或 Redis 共享令牌桶的补充速率", Default: "200", Hot: true, Min: num(1), Max: num(100000)},
	{Key: "rate_limit.burst", Group: "ratelimit", Name: "突发容量", Type: "int",
		Desc: "允许的瞬时突发请求数，建议为 rps 的 2 倍", Default: "400", Hot: true, Min: num(1)},
	{Key: "rate_limit.by_user", Group: "ratelimit", Name: "按用户限流", Type: "bool",
		Desc: "关闭后登录态接口也按 IP 限流", Default: "true", Hot: true},

	// ---- 日志 ----
	{Key: "log.level", Group: "log", Name: "日志级别", Type: "string",
		Desc:    "debug 会输出 SQL 与请求细节，生产环境建议 info 及以上",
		Default: "info", Hot: true, Options: []string{"debug", "info", "warn", "error"}},
	{Key: "log.redact", Group: "log", Name: "敏感字段脱敏", Type: "bool",
		Desc:    "口令、令牌、手机号等按字段名掩码，SQL 常量归一化为 ?；关闭会让明文进入日志系统",
		Default: "true", Restart: true},
	{Key: "log.sampling_initial", Group: "log", Name: "日志采样首秒条数", Type: "int",
		Desc:    "每秒每类日志全量输出的条数，0 表示关闭采样；Error 及以上始终全量",
		Default: "100", Restart: true, Min: num(0)},
	{Key: "log.sampling_thereafter", Group: "log", Name: "日志采样间隔", Type: "int",
		Desc:    "超出首秒条数后每 N 条保留 1 条，1 表示不采样",
		Default: "100", Restart: true, Min: num(1)},

	// ---- 审计 ----
	{Key: "audit.drop_policy", Group: "log", Name: "审计队列满载策略", Type: "string",
		Desc:    "drop：队列满立即丢弃并计入 tenon_audit_dropped_total；block：最多等待 200ms 背压，适合强合规场景",
		Default: "drop", Hot: true, Options: []string{"drop", "block"}},

	// ---- 存储 ----
	{Key: "storage.max_size", Group: "storage", Name: "单文件大小上限", Type: "int",
		Desc: "单位字节，例如 20971520 表示 20MB", Default: "20971520", Hot: true, Min: num(1024)},
	{Key: "storage.allow_ext", Group: "storage", Name: "允许的扩展名", Type: "list",
		Desc: "逗号分隔且不带点；留空表示不限制扩展名", Default: "", Hot: true},
	{Key: "storage.type", Group: "storage", Name: "存储类型", Type: "string",
		Desc: "auto 按 S3 / Cloudflare R2 配置自动选择；切换后需要重启", Default: "auto",
		Options: []string{"auto", "local", "s3", "r2"}, Restart: true},
	{Key: "storage.local_dir", Group: "storage", Name: "本地存储目录", Type: "string",
		Desc: "type=local 时的落盘路径，重启后生效", Default: "data/uploads", Restart: true},
	{Key: "storage.base_url", Group: "storage", Name: "访问前缀", Type: "string",
		Desc: "本地文件的公开访问前缀，默认 /uploads", Default: "/uploads", Restart: true},

	// ---- 令牌 ----
	{Key: "jwt.access_ttl", Group: "jwt", Name: "访问令牌有效期", Type: "duration",
		Desc: "例如 2h；仅影响新签发的令牌", Default: "2h", Hot: true},
	{Key: "jwt.refresh_ttl", Group: "jwt", Name: "刷新令牌有效期", Type: "duration",
		Desc: "例如 168h；仅影响新签发的令牌", Default: "168h", Hot: true},

	// ---- 邮件 ----
	{Key: "mail.provider", Group: "mail", Name: "邮件发送方式", Type: "string",
		Desc: "smtp 通过 SMTP 发信（需填主机）；mock 只把邮件内容写进日志，用于本地联调", Default: "smtp",
		Restart: true, Options: []string{"smtp", "mock"}},
	{Key: "mail.host", Group: "mail", Name: "SMTP 主机", Type: "string",
		Desc: "留空则完全关闭邮件发送；修改后需要重启", Default: "", Restart: true},
	{Key: "mail.port", Group: "mail", Name: "SMTP 端口", Type: "int",
		Desc: "常见为 587（STARTTLS）或 465（SSL）", Default: "587", Restart: true, Min: num(1), Max: num(65535)},
	{Key: "mail.username", Group: "mail", Name: "SMTP 账号", Type: "string",
		Desc: "发信账号，通常与发件地址同域", Default: "", Restart: true},
	{Key: "mail.password", Group: "mail", Name: "SMTP 密码", Type: "secret",
		Desc: "授权码或 SMTP 密码，加密存储；提交 ****** 表示不修改", Default: "", Restart: true, Secret: true},
	{Key: "mail.from", Group: "mail", Name: "发件地址", Type: "string",
		Desc: "收件人看到的 From 地址", Default: "noreply@localhost", Restart: true},
	{Key: "mail.tls", Group: "mail", Name: "启用 TLS", Type: "bool",
		Desc: "587 端口通常需要开启 STARTTLS", Default: "true", Restart: true},

	// ---- 业务模块 ----
	// 模块开关决定装配范围（路由、建表、菜单、定时任务），只能在启动时生效，
	// 因此标为需重启。清单来自 modulekit，与 bootstrap 解析用的是同一份数据。
	{Key: KeyModules, Group: "modules", Name: "启用的模块", Type: "list",
		Desc:    "白名单：只启用勾选的模块，其依赖会自动补齐；标记为常驻的基础模块不可取消。改动需重启才生效，重启后未勾选的模块不注册路由、不建表、不挂任务",
		Default: "", Restart: true},
}

// coreGroups 是内置运行参数分组的顺序与标题，与 coreItems 配套。
var coreGroups = []modulekit.ConfigGroup{
	{Name: "basic", Label: "基础信息", Desc: "服务标识与默认语言", Order: 10},
	{Name: "security", Label: "登录与安全", Desc: "验证码、锁定策略与密码强度", Order: 20},
	{Name: "ratelimit", Label: "接口限流", Desc: "防止突发流量与暴力破解", Order: 30},
	{Name: "log", Label: "日志", Desc: "运行日志级别", Order: 40},
	{Name: "storage", Label: "文件存储", Desc: "上传限制与存储后端", Order: 50},
	{Name: "jwt", Label: "令牌", Desc: "访问令牌与刷新令牌有效期", Order: 60},
	{Name: "mail", Label: "邮件通知", Desc: "SMTP 发信参数", Order: 70},
	{Name: "modules", Label: "业务模块", Desc: "按需启用业务能力；关闭的模块不注册路由、不建表、不挂定时任务", Order: 900},
}

// allItems 返回内置项与当前发行版内所有模块声明项的全集。
//
// 每次调用重新合并：模块在 init() 注册，本包与模块的初始化顺序没有保证，
// 包级变量求值可能只看到一部分模块；管理端请求频率低，合并成本可忽略。
func allItems() []Item {
	items := make([]Item, 0, len(coreItems)+32)
	items = append(items, coreItems...)
	for _, s := range modulekit.All() {
		items = append(items, s.Configs...)
	}
	return items
}

// allGroups 返回内置分组与模块声明分组的合集，按 Order 升序。
func allGroups() []modulekit.ConfigGroup {
	groups := make([]modulekit.ConfigGroup, 0, len(coreGroups)+8)
	groups = append(groups, coreGroups...)
	seen := make(map[string]bool, len(coreGroups))
	for _, g := range coreGroups {
		seen[g.Name] = true
	}
	for _, s := range modulekit.All() {
		for _, g := range s.ConfigGroups {
			// 重名分组由 validateSchema 在启动时拦下，这里只避免页面出现重复分组。
			if seen[g.Name] {
				continue
			}
			seen[g.Name] = true
			groups = append(groups, g)
		}
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Order < groups[j].Order })
	return groups
}

// itemIndex 按 key 建索引，保存时用于白名单校验。
func itemIndex() map[string]Item {
	items := allItems()
	m := make(map[string]Item, len(items))
	for _, it := range items {
		m[it.Key] = it
	}
	return m
}

// itemsOf 返回某个分组在当前发行版下实际可见的配置项。
//
// 归属模块没编进发行版时，这些配置项连分组标题一起消失；整组为空的分组
// 由 List 跳过。保存校验仍以 itemIndex 为准，管理员手里的旧页面不会写坏数据。
func itemsOf(group string) []Item {
	out := make([]Item, 0, 4)
	for _, it := range allItems() {
		if it.Group == group && available(it) {
			out = append(out, it)
		}
	}
	return out
}

// validateSchema 校验合并后的配置清单：键唯一、分组已声明、类型非空。
//
// 模块声明的配置项在启动装配阶段由本函数把关，声明漂移直接阻断启动，
// 而不是等到管理员在页面上点击保存才发现。
func validateSchema() error {
	return validateSchemaOf(coreGroups, modulekit.All(), allItems())
}

// validateSchemaOf 是 validateSchema 的纯函数内核，拆出来让测试可以直接喂
// 坏声明，不必往全局注册表塞污染其它用例的模块。
func validateSchemaOf(core []modulekit.ConfigGroup, specs []modulekit.Spec, items []Item) error {
	groupOwner := make(map[string]string, len(core))
	for _, g := range core {
		if g.Name == "" {
			return fmt.Errorf("内置运行参数分组缺少名称")
		}
		groupOwner[g.Name] = "内置"
	}
	for _, s := range specs {
		for _, g := range s.ConfigGroups {
			if g.Name == "" {
				return fmt.Errorf("模块 %s 声明了空名称的运行参数分组", s.Name)
			}
			if prev, ok := groupOwner[g.Name]; ok {
				return fmt.Errorf("运行参数分组 %s 重复声明：%s 与 %s", g.Name, prev, s.Name)
			}
			groupOwner[g.Name] = s.Name
		}
	}
	owners := make(map[string]string, len(items))
	for _, it := range items {
		owner := it.Module
		if owner == "" {
			owner = "内置"
		}
		if it.Key == "" {
			return fmt.Errorf("%s 声明了空键的运行参数", owner)
		}
		if it.Type == "" {
			return fmt.Errorf("运行参数 %s 缺少类型", it.Key)
		}
		if prev, ok := owners[it.Key]; ok {
			return fmt.Errorf("运行参数 %s 重复声明：%s 与 %s", it.Key, prev, owner)
		}
		owners[it.Key] = owner
		if _, ok := groupOwner[it.Group]; !ok {
			return fmt.Errorf("运行参数 %s 引用了未声明的分组 %q", it.Key, it.Group)
		}
	}
	return nil
}

// DeployItem 是只读的部署参数，仅用于在页面上说明"这些项需要改配置文件"。
type DeployItem struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Value string `json:"value"`
	Desc  string `json:"description"`
}
