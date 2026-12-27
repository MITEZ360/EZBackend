package config

import (
	"sync"
	"testing"
)

func TestApplyGetConcurrent(t *testing.T) {
	if _, err := Load(""); err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	t.Cleanup(func() { _, _ = Load("") })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				cfg := Get()
				if cfg == nil {
					t.Error("Get 返回 nil")
					return
				}
				_ = cfg.App.Name
				_ = cfg.CORS.AllowOrigins
				_ = cfg.JWT.Secret
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 50; j++ {
			if _, err := Apply(map[string]any{"log.level": "info"}); err != nil {
				t.Errorf("Apply 失败: %v", err)
				return
			}
		}
	}()
	wg.Wait()
}

func TestTrustedProxiesAndSnapshotPartsFromEnv(t *testing.T) {
	t.Setenv("TENON_SERVER_TRUSTED_PROXIES", "10.0.0.0/8,172.16.0.0/12")
	t.Setenv("TENON_GOV_SNAPSHOT_PARTS", "route,registry")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if len(cfg.Server.TrustedProxies) != 2 || cfg.Server.TrustedProxies[0] != "10.0.0.0/8" {
		t.Fatalf("trusted_proxies 环境变量未生效: %v", cfg.Server.TrustedProxies)
	}
	if len(cfg.Gov.SnapshotParts) != 2 || cfg.Gov.SnapshotParts[1] != "registry" {
		t.Fatalf("gov.snapshot_parts 环境变量未生效: %v", cfg.Gov.SnapshotParts)
	}
	if err := (&Config{App: App{Env: "prod"}, Server: Server{Port: 9000},
		JWT: JWT{Secret: "a-very-long-and-random-production-secret-value"}}).Validate(); err == nil {
		t.Fatal("生产环境缺少内部令牌应校验失败")
	}
}
