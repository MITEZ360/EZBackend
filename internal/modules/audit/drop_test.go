package audit

import (
	"testing"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/model"
)

func TestPushDropsWhenQueueFull(t *testing.T) {
	s := &Service{ch: make(chan *model.OperationLog, 1), done: make(chan struct{}), log: zap.NewNop()}
	s.Push(&model.OperationLog{Path: "/a"})
	s.Push(&model.OperationLog{Path: "/b"})
	s.Push(&model.OperationLog{Path: "/c"})
	if got := s.drops.Load(); got != 2 {
		t.Fatalf("队列满后应丢弃 2 条并计数，实际 %d", got)
	}
}
