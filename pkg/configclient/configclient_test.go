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
