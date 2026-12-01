package route

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/MITEZ360/tenon/pkg/gov"
)

// TestSplitValidation 分流表的坏输入必须在保存时被拒绝。
//
// 这些值数据面都不会崩，只会让流量悄悄全落到一个版本上——
// 那正是灰度最不能出现的事故：页面显示 50/50，实际 100/0。
func TestSplitValidation(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	cases := []struct {
		name   string
		splits []gov.Split
	}{
		{"空版本", []gov.Split{{Version: " ", Weight: 100}}},
		{"重复版本", []gov.Split{{Version: "v2", Weight: 50}, {Version: "v2", Weight: 50}}},
		{"总权重为零", []gov.Split{{Version: "v1", Weight: 0}, {Version: "v2", Weight: 0}}},
		{"权重为负", []gov.Split{{Version: "v1", Weight: -1}}},
		{"权重超上限", []gov.Split{{Version: "v1", Weight: 10001}}},
		{"版本名过长", []gov.Split{{Version: "v1234567890123456789012345678901234", Weight: 1}}},
	}
	for _, c := range cases {
		in := baseInput()
		in.Splits = c.splits
		if _, err := s.Create(ctx, in); err == nil {
			t.Fatalf("%s 应被拒绝", c.name)
		}
	}
}

// TestCreateWithSplits 分流表落库后，单值版本必须被清空。
func TestCreateWithSplits(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	in := baseInput()
	in.Version = "v1"
	in.Splits = []gov.Split{{Version: "v1", Weight: 90}, {Version: "v2", Weight: 10}}
	row, err := s.Create(ctx, in)
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if row.Version != "" {
		t.Fatalf("有分流表时版本应清空，实际 %q", row.Version)
	}
	rows, err := s.List(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("读取失败: %v %d", err, len(rows))
	}
	if rows[0].Splits == "" {
		t.Fatal("分流表应落库")
	}
}

// TestCompileCarriesSplits 编译结果必须带上分流表，否则数据面拿不到比例。
func TestCompileCarriesSplits(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	in := baseInput()
	in.Splits = []gov.Split{{Version: "v1", Weight: 99}, {Version: "v2", Weight: 1}}
	if _, err := s.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	rows, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := s.compileRows(rows)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	if len(compiled) != 1 || len(compiled[0].Splits) != 2 {
		t.Fatalf("编译结果应带两条分流，实际 %+v", compiled)
	}
	if compiled[0].Splits[1].Version != "v2" || compiled[0].Splits[1].Weight != 1 {
		t.Fatalf("分流内容不对: %+v", compiled[0].Splits)
	}
}

// TestUpdateClearsSplits 清空分流表后回到"全部实例"，单值版本可重新生效。
func TestUpdateClearsSplits(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	in := baseInput()
	in.Splits = []gov.Split{{Version: "v2", Weight: 100}}
	row, err := s.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}

	next := baseInput()
	next.Version = "v1"
	next.Splits = nil
	updated, err := s.Update(ctx, row.ID, next)
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if updated.Splits != "" {
		t.Fatalf("分流表应被清空，实际 %q", updated.Splits)
	}
	if updated.Version != "v1" {
		t.Fatalf("清空分流后单值版本应生效，实际 %q", updated.Version)
	}
}

// TestPublishPayloadHasSplits 发布载荷里必须带上分流表，数据面才能按比例切。
func TestPublishPayloadHasSplits(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	in := baseInput()
	in.Splits = []gov.Split{{Version: "v1", Weight: 50}, {Version: "v2", Weight: 50}}
	if _, err := s.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	rel, err := s.Publish(ctx, PublishInput{Note: "五五开"})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	var payload gov.RoutePayload
	if err := json.Unmarshal(rel.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Routes) != 1 || len(payload.Routes[0].Splits) != 2 {
		t.Fatalf("发布载荷应带两条分流，实际 %+v", payload.Routes)
	}
}
