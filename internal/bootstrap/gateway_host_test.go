package bootstrap

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// TestGatewayHostWholeSite 网关按 Host 整站反代：项目页面、静态资源与 API
// 都原样透传到对应项目后端；网关自带健康检查与未命中 Host 的回落不受影响。
func TestGatewayHostWholeSite(t *testing.T) {
	backend := func(tag string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tag + ":" + r.URL.Path))
		}))
		t.Cleanup(s.Close)
		return s
	}
	news, learn := backend("news"), backend("learn")
	addr := func(s *httptest.Server) string {
		u, err := url.Parse(s.URL)
		if err != nil {
			t.Fatal(err)
		}
		return u.Host
	}
	path := filepath.Join(t.TempDir(), "gateway.yaml")
	content := "app:\n  name: gw-host\n  env: dev\nserver:\n  port: 19092\n" +
		"micro:\n  mode: gateway\n  registry:\n    type: static\n    endpoints:\n" +
		"      - \"news=" + addr(news) + "\"\n      - \"learn=" + addr(learn) + "\"\n" +
		"  routes:\n" +
		"    - host: news.example.com\n      prefix: /\n      service: news\n" +
		"    - host: learn.example.com\n      prefix: /\n      service: learn\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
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

	call := func(host, p string) (int, string) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+p, nil) //nolint:noctx // 测试代码
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("请求网关失败: %v", err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	cases := []struct{ host, path, want string }{
		{"news.example.com", "/", "news:/"},
		{"news.example.com", "/assets/index.js", "news:/assets/index.js"},
		{"news.example.com", "/api/v1/auth/login", "news:/api/v1/auth/login"},
		{"learn.example.com", "/", "learn:/"},
		{"learn.example.com", "/api/v1/courses", "learn:/api/v1/courses"},
	}
	for _, tc := range cases {
		if code, body := call(tc.host, tc.path); code != http.StatusOK || body != tc.want {
			t.Errorf("%s%s -> %d %q，期望 %q", tc.host, tc.path, code, body, tc.want)
		}
	}
	// 未命中 Host 的 API 不应误转发给任何项目
	if code, _ := call("unknown.example.com", "/api/v1/auth/login"); code != http.StatusNotFound {
		t.Errorf("未命中 Host 的 API 应返回 404，实际 %d", code)
	}
	// 网关自身的健康检查优先于项目反代
	if code, body := call("news.example.com", "/healthz"); code != http.StatusOK || strings.Contains(body, "news:") {
		t.Errorf("健康检查应走网关自身，实际 %d %q", code, body)
	}
}
