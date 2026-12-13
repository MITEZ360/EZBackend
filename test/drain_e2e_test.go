package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// TestDrainMarksNotReady 排空开始后，就绪探针必须立刻报 503 并带上在途请求数。
//
// 这是外部负载均衡摘除本机的唯一信号。探针还回 200 就等于什么都没发生：
// 流量继续进来，而进程已经准备退出了。
func TestDrainMarksNotReady(t *testing.T) {
	e := newEnv(t)
	e.app.Engine.GET("/test/slow", func(c *gin.Context) {
		time.Sleep(300 * time.Millisecond)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	if code, body := probe(t, e.server.URL+"/readyz"); code != http.StatusOK {
		t.Fatalf("排空前就绪探针应 200，实际 %d %s", code, body)
	}

	// 先放一个慢请求进去，让在途计数不为零。
	result := make(chan int, 1)
	go func() {
		code, _ := probe(t, e.server.URL+"/test/slow")
		result <- code
	}()
	deadline := time.Now().Add(2 * time.Second)
	for e.app.Life.Inflight() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e.app.Life.Inflight() == 0 {
		t.Fatal("在途计数没有生效")
	}

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done <- e.app.Shutdown(ctx)
	}()

	// 等进入排空，再看探针。
	deadline = time.Now().Add(2 * time.Second)
	for !e.app.Life.Draining() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	code, body := probe(t, e.server.URL+"/readyz")
	if code != http.StatusServiceUnavailable {
		t.Fatalf("排空中就绪探针应 503，实际 %d %s", code, body)
	}
	var probeBody map[string]any
	_ = json.Unmarshal([]byte(body), &probeBody)
	if draining, _ := probeBody["draining"].(bool); !draining {
		t.Fatalf("探针应明确标记 draining: %s", body)
	}
	if n, _ := probeBody["activeRequests"].(float64); n < 1 {
		t.Fatalf("探针应带在途请求数，实际 %v", probeBody["activeRequests"])
	}

	// 排空不能把已经在路上的请求掐掉。
	if got := <-result; got != http.StatusOK {
		t.Fatalf("在途请求应正常完成，实际 %d", got)
	}
	if err := <-done; err != nil {
		t.Fatalf("优雅停机不应报错: %v", err)
	}
	if left := e.app.Life.Inflight(); left != 0 {
		t.Fatalf("停机结束时不应还有在途请求，实际 %d", left)
	}
}

// probe 取状态码与响应体文本。
func probe(t *testing.T, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 %s 失败: %v", url, err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 4096)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, string(buf[:n])
}
