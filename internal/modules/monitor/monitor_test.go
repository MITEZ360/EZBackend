package monitor

import (
	"net/http"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

func TestOverviewHandler(t *testing.T) {
	telemetry.ObserveHTTP("GET", "monitor-overview-test", "200", time.Millisecond)
	h := NewHandler(NewService(nil, nil, nil, func() []RouteInfo { return nil }))

	w, env := apitest.Call(t, h.Overview, http.MethodGet, "/api/v1/monitor/overview", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)

	var got telemetry.Overview
	apitest.Decode(t, env, &got)
	if got.HTTP.Total == 0 {
		t.Fatalf("概览没有带回 HTTP 指标: %+v", got.HTTP)
	}
	if got.HTTP.P95MS <= 0 {
		t.Fatalf("概览没有带回 P95: %+v", got.HTTP)
	}
}
