package idgen

import (
	"regexp"
	"sync"
	"testing"
)

func TestInitRejectsOutOfRangeByFallingBack(t *testing.T) {
	// 越界节点号不报错，而是按主机名推导 —— 容器化部署拿不到稳定编号时靠这条兜底
	for _, id := range []int64{-1, 1024, 99999} {
		if err := Init(id); err != nil {
			t.Fatalf("Init(%d) 应回落到主机名推导而不是报错: %v", id, err)
		}
		if got := NodeFromHost(); got < 0 || got > 1023 {
			t.Fatalf("推导出的节点号越界: %d", got)
		}
	}
}

func TestNextIsMonotonicAndUnique(t *testing.T) {
	if err := Init(7); err != nil {
		t.Fatal(err)
	}
	const n = 2000
	seen := make(map[string]struct{}, n)
	var prev int64
	for i := 0; i < n; i++ {
		s := Next()
		if _, dup := seen[s]; dup {
			t.Fatalf("ID 重复: %s", s)
		}
		seen[s] = struct{}{}
		v := NextInt()
		if v <= prev {
			t.Fatalf("ID 应严格递增: %d <= %d", v, prev)
		}
		prev = v
	}
}

func TestNextIsSafeUnderConcurrency(t *testing.T) {
	if err := Init(9); err != nil {
		t.Fatal(err)
	}
	const workers, each = 8, 200
	out := make(chan string, workers*each)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < each; j++ {
				out <- Next()
			}
		}()
	}
	wg.Wait()
	close(out)

	seen := make(map[string]struct{}, workers*each)
	for s := range out {
		if _, dup := seen[s]; dup {
			t.Fatalf("并发下出现重复 ID: %s", s)
		}
		seen[s] = struct{}{}
	}
	if len(seen) != workers*each {
		t.Fatalf("产出数量不对: %d", len(seen))
	}
}

func TestNextBeforeInitAutoInitializes(t *testing.T) {
	// 有些单测会直接用 model 建表，不跑 Init；这时不能 panic
	if got := Next(); got == "" {
		t.Fatal("未初始化时应按主机名自动建节点")
	}
}

func TestUUIDFormats(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	if got := UUID(); !pattern.MatchString(got) {
		t.Fatalf("UUID 格式不对: %s", got)
	}
	first, second := UUID(), UUID()
	if first == second {
		t.Fatal("两次 UUID 不应相同")
	}
	v7 := UUIDv7()
	if !pattern.MatchString(v7) {
		t.Fatalf("UUIDv7 格式不对: %s", v7)
	}
	// v7 的第 13 个十六进制位是版本号
	if v7[14] != '7' {
		t.Fatalf("UUIDv7 版本位不对: %s", v7)
	}
}

func TestTokenLengthAndUniqueness(t *testing.T) {
	a := Token(16)
	b := Token(16)
	if a == b {
		t.Fatal("两次令牌不应相同")
	}
	// 16 字节 base64url 无填充 = 22 个字符
	if len(a) != 22 {
		t.Fatalf("Token(16) 长度 = %d, 期望 22", len(a))
	}
	// 非正数按 32 字节（约 43 字符）处理，避免空令牌漏进库里
	if got := Token(0); len(got) < 40 {
		t.Fatalf("Token(0) 应回落到 32 字节: %q", got)
	}
	if got := Token(-3); len(got) < 40 {
		t.Fatalf("Token(-3) 应回落到 32 字节: %q", got)
	}
}

func TestOrderNoLayout(t *testing.T) {
	got := OrderNo("PO")
	// 前缀 + 14 位时间 + 4 位十六进制随机
	re := regexp.MustCompile(`^PO\d{14}[0-9A-F]{4}$`)
	if !re.MatchString(got) {
		t.Fatalf("单号格式不对: %s", got)
	}
	no1, no2 := OrderNo("PO"), OrderNo("PO")
	if no1 == no2 {
		t.Fatal("同一秒内两次单号不应相同")
	}
}

// TestNodeFromSegments 拓扑段必须影响节点号：多机房同名主机（都叫 app-01）
// 若算出同一个节点号，雪花 ID 会重复，这是会写脏数据的问题。
func TestNodeFromSegments(t *testing.T) {
	first, second := NodeFromSegments(), NodeFromSegments()
	if first != second {
		t.Fatal("同一输入应稳定")
	}
	if NodeFromSegments("dc1") == NodeFromSegments("dc2") {
		t.Fatal("不同机房不应得到同一节点号")
	}
	if NodeFromSegments("dc1", "az1") == NodeFromSegments("dc1", "az2") {
		t.Fatal("同机房不同可用区不应得到同一节点号")
	}
	n := NodeFromSegments("dc9", "az9")
	if n < 0 || n >= 1024 {
		t.Fatalf("节点号应在 0-1023，实际 %d", n)
	}
}
