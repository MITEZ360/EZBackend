package monitor

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

func TestOverviewHandler(t *testing.T) {
	telemetry.ObserveHTTP("GET", "monitor-overview-test", 200, time.Millisecond)
	h := NewHandler(NewService(nil, nil, nil, func() []RouteInfo { return nil }))

	w, env := apitest.Call(t, h.Overview, http.MethodGet, "/api/v1/monitor/overview", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)

	var got telemetry.Overview
	apitest.Decode(t, env, &got)
	if got.HTTP.Count == 0 {
		t.Fatalf("概览没有带回 HTTP 指标: %+v", got.HTTP)
	}
	if got.HTTP.P95Ms <= 0 {
		t.Fatalf("概览没有带回 P95: %+v", got.HTTP)
	}
}

// TestSystemFieldsFollowMetrics 系统信息的每个数值都必须能在标准指标里找到来源，
// 且单位写在字段名里（Bytes / Seconds）——否则前端与 /metrics 会出现两套口径。
func TestSystemFieldsFollowMetrics(t *testing.T) {
	cfg := &config.Config{}
	cfg.App.Name = "tenon"
	cfg.DB.Driver = "sqlite"
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	svc := NewService(db, c, cfg, func() []RouteInfo {
		return []RouteInfo{{Method: "GET", Path: "/x"}}
	})

	info := svc.System(context.Background())
	if info.Runtime.Goroutines <= 0 {
		t.Fatalf("goroutines 应来自 go_goroutines，实际 %d", info.Runtime.Goroutines)
	}
	if info.Runtime.HeapAllocBytes == 0 {
		t.Fatal("heapAllocBytes 应来自 go_memstats_heap_alloc_bytes")
	}
	if info.HTTP.Routes != 1 || info.HTTP.Port != cfg.Server.Port {
		t.Fatalf("HTTP 概况不对: %+v", info.HTTP)
	}
}
