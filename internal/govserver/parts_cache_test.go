package govserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/gov"
)

func TestSnapshotPartsFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s, db := newTestServer(t)
	if err := db.Create(&model.GovRelease{
		Domain: "config", Revision: 1, Stage: "full", Status: "active",
		Payload: []byte(`{"rev":1,"namespace":"demo","items":{"k":{"value":"v","type":"string"}}}`),
		Checksum: gov.Checksum([]byte(`{"rev":1,"namespace":"demo","items":{"k":{"value":"v","type":"string"}}}`)),
	}).Error; err != nil {
		t.Fatal(err)
	}
	_ = db.Create(&model.GovConfigNamespace{Namespace: "demo"}).Error
	e := gin.New()
	s.Register(e.Group("/internal/gov"))
	req := httptest.NewRequest(http.MethodGet, "/internal/gov/snapshot?parts=route,registry", nil)
	req.Header.Set("X-Internal-Token", "test-token")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d: %s", w.Code, w.Body.String())
	}
	var snap gov.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Parts[gov.PartRegistry]; !ok {
		t.Fatal("应包含 registry 分区")
	}
	for k := range snap.Parts {
		if len(k) >= len(gov.PartConfigPrefix) && k[:len(gov.PartConfigPrefix)] == gov.PartConfigPrefix {
			t.Fatalf("按 parts 裁剪后不应含配置分区: %s", k)
		}
	}
}

func TestBuildCacheBucketsByCanaryTarget(t *testing.T) {
	s, db := newTestServer(t)
	ctx := context.Background()
	if err := db.Create(&model.GovRelease{
		Domain: "route", Revision: 1, Stage: "canary", Status: "active", Targets: `["inst-a"]`,
		Payload: []byte(`{"rev":1,"routes":[]}`), Checksum: gov.Checksum([]byte(`{"rev":1,"routes":[]}`)),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if got := s.bucketFor(ctx, "inst-a"); got != "canary:inst-a" {
		t.Fatalf("命中灰度目标的实例应使用独立桶，实际 %q", got)
	}
	if got := s.bucketFor(ctx, "inst-b"); got != "__default__" {
		t.Fatalf("普通实例应共用默认桶，实际 %q", got)
	}
}
