package registry

import (
	"context"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/model"
)

// TestMarkDrainingIsSticky draining 是主动意向，心跳不能把它改回在线。
//
// 若心跳能把 draining 顶回 online，蓝绿切换里"老实例留着不杀、只是不接新流量"
// 就完全失效：30 秒后它又回到了负载均衡名单里，运维看到的现象是
// "摘流了但流量还在往老机器跑"。
func TestMarkDrainingIsSticky(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	mustCreateService(t, s, "order-svc")
	if _, err := s.Register(ctx, RegisterInput{
		Service: "order-svc", Host: "10.0.0.1", Port: 8080, Version: "v1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDraining(ctx, "order-svc", "10.0.0.1:8080"); err != nil {
		t.Fatalf("摘流失败: %v", err)
	}

	var row model.GovInstance
	if err := db.Where("service_id = ? AND instance_id = ?", "order-svc", "10.0.0.1:8080").
		First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != "draining" {
		t.Fatalf("应置为 draining，实际 %q", row.Status)
	}

	// 进程还活着，继续心跳。
	if err := s.Heartbeat(ctx, RegisterInput{
		Service: "order-svc", Host: "10.0.0.1", Port: 8080,
	}); err != nil {
		t.Fatal(err)
	}
	db.Where("id = ?", row.ID).First(&row)
	if row.Status != "draining" {
		t.Fatalf("心跳不应把 draining 改回 online，实际 %q", row.Status)
	}

	// 重启后重新注册才该恢复在线：那是新进程，不是被摘流的那个。
	if _, err := s.Register(ctx, RegisterInput{
		Service: "order-svc", Host: "10.0.0.1", Port: 8080, Version: "v1",
	}); err != nil {
		t.Fatal(err)
	}
	db.Where("id = ?", row.ID).First(&row)
	if row.Status != "online" {
		t.Fatalf("重新注册应恢复 online，实际 %q", row.Status)
	}
}

// TestMarkDrainingScoped 摘流必须按服务限定，不能误伤同地址的其它服务。
func TestMarkDrainingScoped(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	mustCreateService(t, s, "a-svc")
	mustCreateService(t, s, "b-svc")
	for _, name := range []string{"a-svc", "b-svc"} {
		if _, err := s.Register(ctx, RegisterInput{
			Service: name, Host: "10.0.0.9", Port: 9000, Instance: "shared:9000",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.MarkDraining(ctx, "a-svc", "shared:9000"); err != nil {
		t.Fatal(err)
	}
	var rows []model.GovInstance
	db.Order("service_id").Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("应有两条登记，实际 %d", len(rows))
	}
	if rows[0].ServiceID != "a-svc" || rows[0].Status != "draining" {
		t.Fatalf("a-svc 应被摘流，实际 %+v", rows[0])
	}
	if rows[1].ServiceID != "b-svc" || rows[1].Status != "online" {
		t.Fatalf("b-svc 不应受影响，实际 %+v", rows[1])
	}
}

// TestMarkDrainingUnknown 摘流不存在的实例要明确报不存在，而不是静默成功。
func TestMarkDrainingUnknown(t *testing.T) {
	s, _ := newTestService(t)
	if err := s.MarkDraining(context.Background(), "", "ghost:1"); err == nil {
		t.Fatal("不存在的实例应报错")
	}
}

// TestReapStaleInstances 心跳超时的实例要被回收成 offline。
//
// 快照构建本来就会过滤掉它们，数据面不会转发；但服务目录里还挂着 online，
// 排障时会被当成"这台还在接流量"，是纯粹误导。
func TestReapStaleInstances(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	mustCreateService(t, s, "order-svc")
	if _, err := s.Register(ctx, RegisterInput{
		Service: "order-svc", Host: "10.0.0.2", Port: 8080,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, RegisterInput{
		Service: "order-svc", Host: "10.0.0.3", Port: 8080, Instance: "alive:8080",
	}); err != nil {
		t.Fatal(err)
	}
	// 只把第一条的时间推回过去，模拟它再也不心跳了。
	old := time.Now().Add(-2 * staleAfter)
	db.Model(&model.GovInstance{}).Where("instance_id = ?", "10.0.0.2:8080").Update("last_seen", old)

	s.reapStale(ctx)

	var stale, alive model.GovInstance
	db.Where("instance_id = ?", "10.0.0.2:8080").First(&stale)
	db.Where("instance_id = ?", "alive:8080").First(&alive)
	if stale.Status != "offline" {
		t.Fatalf("失联实例应被置为 offline，实际 %q", stale.Status)
	}
	if alive.Status != "online" {
		t.Fatalf("仍在心跳的实例不应受影响，实际 %q", alive.Status)
	}
}

// TestReapStaleKeepsDraining 还在心跳的 draining 实例不该被回收成 offline。
//
// 它只是不接新流量，进程还活着；改成 offline 会让"摘流中"这个状态消失，
// 运维就分不清"还在跑"和"已经死了"。
func TestReapStaleKeepsDraining(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	mustCreateService(t, s, "order-svc")
	if _, err := s.Register(ctx, RegisterInput{
		Service: "order-svc", Host: "10.0.0.4", Port: 8080,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDraining(ctx, "order-svc", "10.0.0.4:8080"); err != nil {
		t.Fatal(err)
	}
	s.reapStale(ctx)
	var row model.GovInstance
	db.Where("instance_id = ?", "10.0.0.4:8080").First(&row)
	if row.Status != "draining" {
		t.Fatalf("仍在心跳的 draining 实例应保持原状，实际 %q", row.Status)
	}
}
