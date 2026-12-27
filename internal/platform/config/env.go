// Package config 基于 Viper 提供分层配置：默认值 -> 配置文件 -> 环境变量 -> 动态覆盖。
// 环境变量约定：TENON_SERVER_PORT 对应 server.port（点号替换为下划线）。
package config

import (
	"os"
	"strings"
	"time"
)

const DefaultJWTSecret = "tenon-dev-secret-please-change-in-production"

// applyEnvFallbacks 处理未绑定到结构体字段的关键环境变量（如密钥）。
func applyEnvFallbacks(c *Config) {
	if c.JWT.Secret == "" {
		c.JWT.Secret = DefaultJWTSecret
	}
	if c.Security.DataEncryptKey == "" {
		c.Security.DataEncryptKey = c.JWT.Secret
	}
	if c.Security.InternalToken == "" && !strings.EqualFold(strings.TrimSpace(c.App.Env), "prod") {
		// 仅开发/测试环境提供占位默认值；生产环境为空或不安全默认值都会被
		// Validate 拒绝，避免仓库里的常量直接成为线上内部接口凭据。
		c.Security.InternalToken = "tenon-internal-token"
	}
	if c.Backup.Retain <= 0 {
		c.Backup.Retain = 7
	}
	if c.Backup.MySQLDump == "" {
		c.Backup.MySQLDump = "mysqldump"
	}
	if c.Backup.MySQLRestore == "" {
		c.Backup.MySQLRestore = "mysql"
	}
	if c.Backup.PGDump == "" {
		c.Backup.PGDump = "pg_dump"
	}
	if c.Backup.PGRestore == "" {
		c.Backup.PGRestore = "psql"
	}
	if c.OAuth.StateTTL <= 0 {
		c.OAuth.StateTTL = 10 * time.Minute
	}
	if c.OAuth.FrontendPath == "" {
		c.OAuth.FrontendPath = "/oauth/callback"
	}
}

// applyOAuthEnvOverrides 允许用环境变量注入各 provider 的凭据，避免密钥落盘。
// 约定：TENON_OAUTH_GITHUB_CLIENT_ID / TENON_OAUTH_GITHUB_CLIENT_SECRET，
// 名称中的非字母数字统一转为下划线。仅配置了一个 provider 时也可用
// TENON_OAUTH_CLIENT_ID / TENON_OAUTH_CLIENT_SECRET 简写。
func applyOAuthEnvOverrides(c *Config) {
	if len(c.OAuth.Providers) == 0 {
		return
	}
	envKey := func(s string) string {
		var b strings.Builder
		upper := strings.ToUpper(s)
		for _, r := range upper {
			if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else {
				b.WriteRune('_')
			}
		}
		return b.String()
	}
	for i := range c.OAuth.Providers {
		p := &c.OAuth.Providers[i]
		prefix := "TENON_OAUTH_" + envKey(p.Name) + "_"
		id, secret := os.Getenv(prefix+"CLIENT_ID"), os.Getenv(prefix+"CLIENT_SECRET")
		if len(c.OAuth.Providers) == 1 {
			if v := os.Getenv("TENON_OAUTH_CLIENT_ID"); v != "" {
				id = v
			}
			if v := os.Getenv("TENON_OAUTH_CLIENT_SECRET"); v != "" {
				secret = v
			}
		}
		if id != "" {
			p.ClientID = id
		}
		if secret != "" {
			p.ClientSecret = secret
		}
	}
}

// Validate 做启动期关键校验，避免带病运行。
