package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/MITEZ360/tenon/internal/distribution/tenon"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/pkg/gov"
)

// TestConfigClientModuleE2E 走完整装配：假控制面返回含 config 分区的快照，
// configclient 模块经 bootstrap.snapshotHub 收到配置，业务侧可从
// TokenConfigClient 读到按作用域过滤后的值。
func TestConfigClientModuleE2E(t *testing.T) {
	part := func(ns string, items map[string]gov.ConfigItem) gov.Part {
		b, err := json.Marshal(gov.ConfigPayload{Rev: 1, Namespace: ns, Items: items})
		if err != nil {
			t.Fatal(err)
		}
		return gov.Part{Rev: 1, Payload: b, Checksum: gov.Checksum(b)}
	}
	snap := gov.Snapshot{GlobalRev: 1, Parts: map[string]gov.Part{
		gov.PartConfigPrefix + "app": part("app", map[string]gov.ConfigItem{
			"feature.x": {Value: "on"},
			"mine":      {Value: "core-only", Scope: "service", Service: "tenon-core"},
			"other":     {Value: "other-only", Scope: "service", Service: "tenon-other"},
		}),
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/gov/snapshot" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfg := fmt.Sprintf(`
app:
  name: configclient-e2e
  env: test
server:
  host: 127.0.0.1
  port: 19099
  mode: release
log:
  level: error
  format: json
  dir: %s/logs
  console: false
db:
  driver: sqlite
  dsn: %s
  auto_migrate: true
  seed: true
redis:
  enabled: false
security:
  captcha_enabled: false
  internal_token: "test-internal-token"
rate_limit:
  enabled: false
storage:
  local_dir: %s/uploads
micro:
  mode: mono
gov:
  enabled: true
  control_url: "%s"
  announce: false
  poll_interval: 200ms
  snapshot_file: %s
`, dir, filepath.Join(dir, "tenon.db"), dir, srv.URL, filepath.Join(dir, "snapshot.json"))
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	app, err := New(cfgPath)
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = app.Shutdown(ctx)
	})

	cli, ok := app.mods.Lookup(modulekit.TokenConfigClient).(modulekit.ConfigClient)
	if !ok || cli == nil {
		t.Fatal("未提供 TokenConfigClient 服务")
	}
	if got := cli.Value("app", "feature.x", "off"); got != "on" {
		t.Fatalf("应读到全局配置，实际 %q", got)
	}
	if got := cli.Value("app", "mine", ""); got != "core-only" {
		t.Fatalf("应读到本服务作用域配置，实际 %q", got)
	}
	if _, found := cli.Get("app", "other"); found {
		t.Fatal("不应读到别的服务的配置")
	}
}
