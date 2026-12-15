package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/bootstrap"
)

// serviceGovConfig 生成一个接入治理面的领域服务配置：故意不写 gov.service_name，
// 验证默认名按形态取 tenon-core（而不是网关的 tenon-gateway）。
func serviceGovConfig(dir, controlURL string) string {
	return fmt.Sprintf(`
app:
  name: tenon-service-e2e
  env: test
server:
  host: 127.0.0.1
  port: 18098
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
  seed: false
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
  mode: service
  modules: [user, role, dept]
gov:
  enabled: true
  control_url: "%s"
  poll_interval: 200ms
  drain_delay: 0
  advertise_addr: 127.0.0.1
  announce: true
  snapshot_file: %s
`, dir, filepath.Join(dir, "svc.db"), dir, controlURL, filepath.Join(dir, "snap.json"))
}

// TestServiceAutoAnnounceAndDrain 领域服务（非网关形态）接入治理面：
// 启动后按默认服务名 tenon-core 自动注册，停机时自动摘流为 draining。
func TestServiceAutoAnnounceAndDrain(t *testing.T) {
	cp := newEnv(t)
	cp.mustLogin("admin", "Admin@123456")
	auth := cp.authHeaders()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "service.yaml")
	if err := os.WriteFile(cfgPath, []byte(serviceGovConfig(dir, cp.server.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := bootstrap.New(cfgPath)
	if err != nil {
		t.Fatalf("装配领域服务失败: %v", err)
	}
	stopped := false
	shutdown := func() {
		if stopped {
			return
		}
		stopped = true
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svc.Shutdown(ctx)
	}
	t.Cleanup(shutdown)

	instanceStatus := func() string {
		code, body := cp.jsonCall(http.MethodGet, "/api/v1/gov/instances?service=tenon-core", nil, auth)
		if code != http.StatusOK {
			t.Fatalf("查询实例失败: %d %v", code, body)
		}
		list, _ := mustOK(t, code, body, "实例列表")["list"].([]any)
		for _, raw := range list {
			it, _ := raw.(map[string]any)
			if it["instanceId"] == "127.0.0.1:18098" {
				status, _ := it["status"].(string)
				return status
			}
		}
		return ""
	}

	// 启动后应在几秒内出现（register 立即发出，不依赖心跳周期）。
	deadline := time.Now().Add(5 * time.Second)
	for {
		if st := instanceStatus(); st != "" && st != "offline" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("领域服务未自动注册到 tenon-core: status=%q", instanceStatus())
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 停机第一步应把自己摘流为 draining，而不是直接消失。
	shutdown()
	deadline = time.Now().Add(3 * time.Second)
	for {
		if st := instanceStatus(); st == "draining" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("停机未自动摘流为 draining: status=%q", instanceStatus())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
