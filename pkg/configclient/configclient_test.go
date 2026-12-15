package configclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/pkg/gov"
)

func configPart(t *testing.T, ns string, items map[string]gov.ConfigItem) gov.Part {
	t.Helper()
	b, err := json.Marshal(gov.ConfigPayload{Rev: 1, Namespace: ns, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return gov.Part{Rev: 1, Payload: b, Checksum: gov.Checksum(b)}
}

func snapWith(parts map[string]gov.Part) *gov.Snapshot {
	return &gov.Snapshot{GlobalRev: 1, Parts: parts}
}

// TestApplySnapshotFiltersScope 作用域过滤：global 对所有人生效，service 只对
// 匹配服务生效；未指定命名空间时全部接收，指定后只留白名单里的。
func TestApplySnapshotFiltersScope(t *testing.T) {
	snap := snapWith(map[string]gov.Part{
		gov.PartRegistry: {Rev: 1, Payload: []byte(`{}`)},
		gov.PartConfigPrefix + "app": configPart(t, "app", map[string]gov.ConfigItem{
			"global":    {Value: "g"},
			"legacy":    {Value: "e"}, // 老载荷没有 scope，按 global 处理
			"mine":      {Value: "s", Scope: "service", Service: "tenon-core"},
			"other-svc": {Value: "o", Scope: "service", Service: "tenon-other"},
			"weird":     {Value: "w", Scope: "instance"},
		}),
		gov.PartConfigPrefix + "jobs": configPart(t, "jobs", map[string]gov.ConfigItem{
			"cron": {Value: "0 3 * * *"},
		}),
	})

	cli := New(Config{Service: "tenon-core"})
	cli.ApplySnapshot(snap)

	want := map[string]string{"global": "g", "legacy": "e", "mine": "s"}
	got := cli.Values("app")
	if len(got) != len(want) {
		t.Fatalf("app 命名空间过滤结果不对: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("app[%s] = %q, want %q", k, got[k], v)
		}
	}
	if v := cli.Value("jobs", "cron", ""); v != "0 3 * * *" {
		t.Fatalf("jobs.cron = %q", v)
	}
	if got := cli.Namespaces(); len(got) != 2 || got[0] != "app" || got[1] != "jobs" {
		t.Fatalf("命名空间列表不对: %v", got)
	}

	// 空 Service 只拿 global/老载荷项。
	anon := New(Config{})
	anon.ApplySnapshot(snap)
	if _, ok := anon.Get("app", "mine"); ok {
		t.Fatal("无服务身份的客户端不应看到 service 作用域配置")
	}
	if v, ok := anon.Get("app", "global"); !ok || v != "g" {
		t.Fatalf("global 配置应可见: %q %v", v, ok)
	}

	// Namespaces 白名单。
	only := New(Config{Service: "tenon-core", Namespaces: []string{"jobs"}})
	only.ApplySnapshot(snap)
	if got := only.Namespaces(); len(got) != 1 || got[0] != "jobs" {
		t.Fatalf("应只接收 jobs 命名空间: %v", got)
	}
	if _, ok := only.Get("app", "global"); ok {
		t.Fatal("白名单外的命名空间不应被应用")
	}
}

// TestOnChangeOnlyOnDifference 相同快照不重复回调；内容变化才通知；
// 注销后不再收到通知。回调拿到的 map 是副本，改它不影响客户端。
func TestOnChangeOnlyOnDifference(t *testing.T) {
	cli := New(Config{Service: "tenon-core"})
	var events []string
	cancel := cli.OnChange(func(namespace string, values map[string]string) {
		events = append(events, namespace+":"+values["k"])
		values["k"] = "mutated"
	})

	first := snapWith(map[string]gov.Part{
		gov.PartConfigPrefix + "app": configPart(t, "app", map[string]gov.ConfigItem{
			"k": {Value: "v1"},
		}),
	})
	cli.ApplySnapshot(first)
	cli.ApplySnapshot(first) // 幂等
	if len(events) != 1 || events[0] != "app:v1" {
		t.Fatalf("相同快照不应重复回调: %v", events)
	}
	if v, _ := cli.Get("app", "k"); v != "v1" {
		t.Fatalf("回调修改副本不应污染客户端: %q", v)
	}

	second := snapWith(map[string]gov.Part{
		gov.PartConfigPrefix + "app": configPart(t, "app", map[string]gov.ConfigItem{
			"k": {Value: "v2"},
		}),
	})
	cli.ApplySnapshot(second)
	if len(events) != 2 || events[1] != "app:v2" {
		t.Fatalf("内容变化应回调: %v", events)
	}

	// 命名空间整体移除时通知空表。
	cli.ApplySnapshot(snapWith(map[string]gov.Part{}))
	if len(events) != 3 || events[2] != "app:" {
		t.Fatalf("命名空间删除应通知空值: %v", events)
	}

	cancel()
	cli.ApplySnapshot(first)
	if len(events) != 3 {
		t.Fatalf("注销后不应再回调: %v", events)
	}
}

// TestStartFetchesFromControlPlane 独立接入：Start 同步拉取快照并应用，
// 进程内即可读到配置；未配置地址时为空操作不报错。
func TestStartFetchesFromControlPlane(t *testing.T) {
	snap := snapWith(map[string]gov.Part{
		gov.PartConfigPrefix + "app": configPart(t, "app", map[string]gov.ConfigItem{
			"feature.x": {Value: "on"},
		}),
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/gov/snapshot", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cli := New(Config{
		Service:      "tenon-core",
		ControlURL:   srv.URL,
		Token:        "t",
		PollInterval: time.Hour, // 测试不依赖后台轮询
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cli.Start(ctx)

	if got := cli.Value("app", "feature.x", "off"); got != "on" {
		t.Fatalf("Start 后应立刻读到配置，实际 %q", got)
	}

	// 未配置地址：空操作，读取回落默认值。
	empty := New(Config{})
	empty.Start(ctx)
	if got := empty.Value("app", "feature.x", "off"); got != "off" {
		t.Fatalf("未配置地址时应回落默认值，实际 %q", got)
	}
	if v, ok := empty.Get("app", "feature.x"); ok || v != "" {
		t.Fatalf("未接入时 Get 应返回 false: %q %v", v, ok)
	}
}

func envPart(t *testing.T, ns, env string, items map[string]gov.ConfigItem) gov.Part {
	t.Helper()
	b, err := json.Marshal(gov.ConfigPayload{Rev: 1, Namespace: ns, Env: env, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return gov.Part{Rev: 1, Payload: b, Checksum: gov.Checksum(b)}
}

// TestApplySnapshotEnvOverlay 环境覆盖层：客户端只叠自己环境的覆盖，同键覆盖
// 基础层，其它环境不可见；未配置 Env 只读基础层，兼容旧接入。
func TestApplySnapshotEnvOverlay(t *testing.T) {
	snap := snapWith(map[string]gov.Part{
		gov.ConfigPartKey("app", ""): envPart(t, "app", "", map[string]gov.ConfigItem{
			"flag":      {Value: "on"},
			"db":        {Value: "base-db"},
			"only-base": {Value: "b"},
			"mine":      {Value: "base-svc", Scope: "service", Service: "tenon-core"},
			"foreign":   {Value: "base-foreign", Scope: "service", Service: "tenon-other"},
		}),
		gov.ConfigPartKey("app", "prod"): envPart(t, "app", "prod", map[string]gov.ConfigItem{
			"flag":      {Value: "off"},
			"db":        {Value: "prod-db"},
			"only-prod": {Value: "p"},
			// 属于别的服务的环境覆盖不可见，也不能把基础层同键抹掉。
			"mine": {Value: "hijack", Scope: "service", Service: "tenon-other"},
		}),
		gov.ConfigPartKey("app", "dev"): envPart(t, "app", "dev", map[string]gov.ConfigItem{
			"flag":     {Value: "dev-on"},
			"only-dev": {Value: "d"},
		}),
	})

	prod := New(Config{Service: "tenon-core", Env: " PROD "})
	prod.ApplySnapshot(snap)
	want := map[string]string{
		"flag": "off", "db": "prod-db", "only-base": "b", "only-prod": "p", "mine": "base-svc",
	}
	got := prod.Values("app")
	if len(got) != len(want) {
		t.Fatalf("prod 生效集合不对: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("prod[%s] = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := prod.Get("app", "only-dev"); ok {
		t.Fatal("其它环境的覆盖项不应泄露到 prod")
	}

	// 未配置 Env：只读基础层。
	base := New(Config{Service: "tenon-core"})
	base.ApplySnapshot(snap)
	if got := base.Values("app"); got["flag"] != "on" || got["db"] != "base-db" || len(got) != 4 {
		t.Fatalf("未配置 Env 应只读基础层: %v", got)
	}

	// 只有环境覆盖层、没有基础层时也能读到该环境的键。
	lone := New(Config{Env: "staging"})
	lone.ApplySnapshot(snapWith(map[string]gov.Part{
		gov.ConfigPartKey("jobs", "staging"): envPart(t, "jobs", "staging", map[string]gov.ConfigItem{
			"cron": {Value: "0 2 * * *"},
		}),
	}))
	if v := lone.Value("jobs", "cron", ""); v != "0 2 * * *" {
		t.Fatalf("孤立的 (命名空间, 环境) 组合同样要能读到配置，实际 %q", v)
	}

	// 回调给的是叠加后的最终值（基础层 + 本环境）。
	var changed map[string]string
	var changedNS string
	sub := New(Config{Env: "dev"})
	sub.OnChange(func(ns string, vals map[string]string) {
		changedNS = ns
		changed = vals
	})
	sub.ApplySnapshot(snap)
	if changedNS != "app" || changed["flag"] != "dev-on" || changed["db"] != "base-db" {
		t.Fatalf("回调应收到叠加后的值: ns=%q vals=%v", changedNS, changed)
	}
}
