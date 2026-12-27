// Package config 基于 Viper 提供分层配置：默认值 -> 配置文件 -> 环境变量 -> 动态覆盖。
// 环境变量约定：TENON_SERVER_PORT 对应 server.port（点号替换为下划线）。
package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

func (c *Config) Validate() error {
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port 非法: %d", c.Server.Port)
	}
	switch c.DB.ResolveDriver() {
	case "sqlite", "mysql", "postgres":
	default:
		return fmt.Errorf("不支持的数据库驱动: %s（可选 sqlite / mysql / postgres）", c.DB.Driver)
	}
	switch c.Storage.Kind() {
	case "local", "s3", "r2":
	default:
		return fmt.Errorf("不支持的存储类型: %s（可选 auto / local / s3 / r2）", c.Storage.Type)
	}
	cacheKind := c.Cache.ResolveKind()
	switch cacheKind {
	case "auto":
		if c.Redis.UseRedis() && c.Cache.KV.Configured() {
			return fmt.Errorf("同时配置了 redis 与 cache.kv，请设置 cache.type（redis / cloudflare_kv）明确选择")
		}
		if c.Cache.KV.Any() && !c.Cache.KV.Configured() {
			return fmt.Errorf("cache.kv 配置不完整：需要同时填写 account_id、namespace_id 与 api_token")
		}
	case "local", "redis", "cloudflare_kv":
		if cacheKind == "cloudflare_kv" && !c.Cache.KV.Configured() {
			return fmt.Errorf("cache.type=cloudflare_kv 时必须填写 cache.kv 的 account_id、namespace_id 与 api_token")
		}
	default:
		return fmt.Errorf("不支持的缓存类型: %s（可选 auto / local / redis / cloudflare_kv）", c.Cache.Type)
	}
	if mode := strings.ToLower(strings.TrimSpace(c.Runtime.Stateless)); mode != "" &&
		mode != "auto" && mode != "strict" && mode != "off" {
		return fmt.Errorf("runtime.stateless 非法: %s（可选 auto / strict / off）", c.Runtime.Stateless)
	}
	switch mode := strings.ToLower(strings.TrimSpace(c.Audit.DropPolicy)); mode {
	case "", "drop", "block":
	default:
		return fmt.Errorf("audit.drop_policy 非法: %s（可选 drop / block）", c.Audit.DropPolicy)
	}
	switch mode := strings.ToLower(strings.TrimSpace(c.Migration.Mode)); mode {
	case "", "versioned", "auto", "off", "none", "disabled":
	default:
		return fmt.Errorf("migration.mode 非法: %s（可选 versioned / auto / off）", c.Migration.Mode)
	}
	// 形态写错（gatway / gatewayy）不会报错，只会静默按单体运行：
	// 少了一层网关，路由转发全部落到主服务上，排查时很难想到是拼写问题。
	switch mode := strings.ToLower(strings.TrimSpace(c.Micro.Mode)); mode {
	case "", "mono", "gateway", "service":
	default:
		return fmt.Errorf("micro.mode 非法: %s（可选 mono / gateway / service）", c.Micro.Mode)
	}
	// gin.SetMode 收到未知值会 panic，与其让人看堆栈，不如在这里说清楚。
	switch mode := strings.ToLower(strings.TrimSpace(c.Server.Mode)); mode {
	case "", "debug", "release", "test":
	default:
		return fmt.Errorf("server.mode 非法: %s（可选 debug / release / test）", c.Server.Mode)
	}
	if err := validateLogLevel(c.Log.Level); err != nil {
		return err
	}
	// 时区错会让日志、cron、备份全部偏掉，启动时就该拒绝。
	if tz := strings.TrimSpace(c.App.Timezone); tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			return fmt.Errorf("app.timezone 非法: %s", tz)
		}
	}
	if err := validateGov(c.Gov); err != nil {
		return err
	}
	if c.Backup.Retain <= 0 {
		// 未配置时补默认值，兼容直接构造 Config 的调用方（如单测）
		c.Backup.Retain = 7
	}
	for label, n := range map[string]int{
		"retain_hourly": c.Backup.RetainHourly, "retain_daily": c.Backup.RetainDaily,
		"retain_weekly": c.Backup.RetainWeekly, "retain_monthly": c.Backup.RetainMonthly,
	} {
		if n < 0 {
			return fmt.Errorf("backup.%s 不能为负数", label)
		}
	}
	if seen := map[string]bool{}; len(c.OAuth.Providers) > 0 {
		if c.App.Env == "prod" && strings.TrimSpace(c.OAuth.CallbackBase) == "" {
			return fmt.Errorf("生产环境启用 OAuth 时必须配置 oauth.callback_base，不能由 Host 头推导回调地址")
		}
		for _, p := range c.OAuth.Providers {
			name := strings.ToLower(strings.TrimSpace(p.Name))
			if name == "" {
				return fmt.Errorf("oauth.providers 存在未命名的配置项")
			}
			if seen[name] {
				return fmt.Errorf("oauth.providers 名称重复: %s", name)
			}
			seen[name] = true
			switch strings.ToLower(strings.TrimSpace(p.Protocol)) {
			case "", "standard", "wechat", "qq":
			default:
				return fmt.Errorf("oauth.providers.%s.protocol 非法: %s（可选 standard / wechat / qq）", name, p.Protocol)
			}
			for label, u := range map[string]string{"auth_url": p.AuthURL, "token_url": p.TokenURL, "user_info_url": p.UserInfoURL} {
				if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
					return fmt.Errorf("oauth.providers.%s.%s 必须是 http(s) URL", name, label)
				}
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(c.Mail.Provider)) {
	case "", "smtp", "mock":
	default:
		return fmt.Errorf("mail.provider 非法: %s（可选 smtp / mock）", c.Mail.Provider)
	}
	if c.Mail.Enabled != nil && *c.Mail.Enabled && !c.Mail.Use() {
		return fmt.Errorf("mail.enabled 为 true 但 mail.host 为空（或改用 mail.provider=mock）")
	}
	// 可选模块（cnauth / recharge）参数：未装配模块时这些值不参与启动，
	// 但校验一视同仁，避免配置写错却到运行时才暴露。
	if c.CN.CodeLength <= 0 {
		c.CN.CodeLength = 6
	}
	if c.CN.CodeLength < 4 || c.CN.CodeLength > 8 {
		return fmt.Errorf("cn.code_length 需在 4-8 之间")
	}
	if c.CN.CodeTTL <= 0 {
		c.CN.CodeTTL = 5 * time.Minute
	}
	if c.CN.DailySendLimit <= 0 {
		c.CN.DailySendLimit = 10
	}
	if c.CN.SMSLoginEnabled && !c.SMS.Use() {
		return fmt.Errorf("cn.sms_login_enabled 为 true 但未配置短信网关（sms.provider）")
	}
	if c.CN.EmailRegisterEnabled {
		if !c.Mail.Use() {
			return fmt.Errorf("cn.email_register_enabled 为 true 但邮件服务未配置（mail.host 或 mail.provider=mock）")
		}
		if len(c.CN.EmailDomains) == 0 && len(c.CN.EmailAllowlist) == 0 {
			return fmt.Errorf("cn.email_register_enabled 为 true 但未配置允许注册的邮箱域名（cn.email_domains）或白名单（cn.email_allowlist）")
		}
	}
	switch strings.ToLower(strings.TrimSpace(c.SMS.Provider)) {
	case "", "mock", "aliyun", "tencent":
	default:
		return fmt.Errorf("sms.provider 非法: %s（可选 mock / aliyun / tencent）", c.SMS.Provider)
	}
	if c.Payment.Enabled {
		if c.Payment.Wechat.Enabled {
			w := c.Payment.Wechat
			if w.AppID == "" || w.MchID == "" || w.APIKey == "" {
				return fmt.Errorf("payment.wechat 已启用但 app_id / mch_id / api_key 未配置完整")
			}
			switch strings.ToUpper(w.SignType) {
			case "MD5", "HMAC-SHA256":
			default:
				return fmt.Errorf("payment.wechat.sign_type 非法: %s（可选 MD5 / HMAC-SHA256）", w.SignType)
			}
		}
		if c.Payment.Alipay.Enabled {
			a := c.Payment.Alipay
			if a.AppID == "" || a.PrivateKey == "" || a.PublicKey == "" {
				return fmt.Errorf("payment.alipay 已启用但 app_id / private_key / public_key 未配置完整")
			}
		}
	}
	if c.App.Env == "prod" {
		if len(c.JWT.Secret) < 32 {
			return fmt.Errorf("生产环境 jwt.secret 长度必须不少于 32 位")
		}
		if tok := strings.TrimSpace(c.Security.InternalToken); tok == "" || tok == "tenon-internal-token" {
			return fmt.Errorf("生产环境必须显式配置 security.internal_token（TENON_SECURITY_INTERNAL_TOKEN），不能为空或使用内置占位值")
		}
		// 网关不签发令牌，无需校验密钥强度。
		// 仓库自带配置里的占位串长度足够但不能当密钥，否则任何人都能自签超管令牌。
		if !strings.EqualFold(c.Micro.Mode, "gateway") {
			for _, weak := range []string{
				DefaultJWTSecret,
				"请务必在生产环境替换为至少32位的随机字符串-tenon-default-secret",
				// 曾在 config.min.yaml 里当示例的串：长度够、看起来像密钥，
				// 最容易被原样带上生产。
				"please-change-this-to-a-random-string-of-32-chars",
			} {
				if strings.EqualFold(strings.TrimSpace(c.JWT.Secret), weak) {
					return fmt.Errorf("生产环境必须显式配置 jwt.secret，不能使用内置默认值或仓库占位符")
				}
			}
		}
	}
	if c.JWT.AccessTTL <= 0 {
		c.JWT.AccessTTL = 2 * time.Hour
	}
	if c.JWT.RefreshTTL <= 0 {
		c.JWT.RefreshTTL = 7 * 24 * time.Hour
	}
	if c.Server.ShutdownTimeout <= 0 {
		c.Server.ShutdownTimeout = 15 * time.Second
	}
	if c.Cluster.Heartbeat <= 0 {
		c.Cluster.Heartbeat = 15 * time.Second
	}
	if c.Cluster.OfflineAfter <= c.Cluster.Heartbeat {
		// 离线阈值必须显著大于心跳间隔，否则一次网络抖动就会把节点误判为离线。
		c.Cluster.OfflineAfter = c.Cluster.Heartbeat * 3
	}
	return nil
}

