package micro

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

func TestGatewayStripsInternalTokenAndBlocksInternalPaths(t *testing.T) {
	var gotToken string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Internal-Token")
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()
	gw := newGW(t, config.Micro{Routes: []config.ProxyRoute{
		{Prefix: "/api", Targets: []string{backend.URL}},
	}})
	e := gin.New()
	e.Any("/api/*path", gw.Handler())
	e.NoRoute(func(c *gin.Context) { c.Status(http.StatusNotFound) })
	srv := httptest.NewServer(e)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/gov/instances/register", nil)
	req.Header.Set("X-Internal-Token", "forged")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("普通 API 应转发，实际 %d", resp.StatusCode)
	}
	if gotToken != "" {
		t.Fatalf("客户端伪造的 X-Internal-Token 必须被剥离，实际上游收到 %q", gotToken)
	}

	// /internal/* 不能被网关转发，也不能泄漏内部响应。
	for _, path := range []string{"/internal/gov/instances/register", "/internal/gov/snapshot"} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s 应被网关拒绝为 404，实际 %d", path, resp.StatusCode)
		}
	}
}
