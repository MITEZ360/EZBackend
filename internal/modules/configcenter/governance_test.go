package configcenter

import (
	"context"
	"testing"

	platformconfig "github.com/MITEZ360/tenon/internal/platform/config"
)

// TestGovernanceOverridesRuntimeConfig 配置中心下发的运行参数覆盖本机覆盖值；
// 下发项被删除后回落到本机覆盖值，非法值与白名单外的业务键被忽略。
func TestGovernanceOverridesRuntimeConfig(t *testing.T) {
	s, _ := newRuntimeService(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = platformconfig.Load("") })

	// 先在本机保存一个覆盖值。
	if _, err := s.Save(ctx, []Update{{Key: "security.password_min_len", Value: "10"}}, "tester"); err != nil {
		t.Fatalf("保存本机覆盖失败: %v", err)
	}
	if got := platformconfig.Get().Security.PasswordMinLen; got != 10 {
		t.Fatalf("本机覆盖应生效，实际 %d", got)
	}

	// 治理面下发：合法项生效；非法值、未知业务键、空值都忽略。
	n, err := s.ApplyGovernance(ctx, map[string]string{
		"security.password_min_len": "12",
		"rate_limit.enabled":        "false",
		"unknown.business.key":      "ignored",
		"security.captcha_enabled":  "maybe",
		"app.name":                  "",
	})
	if err != nil {
		t.Fatalf("应用下发覆盖失败: %v", err)
	}
	if n != 2 {
		t.Fatalf("应只应用 2 项合法白名单配置，实际 %d", n)
	}
	cfg := platformconfig.Get()
	if cfg.Security.PasswordMinLen != 12 || cfg.RateLimit.Enabled {
		t.Fatalf("配置中心覆盖未生效: minLen=%d rateLimit=%v", cfg.Security.PasswordMinLen, cfg.RateLimit.Enabled)
	}

	// 页面来源应显示为配置中心下发。
	groups, _, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var source, value string
	for _, g := range groups {
		for _, it := range g.Items {
			if it.Key == "security.password_min_len" {
				source, value = it.Source, it.Value
			}
		}
	}
	if source != "governance" || value != "12" {
		t.Fatalf("列表来源应为 governance/12，实际 %q/%q", source, value)
	}

	// 下发项被删除：回落到本机覆盖值，而不是停在 12 或退回默认值。
	if _, err := s.ApplyGovernance(ctx, map[string]string{}); err != nil {
		t.Fatalf("清空下发覆盖失败: %v", err)
	}
	if got := platformconfig.Get().Security.PasswordMinLen; got != 10 {
		t.Fatalf("清空下发覆盖后应回落本机覆盖 10，实际 %d", got)
	}
	if got := platformconfig.Get().RateLimit.Enabled; !got {
		t.Fatal("清空下发覆盖后 rate_limit.enabled 应回落默认 true")
	}

	// 配置中心仍在生效时保存本机值：本机落库，但运行时仍以配置中心为准。
	if _, err := s.ApplyGovernance(ctx, map[string]string{"security.password_min_len": "14"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, []Update{{Key: "security.password_min_len", Value: "11"}}, "tester"); err != nil {
		t.Fatalf("保存本机覆盖失败: %v", err)
	}
	if got := platformconfig.Get().Security.PasswordMinLen; got != 14 {
		t.Fatalf("配置中心覆盖存在时运行值应为 14，实际 %d", got)
	}
	if _, err := s.ApplyGovernance(ctx, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if got := platformconfig.Get().Security.PasswordMinLen; got != 11 {
		t.Fatalf("删除下发后应回落到新保存的本机值 11，实际 %d", got)
	}
}
