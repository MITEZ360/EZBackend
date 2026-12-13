package authn

import (
	"context"
	"testing"
	"time"
)

type memStore struct{ m map[string][]byte }

func newMemStore() *memStore { return &memStore{m: map[string][]byte{}} }

func (s *memStore) Set(_ context.Context, k string, v []byte, _ time.Duration) error {
	s.m[k] = v
	return nil
}
func (s *memStore) Get(_ context.Context, k string) ([]byte, error) { return s.m[k], nil }
func (s *memStore) Delete(_ context.Context, keys ...string) error {
	for _, k := range keys {
		delete(s.m, k)
	}
	return nil
}

// TestCheckProofMatchesRule 解答规则必须与前端实现完全一致：
// 分隔符、nonce 的十进制形式、前导零位数——任何一处不同都会让前端永远算不出来。
func TestCheckProofMatchesRule(t *testing.T) {
	const ch = "abc123"
	nonce, ok := Solve(ch, 12, 1<<22)
	if !ok {
		t.Fatal("12 位难度应在 2^22 次内找到解答")
	}
	if !CheckProof(ch, nonce, 12) {
		t.Fatal("找到的解答应通过校验")
	}
	if CheckProof(ch, nonce, 30) {
		t.Fatal("更高的难度不应通过")
	}
	if CheckProof("other", nonce, 12) {
		t.Fatal("换挑战后同一 nonce 不应通过")
	}
}

// TestChallengeIsOneShot 挑战是一次性的：一次计算不能被复用于多次撞库。
func TestChallengeIsOneShot(t *testing.T) {
	p := NewPoW(newMemStore())
	ctx := context.Background()

	ch, err := p.Challenge(ctx, 10)
	if err != nil || ch == "" {
		t.Fatalf("下发挑战失败: %v", err)
	}
	nonce, ok := Solve(ch, 10, 1<<20)
	if !ok {
		t.Fatal("应能找到解答")
	}
	if !p.Verify(ctx, ch, nonce, 10) {
		t.Fatal("首次校验应通过")
	}
	if p.Verify(ctx, ch, nonce, 10) {
		t.Fatal("同一挑战不应二次通过")
	}
}

// TestChallengeExpires 未知/过期挑战一律拒绝，不能因为缓存里没有就放行。
func TestChallengeExpires(t *testing.T) {
	p := NewPoW(newMemStore())
	if _, err := p.Difficulty(context.Background(), "not-exist"); err == nil {
		t.Fatal("不存在的挑战应报错")
	}
	if p.Verify(context.Background(), "not-exist", 1, 10) {
		t.Fatal("不存在的挑战不应通过")
	}
}

// TestDifficultyIsClamped 难度必须落在可用区间：过低等于没校验，过高会让
// 低端设备算到用户有感知。
func TestDifficultyIsClamped(t *testing.T) {
	p := NewPoW(newMemStore())
	ctx := context.Background()
	for in, want := range map[int]int{1: 8, 16: 16, 99: 24} {
		ch, err := p.Challenge(ctx, in)
		if err != nil {
			t.Fatalf("下发失败: %v", err)
		}
		got, err := p.Difficulty(ctx, ch)
		if err != nil || got != want {
			t.Fatalf("难度 %d 应被夹到 %d，实际 %d (%v)", in, want, got, err)
		}
	}
}
