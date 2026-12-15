package bootstrap

import (
	"testing"

	"github.com/MITEZ360/tenon/pkg/gov"
)

// TestSnapshotHubDeliver 订阅者能拿到后续快照；后订阅者立即补收最近一份；
// 注销后不再收到。
func TestSnapshotHubDeliver(t *testing.T) {
	h := newSnapshotHub()
	var gotA, gotB []int64
	cancelA := h.Subscribe(func(s *gov.Snapshot) { gotA = append(gotA, s.GlobalRev) })

	first := &gov.Snapshot{GlobalRev: 1, Parts: map[string]gov.Part{}}
	h.publish(first)
	if len(gotA) != 1 || gotA[0] != 1 {
		t.Fatalf("订阅者 A 应收到底一次快照: %v", gotA)
	}

	// 后注册的订阅者立即收到最近一份，不需要等下一次发布。
	cancelB := h.Subscribe(func(s *gov.Snapshot) { gotB = append(gotB, s.GlobalRev) })
	if len(gotB) != 1 || gotB[0] != 1 {
		t.Fatalf("后订阅者应立即补收最近快照: %v", gotB)
	}

	h.publish(&gov.Snapshot{GlobalRev: 2, Parts: map[string]gov.Part{}})
	if len(gotA) != 2 || gotA[1] != 2 || len(gotB) != 2 || gotB[1] != 2 {
		t.Fatalf("第二次快照应通知全部订阅者: A=%v B=%v", gotA, gotB)
	}

	cancelA()
	cancelA() // 幂等
	h.publish(&gov.Snapshot{GlobalRev: 3, Parts: map[string]gov.Part{}})
	if len(gotA) != 2 {
		t.Fatalf("注销后 A 不应再收到快照: %v", gotA)
	}
	if len(gotB) != 3 {
		t.Fatalf("B 仍应收到快照: %v", gotB)
	}
	cancelB()

	// nil 快照与空订阅者不应 panic。
	h.publish(nil)
}
