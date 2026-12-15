package configclient

import (
	"encoding/json"
	"testing"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/pkg/gov"
)

// fakeHub 是 SnapshotHub 契约的最小实现，用来把快照推给模块。
type fakeHub struct {
	fn      func(*gov.Snapshot)
	unsubed bool
}

func (f *fakeHub) Subscribe(fn func(*gov.Snapshot)) func() {
	f.fn = fn
	return func() { f.unsubed = true }
}

func part(t *testing.T, ns string, items map[string]gov.ConfigItem) gov.Part {
	t.Helper()
	b, err := json.Marshal(gov.ConfigPayload{Rev: 1, Namespace: ns, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return gov.Part{Rev: 1, Payload: b, Checksum: gov.Checksum(b)}
}

func partEnv(t *testing.T, ns, env string, items map[string]gov.ConfigItem) gov.Part {
	t.Helper()
	b, err := json.Marshal(gov.ConfigPayload{Rev: 1, Namespace: ns, Env: env, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return gov.Part{Rev: 1, Payload: b, Checksum: gov.Checksum(b)}
}

func newCtx(t *testing.T, cfg *config.Config, hub modulekit.SnapshotHub) *modulekit.Context {
	t.Helper()
	ctx := modulekit.NewContext(modulekit.Context{Config: cfg, Log: zap.NewNop()})
	ctx.SetModule("platform")
	if hub != nil {
		ctx.Provide(modulekit.TokenGovSnapshots, hub)
	}
	return ctx
}

// TestModuleSubscribesAndServes 接入配置中心：模块把 SDK 注册为 TokenConfigClient，
// 从快照里拿到本服务的配置（含作用域过滤），停机会注销快照订阅。
func TestModuleSubscribesAndServes(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gov.Enabled = true
	cfg.Gov.ControlURL = "http://127.0.0.1:9020"
	cfg.Gov.ServiceName = "tenon-core"
	hub := &fakeHub{}
	ctx := newCtx(t, cfg, hub)
	if err := setup(ctx); err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	svc, ok := ctx.Lookup(modulekit.TokenConfigClient).(modulekit.ConfigClient)
	if !ok || svc == nil {
		t.Fatal("应提供 TokenConfigClient 服务")
	}
	if hub.fn == nil {
		t.Fatal("模块应订阅治理快照")
	}

	hub.fn(&gov.Snapshot{GlobalRev: 1, Parts: map[string]gov.Part{
		gov.PartConfigPrefix + "app": part(t, "app", map[string]gov.ConfigItem{
			"feature.x": {Value: "on"},
			"mine":      {Value: "s", Scope: "service", Service: "tenon-core"},
			"other":     {Value: "o", Scope: "service", Service: "tenon-other"},
		}),
	}})
	if got := svc.Value("app", "feature.x", "off"); got != "on" {
		t.Fatalf("应读到下发配置，实际 %q", got)
	}
	if got := svc.Value("app", "mine", ""); got != "s" {
		t.Fatalf("服务级配置应生效，实际 %q", got)
	}
	if _, found := svc.Get("app", "other"); found {
		t.Fatal("别的服务的配置不应可见")
	}
	ctx.Stop()
	if !hub.unsubed {
		t.Fatal("停掉模块时应注销快照订阅")
	}
}

// TestModuleInertWithoutControlURL 未接入配置中心：不订阅快照，仍提供空实现，
// 调用方用默认值即可，服务不依赖治理面也能运行。
func TestModuleInertWithoutControlURL(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gov.Enabled = true
	hub := &fakeHub{}
	ctx := newCtx(t, cfg, hub)
	if err := setup(ctx); err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	if hub.fn != nil {
		t.Fatal("没有控制面地址时不应订阅快照")
	}
	svc := ctx.Lookup(modulekit.TokenConfigClient).(modulekit.ConfigClient)
	if got := svc.Value("app", "k", "fallback"); got != "fallback" {
		t.Fatalf("独立运行时应回落默认值，实际 %q", got)
	}
}

// TestModuleUsesAppEnv 客户端环境取自部署的 app.env：只叠加本环境的覆盖层，
// 别的环境不生效。
func TestModuleUsesAppEnv(t *testing.T) {
	cfg := &config.Config{}
	cfg.App.Env = "prod"
	cfg.Gov.Enabled = true
	cfg.Gov.ControlURL = "http://127.0.0.1:9020"
	cfg.Gov.ServiceName = "tenon-core"
	hub := &fakeHub{}
	ctx := newCtx(t, cfg, hub)
	if err := setup(ctx); err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	svc := ctx.Lookup(modulekit.TokenConfigClient).(modulekit.ConfigClient)

	hub.fn(&gov.Snapshot{GlobalRev: 1, Parts: map[string]gov.Part{
		gov.ConfigPartKey("app", ""): part(t, "app", map[string]gov.ConfigItem{
			"flag": {Value: "base"},
		}),
		gov.ConfigPartKey("app", "prod"): partEnv(t, "app", "prod", map[string]gov.ConfigItem{
			"flag": {Value: "prod"},
		}),
		gov.ConfigPartKey("app", "dev"): partEnv(t, "app", "dev", map[string]gov.ConfigItem{
			"flag": {Value: "dev"},
		}),
	}})
	if got := svc.Value("app", "flag", ""); got != "prod" {
		t.Fatalf("应生效 app.env=prod 的覆盖层，实际 %q", got)
	}
}
