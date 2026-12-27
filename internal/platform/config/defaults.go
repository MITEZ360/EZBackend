// Package config 基于 Viper 提供分层配置：默认值 -> 配置文件 -> 环境变量 -> 动态覆盖。
// 环境变量约定：TENON_SERVER_PORT 对应 server.port（点号替换为下划线）。
package config

import (
	"time"

	"github.com/spf13/viper"

	"github.com/MITEZ360/tenon/pkg/version"
)

func setDefaults(v *viper.Viper) {
	v.SetDefault("app.name", "Tenon 企业服务端框架")
	v.SetDefault("app.icon", "")
	v.SetDefault("app.env", "dev")
	// 默认跟随构建注入的版本（-X pkg/version.Version），避免「构建 1.1.0 但服务目录
	// 里实例自报 1.0.0」的不一致——灰度分流正是按这个字段匹配版本的。
	v.SetDefault("app.version", version.Version)
	v.SetDefault("app.timezone", "Asia/Shanghai")
	v.SetDefault("i18n.default_locale", "zh-CN")

	v.SetDefault("server.host", "0.0.0.0")
	v.SetDefault("server.port", 9000)
	v.SetDefault("server.mode", "release")
	v.SetDefault("server.read_timeout", "30s")
	v.SetDefault("server.write_timeout", "60s")
	v.SetDefault("server.idle_timeout", "120s")
	v.SetDefault("server.shutdown_timeout", "15s")
	v.SetDefault("server.max_body_size", 32<<20)
	v.SetDefault("server.web_dir", "web")
	v.SetDefault("server.trust_proxy", false)

	v.SetDefault("log.level", "info")
	v.SetDefault("log.format", "json")
	v.SetDefault("log.dir", "logs")
	v.SetDefault("log.filename", "tenon.log")
	v.SetDefault("log.max_size_mb", 64)
	v.SetDefault("log.max_age_days", 14)
	v.SetDefault("log.max_backups", 30)
	v.SetDefault("log.compress", true)
	v.SetDefault("log.console", true)
	v.SetDefault("log.caller", true)
	v.SetDefault("log.redact", true)
	v.SetDefault("log.sampling_initial", 100)
	v.SetDefault("log.sampling_thereafter", 100)

	// driver 留空表示按 dsn 自动推断，单机默认落到 SQLite
	v.SetDefault("db.driver", "")
	v.SetDefault("db.dsn", "data/tenon.db")
	v.SetDefault("db.max_open_conns", 50)
	v.SetDefault("db.max_idle_conns", 10)
	v.SetDefault("db.conn_max_lifetime", "1h")
	v.SetDefault("db.conn_max_idle_time", "10m")
	v.SetDefault("db.slow_threshold", "200ms")
	v.SetDefault("db.log_level", "warn")
	v.SetDefault("db.auto_migrate", true)
	v.SetDefault("db.seed", true)

	// addr 留空表示使用进程内缓存；填写地址即自动启用 Redis
	v.SetDefault("redis.addr", "")
	v.SetDefault("redis.pool_size", 32)
	v.SetDefault("redis.prefix", "tenon")
	v.SetDefault("redis.dial_timeout", "3s")
	v.SetDefault("redis.read_timeout", "3s")
	v.SetDefault("redis.local_size", 100000)

	v.SetDefault("cache.type", "auto")
	v.SetDefault("cache.kv.api_base", "https://api.cloudflare.com/client/v4")
	v.SetDefault("cache.kv.prefix", "tenon")
	v.SetDefault("cache.kv.timeout", "5s")

	v.SetDefault("jwt.issuer", "tenon")
	v.SetDefault("jwt.access_ttl", "2h")
	v.SetDefault("jwt.refresh_ttl", "168h")

	v.SetDefault("security.captcha_enabled", false)
	v.SetDefault("security.self_register_enabled", false)
	v.SetDefault("security.max_login_fail", 5)
	v.SetDefault("security.fail_captcha_after", 3)
	v.SetDefault("security.fail_lock_after", 8)
	v.SetDefault("security.pow_difficulty", 16)
	v.SetDefault("security.pow_enabled", true)
	v.SetDefault("security.lock_duration", "15m")
	v.SetDefault("security.password_min_len", 8)
	v.SetDefault("security.password_strength", 2)
	v.SetDefault("security.session_single", false)

	v.SetDefault("storage.type", "auto")
	v.SetDefault("storage.local_dir", "data/uploads")
	v.SetDefault("storage.base_url", "/uploads")
	v.SetDefault("storage.max_size", 20<<20)
	// S3 默认走 https：没有哪个对象存储会让人用明文传文件，漏配这一项不该
	// 静默降级成 http。
	v.SetDefault("storage.s3.use_ssl", true)
	v.SetDefault("storage.r2.public_url", "")
	v.SetDefault("storage.r2.endpoint", "")

	v.SetDefault("mail.provider", "smtp")
	v.SetDefault("mail.port", 587)
	v.SetDefault("mail.tls", true)
	v.SetDefault("mail.from", "noreply@localhost")

	v.SetDefault("cors.allow_origins", []string{"*"})
	v.SetDefault("cors.allow_methods", []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"})
	v.SetDefault("cors.allow_headers", []string{"Origin", "Content-Type", "Authorization", "X-Requested-With", "X-Trace-Id"})
	v.SetDefault("cors.expose_headers", []string{"X-Trace-Id", "Content-Disposition"})
	v.SetDefault("cors.allow_credentials", false)
	v.SetDefault("cors.max_age", 86400)

	v.SetDefault("rate_limit.enabled", true)
	v.SetDefault("rate_limit.rps", 200)
	v.SetDefault("rate_limit.burst", 400)
	v.SetDefault("rate_limit.by_user", true)
	v.SetDefault("rate_limit.auth_rps", 10)
	// burst 从 20 提到 100：NAT 出口的整点集体登录是瞬时突发，
	// 令牌桶的 burst 决定突发容忍，rps 决定长期速率——只该放宽前者。
	v.SetDefault("rate_limit.auth_burst", 100)
	v.SetDefault("rate_limit.ip_rps", 100)
	v.SetDefault("rate_limit.ip_burst", 200)
	v.SetDefault("rate_limit.device_rps", 10)
	v.SetDefault("rate_limit.device_burst", 20)

	v.SetDefault("metrics.enabled", true)
	v.SetDefault("metrics.path", "/metrics")

	v.SetDefault("micro.mode", "mono")
	v.SetDefault("micro.timeout", "5s")
	v.SetDefault("micro.retries", 2)
	v.SetDefault("micro.breaker.enabled", true)
	v.SetDefault("micro.breaker.max_failed", 10)
	v.SetDefault("micro.breaker.interval", 30)
	v.SetDefault("micro.breaker.timeout", 15)
	v.SetDefault("micro.registry.type", "static")
	v.SetDefault("micro.registry.interval", "30s")

	v.SetDefault("runtime.stateless", "auto")
	v.SetDefault("runtime.instances", 1)

	v.SetDefault("news.retention_days", 7)
	v.SetDefault("news.premium", false)
	v.SetDefault("news.free_window_days", 0)

	v.SetDefault("migration.mode", "versioned")
	v.SetDefault("migration.table_name", "tenon_schema_migrations")

	v.SetDefault("backup.enabled", true)
	v.SetDefault("backup.dir", "data/backups")
	v.SetDefault("backup.retain", 7)
	// GFS 四档默认全开：小时/天/周/月各留一份，比"只留最近 N 份"更能扛住
	// 「连续改坏一天数据」这种情况。四档全为 0 时才退回 retain 兜底。
	v.SetDefault("backup.retain_hourly", 24)
	v.SetDefault("backup.retain_daily", 14)
	v.SetDefault("backup.retain_weekly", 8)
	v.SetDefault("backup.retain_monthly", 12)
	v.SetDefault("backup.compress", true)
	v.SetDefault("backup.mysql_dump", "mysqldump")
	v.SetDefault("backup.mysql_restore", "mysql")
	v.SetDefault("backup.pg_dump", "pg_dump")
	v.SetDefault("backup.pg_restore", "psql")
	v.SetDefault("backup.allow_restore", false)

	v.SetDefault("oauth.enabled", false)
	v.SetDefault("oauth.frontend_path", "/oauth/callback")
	v.SetDefault("oauth.state_ttl", "10m")

	// docs.enabled 不设默认值：保持 nil 三态，由环境（dev/prod）自动判断
	v.SetDefault("docs.path", "/docs")

	v.SetDefault("cluster.enabled", true)
	v.SetDefault("audit.drop_policy", "drop")
	v.SetDefault("gov.enabled", true)
	v.SetDefault("gov.poll_interval", 5*time.Second)
	v.SetDefault("gov.snapshot_file", "data/gov-snapshot.json")
	// 不设固定默认名：网关形态默认 tenon-gateway，其它形态默认 tenon-core，
	// 由 bootstrap 按 micro.mode 推导（服务实例不该全叫 tenon-gateway）。
	v.SetDefault("gov.service_name", "")
	v.SetDefault("gov.self_service", "tenon-core")
	v.SetDefault("gov.announce", true)
	v.SetDefault("gov.drain_delay", 5*time.Second)
	v.SetDefault("cluster.heartbeat", "15s")
	v.SetDefault("cluster.offline_after", "45s")

	// 下面这些键"空"本身有意义（未配置 ≠ 配置为空串），但必须登记默认值：
	// viper 的 Unmarshal 只认识「已登记的键」，仅 BindEnv 不够——环境变量在
	// Get 上能读到，进不了结构体。（jwt.secret 尤其要紧：容器里全靠
	// TENON_JWT_SECRET 注入，不登记就静默用默认值，prod 直接拒绝启动。）
	v.SetDefault("jwt.secret", DefaultJWTSecret)
	v.SetDefault("security.internal_token", "")
	v.SetDefault("security.data_encrypt_key", "")
	v.SetDefault("server.tls_cert", "")
	v.SetDefault("server.tls_key", "")
	v.SetDefault("micro.registry.dns_suffix", "")
	v.SetDefault("gov.control_url", "")

	// 可选模块默认值：注册/短信登录/支付全部关闭，升级不会意外开放入口。
	v.SetDefault("cn.register_enabled", false)
	v.SetDefault("cn.email_register_enabled", false)
	v.SetDefault("cn.sms_login_enabled", false)
	v.SetDefault("cn.code_ttl", "5m")
	v.SetDefault("cn.code_length", 6)
	v.SetDefault("cn.daily_send_limit", 10)
	v.SetDefault("sms.provider", "mock")
	v.SetDefault("sms.region", "cn-hangzhou")
	v.SetDefault("payment.enabled", false)
	v.SetDefault("payment.wechat.sign_type", "MD5")
}
