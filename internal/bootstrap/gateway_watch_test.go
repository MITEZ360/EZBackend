package bootstrap

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

func TestGatewayConfigHotReload(t *testing.T) {
	newBackend := func(tag string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(tag))
		}))
		t.Cleanup(s.Close)
		return s
	}
	a, b := newBackend("A"), newBackend("B")
	hostPort := func(s *httptest.Server) string {
		u, err := url.Parse(s.URL)
		if err != nil {
			t.Fatal(err)
		}
		return u.Host
	}

	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig := func(prefix, svc, addr string) {
		content := "app:\n  name: gw-test\n  env: dev\nserver:\n  port: 19091\n" +
			"micro:\n  mode: gateway\n  registry:\n    type: static\n    endpoints:\n" +
			"      - \"" + svc + "=" + addr + "\"\n  routes:\n    - prefix: " + prefix + "\n      service: " + svc + "\n"
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("/api/v1", "svc-a", hostPort(a))
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	t.Cleanup(func() { _, _ = config.Load("") })

	app, err := newGateway(cfg, zap.NewNop())
	if err != nil {
		t.Fatalf("装配网关失败: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = app.Shutdown(ctx)
	})

	srv := httptest.NewServer(app.Engine)
	t.Cleanup(srv.Close)
	call := func(p string) (int, string) {
		resp, err := http.Get(srv.URL + p) //nolint:noctx // 测试代码
		if err != nil {
			t.Fatalf("请求网关失败: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if code, body := call("/api/v1/x"); code != http.StatusOK || body != "A" {
		t.Fatalf("初始路由应转发到 A: %d %q", code, body)
	}

	// 改配置文件：路由前缀与后端地址同时变化，网关应自动生效且无需重启
	writeConfig("/api/v2", "svc-b", hostPort(b))
	deadline := time.Now().Add(3 * time.Second)
	for {
		if code, body := call("/api/v2/x"); code == http.StatusOK && body == "B" {
			break
		}
		if time.Now().After(deadline) {
			code, body := call("/api/v2/x")
			t.Fatalf("配置热更新未生效: /api/v2 -> %d %q", code, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, _ := call("/api/v1/x"); code != http.StatusNotFound {
		t.Fatalf("旧路由应随配置下线，实际 %d", code)
	}

	// 非法配置不能打坏正在服务的路由
	if err := os.WriteFile(path, []byte("micro:\n  mode: gateway\n  routes:\n    - prefix: \"\"\n      service: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if code, body := call("/api/v2/x"); code != http.StatusOK || body != "B" {
		t.Fatalf("非法配置后应保留旧路由: %d %q", code, body)
	}
}