// validateLogLevel 校验日志级别。级别名写错时 logger 会静默沿用 info，
// 生产上就会出现"我明明设了 warn 却还在刷 info"。
func validateLogLevel(level string) error {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "debug", "info", "warn", "warning", "error", "dpanic", "panic", "fatal":
		return nil
	default:
		return fmt.Errorf("log.level 非法: %s（可选 debug / info / warn / error）", level)
	}
}

// validateGov 校验治理面订阅参数。
//
// 这些值错了不会崩，只会让数据面永远连不上控制面、每 5 秒打一条 debug 日志，
// 表现为"路由改了不生效但服务一切正常"——必须挡在启动前。
func validateGov(g Gov) error {
	for _, part := range g.SnapshotParts {
		p := strings.TrimSpace(part)
		switch {
		case p == "route", p == "registry":
		case strings.HasPrefix(p, "config:") && len(strings.TrimPrefix(p, "config:")) > 0:
		default:
			return fmt.Errorf("gov.snapshot_parts 含非法分区: %q（可选 route / registry / config:<namespace>）", part)
		}
	}
	if u := strings.TrimSpace(g.ControlURL); u != "" {
		parsed, err := url.Parse(u)
		if err != nil || parsed.Host == "" ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") {
			return fmt.Errorf("gov.control_url 非法: %s（需为 http(s)://host[:port]）", u)
		}
	}
	switch {
	case g.PollInterval < 0:
		return fmt.Errorf("gov.poll_interval 不能为负数")
	case g.PollInterval > 0 && g.PollInterval < 100*time.Millisecond:
		// 顺带挡住"写成裸数字"的配置：poll_interval: 5 会被解析成 5ns。
		return fmt.Errorf("gov.poll_interval 过小: %v（最小 100ms，写裸数字会被当成纳秒）", g.PollInterval)
	}
	switch {
	case g.DrainDelay < 0:
		return fmt.Errorf("gov.drain_delay 不能为负数")
	case g.DrainDelay > time.Minute:
		// 摘流等待超过一分钟没有意义：那时实例早该被失联回收了，
		// 继续等只会让每次重启都白白多花一分钟。
		return fmt.Errorf("gov.drain_delay 过大: %v（上限 1m）", g.DrainDelay)
	}
	for label, name := range map[string]string{
		"gov.service_name": g.ServiceName,
		"gov.self_service": g.SelfService,
	} {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if len(name) > 64 || !isIdentifier(name) {
			return fmt.Errorf("%s 非法: %s（只能包含字母、数字、中划线、下划线与点，且不超过 64 字符）", label, name)
		}
	}
	return nil
}

// isIdentifier 判断是否为标识符形态：字母或数字开头，其余为字母数字与 . _ -。
func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// IsProd 判断是否生产环境。
func (c *Config) IsProd() bool { return c.App.Env == "prod" }
