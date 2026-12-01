package gov

import "testing"

// TestNormalizeSplits 分流表的收拾规则：去空白、丢非法项、合并重复版本。
func TestNormalizeSplits(t *testing.T) {
	got := NormalizeSplits([]Split{
		{Version: " v2 ", Weight: 10},
		{Version: "", Weight: 50},   // 空版本：丢掉
		{Version: "v3", Weight: 0},  // 0 权重：保留，表达"登记但不给流量"
		{Version: "v2", Weight: 5},  // 重复版本：合并
		{Version: "v1", Weight: -1}, // 负数：丢掉
		{Version: "v4", Weight: 20000},
	})
	if len(got) != 3 {
		t.Fatalf("应保留 v2、v3、v4，实际 %+v", got)
	}
	if got[0].Version != "v2" || got[0].Weight != 15 {
		t.Fatalf("重复版本应合并权重，实际 %+v", got[0])
	}
	if got[1].Version != "v3" || got[1].Weight != 0 {
		t.Fatalf("0 权重的版本应保留，实际 %+v", got[1])
	}
	if got[2].Version != "v4" || got[2].Weight != maxSplitWeight {
		t.Fatalf("超大权重应被截到上限 %d，实际 %+v", maxSplitWeight, got[2])
	}
	if NormalizeSplits(nil) != nil || NormalizeSplits([]Split{{Version: "x", Weight: 0}}) != nil {
		t.Fatal("没有有效项时应返回 nil，让调用方回落到不分流")
	}
}

// TestSortRoutesSplitsWinOverVersion 分流表与单值版本同时存在时，分流表是权威。
//
// 两个字段都写在规则里时，数据面必须有一个确定行为：各读各的会让
// "页面上写 v1、实际按 v2 转发"这类问题无从查起。
func TestSortRoutesSplitsWinOverVersion(t *testing.T) {
	out := SortRoutes([]Route{
		{ID: "a", Prefix: "/a", Service: "s", Version: "v1", Splits: []Split{{Version: "v2", Weight: 100}}},
		{ID: "b", Prefix: "/b", Service: "s", Version: "v1"},
		{ID: "c", Prefix: "/c", Service: "s", Version: "v1", Splits: []Split{{Version: "v3", Weight: 0}}},
	})
	byID := map[string]Route{}
	for _, r := range out {
		byID[r.ID] = r
	}
	if byID["a"].Version != "" {
		t.Fatalf("有分流表时应清空单值版本，实际 %q", byID["a"].Version)
	}
	if len(byID["a"].Splits) != 1 || byID["a"].Splits[0].Version != "v2" {
		t.Fatalf("分流表应保留，实际 %+v", byID["a"].Splits)
	}
	if byID["b"].Version != "v1" || byID["b"].Splits != nil {
		t.Fatalf("没有分流表时应保持旧语义，实际 %+v", byID["b"])
	}
	if byID["c"].Version != "v1" || byID["c"].Splits != nil {
		t.Fatalf("全零分流表应被丢弃并保留单值版本，实际 %+v", byID["c"])
	}
}

// TestPickSplitDistribution 平滑加权轮询的分布必须精确，而不是"大致按比例"。
func TestPickSplitDistribution(t *testing.T) {
	b := NewBalancer(0)
	splits := []Split{{Version: "v1", Weight: 90}, {Version: "v2", Weight: 10}}
	count := map[string]int{}
	const n = 100
	for i := 0; i < n; i++ {
		s, ok := b.PickSplit("route@svc", splits)
		if !ok {
			t.Fatal("有有效权重时必须返回一条分流")
		}
		count[s.Version]++
	}
	if count["v1"] != 90 || count["v2"] != 10 {
		t.Fatalf("100 次分配应为 90/10，实际 %v", count)
	}

	// 同一份配置连续跑两轮，比例不能漂移。
	for i := 0; i < n; i++ {
		s, _ := b.PickSplit("route@svc", splits)
		count[s.Version]++
	}
	if count["v1"] != 180 || count["v2"] != 20 {
		t.Fatalf("第二轮后累计应为 180/20，实际 %v", count)
	}
}

// TestPickSplitZeroWeight 0 权重的版本只登记、不分流。
//
// "先发布 0% 的新版本、等实例起来再放量"是灰度里最常见的顺序，
// 把 0 当非法值会逼运维分两次发布。
func TestPickSplitZeroWeight(t *testing.T) {
	b := NewBalancer(0)
	splits := []Split{{Version: "v1", Weight: 100}, {Version: "v2", Weight: 0}}
	for i := 0; i < 50; i++ {
		s, ok := b.PickSplit("k", splits)
		if !ok || s.Version != "v1" {
			t.Fatalf("0 权重的版本不应被选中，实际 %+v", s)
		}
	}
	if _, ok := b.PickSplit("k", []Split{{Version: "v2", Weight: 0}}); ok {
		t.Fatal("全部为 0 权重时应返回 false")
	}
	if _, ok := b.PickSplit("k", nil); ok {
		t.Fatal("空分流表应返回 false")
	}
}

// TestPickSplitDropsRemovedVersion 版本从分流表里删掉后，轮询状态不能残留。
func TestPickSplitDropsRemovedVersion(t *testing.T) {
	b := NewBalancer(0)
	b.PickSplit("k", []Split{{Version: "v1", Weight: 50}, {Version: "v2", Weight: 50}})
	b.PickSplit("k", []Split{{Version: "v1", Weight: 100}})
	b.mu.Lock()
	state := b.splits["k"]
	b.mu.Unlock()
	if _, ok := state["v2"]; ok {
		t.Fatalf("已删除的版本不应残留轮询状态: %v", state)
	}
}

func TestSplitTotal(t *testing.T) {
	if got := SplitTotal([]Split{{Weight: 1}, {Weight: 0}, {Weight: -5}, {Weight: 9}}); got != 10 {
		t.Fatalf("只累加正权重，期望 10，实际 %d", got)
	}
}
