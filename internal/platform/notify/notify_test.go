package notify

import (
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

func TestLocalBusPublishSubscribe(t *testing.T) {
	b := New(config.Redis{}, zap.NewNop())
	defer b.Close()
	var n atomic.Int64
	done := make(chan struct{}, 1)
	cancel := b.Subscribe(TopicRoutePolicy, func() {
		n.Add(1)
		select {
		case done <- struct{}{}:
		default:
		}
	})
	defer cancel()
	b.Publish(t.Context(), TopicRoutePolicy)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("未收到本地失效信号")
	}
	if n.Load() != 1 {
		t.Fatalf("应回调一次，实际 %d", n.Load())
	}
}
