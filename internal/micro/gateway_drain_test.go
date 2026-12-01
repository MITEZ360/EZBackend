package micro

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/gov"
)

// TestInFlightRequestSurvivesSwitch 快照切走之后，已经在路上的请求必须跑完。
//
// 这是"切流量"最容易漏掉的一半：摘掉实例只影响新请求的选择，已经在
// ReverseProxy 里的调用早就拿到了目标地址，快照换成什么都不影响它。
// 如果实现里改成"每次转发都重新查快照"，这条路就会断——表现是发布期间
// 长请求（导出、报表、大文件）随机 502。
func TestInFlightRequestSurvivesSwitch(t *testing.T) {
	slow, calls := labelUpstream(t, "slow-ok", 250*time.Millisecond)
	gw := newGW(t, config.Micro{})
	route := gov.Route{ID: "r1", Prefix: "/api", Service: "svc", Weight: 100}
	err := gw.ApplySnapshot(snapshotOf(t, []gov.Route{route},
		map[string][]gov.Instance{"svc": {{ID: "a", Addr: addrOf(slow), Weight: 100}}},
	))
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var code int
	var body string
	wg.Add(1)
	go func() {
		defer wg.Done()
		code, body = call(t, gw, http.MethodGet, "/api/slow", "")
	}()

	// 等请求真正到达上游，再切走实例。
	deadline := time.Now().Add(time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() == 0 {
		t.Fatal("请求没有到达上游")
	}
	err = gw.ApplySnapshot(snapshotOf(t, []gov.Route{route},
		map[string][]gov.Instance{"svc": {}},
	))
	if err != nil {
		t.Fatal(err)
	}

	wg.Wait()
	if code != http.StatusOK || body != "slow-ok" {
		t.Fatalf("切换中的在途请求被打断: %d %q", code, body)
	}

	// 新请求则必须已经没有实例可去。
	if code, _ := call(t, gw, http.MethodGet, "/api/slow", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("摘空后新请求应 503，实际 %d", code)
	}
}
