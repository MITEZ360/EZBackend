package lifecycle

import (
	"context"
	"sync"
	"testing"
	"time"
)

// TestEnterAndWaitIdle 在途计数必须准确，WaitIdle 要等到归零才返回。
func TestEnterAndWaitIdle(t *testing.T) {
	s := New()
	done1 := s.Enter()
	done2 := s.Enter()
	if got := s.Inflight(); got != 2 {
		t.Fatalf("应有两个在途请求，实际 %d", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if err := s.WaitIdle(ctx); err == nil {
		t.Fatal("还有在途请求时等待应超时")
	}

	done1()
	done1() // 重复调用不能把计数减成负数
	if got := s.Inflight(); got != 1 {
		t.Fatalf("重复收尾不应重复扣减，实际 %d", got)
	}
	done2()
	if err := s.WaitIdle(context.Background()); err != nil {
		t.Fatalf("归零后应立即返回: %v", err)
	}
}

// TestConcurrentEnter 并发进出不能漏计或负计。
func TestConcurrentEnter(t *testing.T) {
	s := New()
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			done := s.Enter()
			time.Sleep(time.Millisecond)
			done()
		}()
	}
	wg.Wait()
	if got := s.Inflight(); got != 0 {
		t.Fatalf("全部退出后计数应为 0，实际 %d", got)
	}
}

// TestBeginDrain 排空标记幂等，且保留第一次的时间戳。
func TestBeginDrain(t *testing.T) {
	s := New()
	if s.Draining() {
		t.Fatal("初始状态不应是排空")
	}
	if !s.DrainSince().IsZero() {
		t.Fatal("未排空时不应有起始时间")
	}
	s.BeginDrain()
	first := s.DrainSince()
	time.Sleep(5 * time.Millisecond)
	s.BeginDrain()
	if !s.Draining() {
		t.Fatal("应保持排空")
	}
	if !s.DrainSince().Equal(first) {
		t.Fatal("重复调用不应刷新起始时间")
	}
}

// TestNilState 零值/空指针不能 panic：装配期 Life 可能没接上。
func TestNilState(t *testing.T) {
	var s *State
	s.BeginDrain()
	if s.Draining() || s.Inflight() != 0 || !s.DrainSince().IsZero() {
		t.Fatal("空指针应返回零值")
	}
	if err := s.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Enter()()
}
