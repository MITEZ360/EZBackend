package config

import (
	"strings"
	"testing"
)

func TestCloudflareCacheAndR2EnvBinding(t *testing.T) {
	t.Setenv("TENON_CACHE_KV_ACCOUNT_ID", "acct-123")
	t.Setenv("TENON_CACHE_KV_NAMESPACE_ID", "ns-456")
	t.Setenv("TENON_CACHE_KV_API_TOKEN", "secret-token")
	t.Setenv("TENON_CACHE_KV_PREFIX", "prod")
	t.Setenv("TENON_CACHE_KV_TIMEOUT", "8s")
	t.Setenv("TENON_STORAGE_R2_ACCOUNT_ID", "acct-123")
	t.Setenv("TENON_STORAGE_R2_BUCKET", "tenon-files")
	t.Setenv("TENON_STORAGE_R2_ACCESS_KEY", "ak")
	t.Setenv("TENON_STORAGE_R2_SECRET_KEY", "sk")
	t.Setenv("TENON_STORAGE_R2_PUBLIC_URL", "https://files.example.com")
	// 清掉可能影响自动选择的 Redis 配置。
	t.Setenv("TENON_REDIS_ADDR", "")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.CacheKindHint() != "cloudflare_kv" {
		t.Fatalf("应自动识别 Cloudflare KV，实际 %s", cfg.CacheKindHint())
	}
	if cfg.Cache.KV.AccountID != "acct-123" || cfg.Cache.KV.NamespaceID != "ns-456" ||
		cfg.Cache.KV.APIToken != "secret-token" || cfg.Cache.KV.Prefix != "prod" || cfg.Cache.KV.Timeout.String() != "8s" {
		t.Fatalf("Cloudflare KV 配置解析错误: %+v", cfg.Cache.KV)
	}
	if cfg.Storage.Kind() != "r2" {
		t.Fatalf("应自动识别 R2，实际 %s", cfg.Storage.Kind())
	}
	if cfg.Storage.R2.Bucket != "tenon-files" || cfg.Storage.R2.AccessKey != "ak" ||
		cfg.Storage.R2.SecretKey != "sk" || cfg.Storage.R2.PublicURL != "https://files.example.com" {
		t.Fatalf("R2 配置解析错误: %+v", cfg.Storage.R2)
	}
}

func TestCacheAndStorageValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"缓存类型非法", "cache:\n  type: memcached\n", "不支持的缓存类型"},
		{"KV 必填项缺失", "cache:\n  type: cloudflare_kv\n", "cache.kv"},
		{"KV 配置不完整", "cache:\n  kv:\n    account_id: acct\n", "配置不完整"},
		{"Redis 与 KV 同时配置未显式选择", "redis:\n  addr: 127.0.0.1:6379\ncache:\n  kv:\n    account_id: acct\n    namespace_id: ns\n    api_token: tok\n", "明确选择"},
		{"存储类型非法", "storage:\n  type: gcs\n", "不支持的存储类型"},
	}
	for _, tc := range cases {
		_, err := Load(writeConfig(t, tc.body))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s 应报错包含 %q，实际: %v", tc.name, tc.want, err)
		}
	}

	// 显式指定 cache.type=redis 时，即使同时配了 KV 也合法。
	cfg, err := Load(writeConfig(t, "cache:\n  type: redis\n  kv:\n    account_id: acct\n    namespace_id: ns\n    api_token: tok\nredis:\n  addr: 127.0.0.1:6379\n"))
	if err != nil {
		t.Fatalf("显式选择 Redis 不应报错: %v", err)
	}
	if cfg.CacheKindHint() != "redis" {
		t.Fatalf("显式 Redis 提示错误: %s", cfg.CacheKindHint())
	}
	// 显式 local 覆盖 Redis 配置。
	cfg, err = Load(writeConfig(t, "cache:\n  type: local\nredis:\n  addr: 127.0.0.1:6379\n"))
	if err != nil || cfg.CacheKindHint() != "local" {
		t.Fatalf("显式 local 失败: %v kind=%s", err, cfg.CacheKindHint())
	}
	// 存储类型显式 r2 通过校验。
	if _, err := Load(writeConfig(t, "storage:\n  type: r2\n")); err != nil {
		t.Fatalf("storage.type=r2 应通过校验: %v", err)
	}
}
